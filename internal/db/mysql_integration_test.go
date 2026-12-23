//go:build integration

package db

import (
	"context"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

// The same tests run on MySQL (FLINT_TEST_MYSQL) and MariaDB (FLINT_TEST_MARIADB): one
// driver, two servers that differ in EXPLAIN, RETURNING and sequences.

func onMySQL(t *testing.T, test func(t *testing.T, env string)) {
	for _, env := range []string{"FLINT_TEST_MYSQL", "FLINT_TEST_MARIADB"} {
		t.Run(env, func(t *testing.T) { test(t, env) })
	}
}

// mysqlFixture recreates the database flint_it and returns a manager connected to it.
func mysqlFixture(t *testing.T, env string, c Connection) (*Manager, Connection) {
	t.Helper()
	admin, conn := integrationManager(t, env, Connection{Driver: MySQL, User: "root"})
	for _, sql := range []string{
		"DROP DATABASE IF EXISTS flint_it",
		"CREATE DATABASE flint_it CHARACTER SET utf8mb4",
		"CREATE TABLE flint_it.users (id INT PRIMARY KEY AUTO_INCREMENT, email VARCHAR(100), created DATETIME(6), KEY users_email (email))",
		"CREATE TABLE flint_it.old_engine (id INT) ENGINE = MyISAM",
		"CREATE VIEW flint_it.emails AS SELECT email FROM flint_it.users",
		"INSERT INTO flint_it.users (email, created) VALUES ('a@x.test', '2024-01-02 03:04:05.5'), ('b@x.test', NULL)",
	} {
		queryIn(t, admin, conn.ID, "", sql)
	}
	c.Driver, c.User, c.Database = MySQL, "root", "flint_it"
	return integrationManager(t, env, c)
}

func TestMySQLValues(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		res := query(t, m, conn.ID, `SELECT CAST(18446744073709551615 AS UNSIGNED) AS u64, 9007199254740993 AS i64, 42 AS small,
			CAST('1.50' AS DECIMAL(10,2)) AS num, b'101' AS bits, 1.5e0 AS dbl, x'ff00' AS bin, 'zażółć 😀' AS s, NULL AS nothing,
			created AS dt, CAST('2024-02-29' AS DATE) AS d, JSON_OBJECT('k', 1) AS doc FROM users WHERE id = 1`, 10)
		want := []any{"18446744073709551615", "9007199254740993", int64(42), "1.50", nil, 1.5, `\xff00`, "zażółć 😀", nil,
			"2024-01-02 03:04:05.500000", "2024-02-29", `{"k": 1}`}
		for i, w := range want {
			if i != 4 && res.Rows[0][i] != w {
				t.Errorf("%s (%s) = %#v, want %#v", res.Columns[i].Name, res.Columns[i].Type, res.Rows[0][i], w)
			}
		}
		query(t, m, conn.ID, "CREATE TABLE odd (bits BIT(10), f FLOAT, flag BOOLEAN)", 1)
		query(t, m, conn.ID, "INSERT INTO odd VALUES (b'1000000001', 1.1, true)", 1)
		if row := query(t, m, conn.ID, "SELECT * FROM odd", 1).Rows[0]; !reflect.DeepEqual(row, []any{int64(513), 1.1, int64(1)}) && !reflect.DeepEqual(row, []any{uint64(513), 1.1, int64(1)}) {
			t.Errorf("odd = %#v", row)
		}
	})
}

func TestMySQLChanges(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		res := query(t, m, conn.ID, "UPDATE users SET created = NULL WHERE created IS NOT NULL", 10)
		if res.Affected != 1 || res.Command != "UPDATE" || len(res.Columns) != 0 {
			t.Errorf("update = %+v", res)
		}
		if res = query(t, m, conn.ID, "# a comment\nCREATE TABLE t (a INT)", 10); res.Affected != 0 || res.Command != "CREATE" {
			t.Errorf("create = %+v", res)
		}
		// Nothing of the session is left for the next statement.
		query(t, m, conn.ID, "SET SESSION sql_mode = 'ANSI_QUOTES', autocommit = 0", 10)
		query(t, m, conn.ID, "INSERT INTO t VALUES (1)", 10)
		if n := query1(t, m, conn.ID, "SELECT count(*) FROM t"); n != int64(1) {
			t.Errorf("the insert was not committed: %v rows", n)
		}
		for sql, want := range map[string]string{
			"START TRANSACTION":                "each statement runs on its own",
			"USE mysql":                        "pick the database",
			"DELETE FROM t; DELETE FROM users": "syntax",
			"LOAD DATA LOCAL INFILE '/etc/hostname' INTO TABLE t": "",
			"SELEC 1": "1064",
		} {
			if _, err := m.Query(context.Background(), conn.ID, "", "", sql, 10); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: %v, want %q", sql, err, want)
			}
		}
		if env == "FLINT_TEST_MARIADB" {
			res = query(t, m, conn.ID, "INSERT INTO t VALUES (2), (3), (4) RETURNING a", 1)
			if len(res.Rows) != 1 || !res.Truncated {
				t.Errorf("returning = %+v", res)
			}
			if n := query1(t, m, conn.ID, "SELECT count(*) FROM t"); n != int64(4) {
				t.Errorf("the limit undid an INSERT … RETURNING: %v rows", n)
			}
		}
	})
}

func TestMySQLCancelAndLimitStopTheServer(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		running := func(marker string) bool {
			n := query1(t, m, conn.ID, "SELECT count(*) FROM information_schema.PROCESSLIST WHERE ID <> CONNECTION_ID() AND INFO LIKE '%"+marker+"%'")
			return n != int64(0)
		}
		for marker, sql := range map[string]string{
			"flint_sleep": "SELECT SLEEP(60) AS flint_sleep",
			"flint_join":  "SELECT count(*) AS flint_join FROM information_schema.COLUMNS a, information_schema.COLUMNS b, information_schema.COLUMNS c",
		} {
			done := make(chan error, 1)
			go func() {
				_, err := m.Query(context.Background(), conn.ID, "", marker, sql, 10)
				done <- err
			}()
			waitFor(t, func() bool { return running(marker) })
			m.Cancel(marker)
			select {
			case err := <-done:
				if err == nil || err.Error() != "query cancelled" {
					t.Errorf("%s: err = %v", marker, err)
				}
			case <-time.After(15 * time.Second):
				t.Fatalf("%s: Query did not return after Cancel", marker)
			}
			waitFor(t, func() bool { return !running(marker) })
		}

		start := time.Now()
		res := query(t, m, conn.ID, "SELECT a.COLUMN_NAME AS flint_limit FROM information_schema.COLUMNS a, information_schema.COLUMNS b", 50)
		if len(res.Rows) != 50 || !res.Truncated || time.Since(start) > 10*time.Second {
			t.Errorf("limit: %d rows, truncated %v, %s", len(res.Rows), res.Truncated, time.Since(start))
		}
		waitFor(t, func() bool { return !running("flint_limit") })
	})
}

// The guard in front refuses most of these; run goes around it to show what the server's
// read-only session does alone.
func TestMySQLReadOnly(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{ReadOnly: true})
		if n := query1(t, m, conn.ID, "SELECT count(*) FROM users"); n != int64(2) {
			t.Fatalf("select: %v", n)
		}
		sess, _, release, err := m.acquire(context.Background(), conn, "")
		if err != nil {
			t.Fatal(err)
		}
		defer release()
		s := sess.(*mysqlSession)
		statements := []string{
			"DELETE FROM users",
			"INSERT INTO old_engine VALUES (1)",
			"UPDATE users, old_engine SET users.email = ''",
			"CREATE TABLE t (a INT)",
			"DROP TABLE users",
			"TRUNCATE TABLE users",
			"CREATE USER flint_it_user",
			"SET PASSWORD = ''",
			"SELECT 1; DELETE FROM users",
		}
		if env == "FLINT_TEST_MYSQL" {
			statements = append(statements, "WITH x AS (SELECT 1 AS id) DELETE FROM users WHERE id IN (SELECT id FROM x)")
		} else {
			statements = append(statements, "CREATE SEQUENCE s", "SELECT NEXTVAL(numbers)", "SELECT SETVAL(numbers, 5)")
			admin, c := integrationManager(t, env, Connection{Driver: MySQL, User: "root", Database: "flint_it"})
			query(t, admin, c.ID, "CREATE SEQUENCE numbers", 1)
		}
		for _, sql := range statements {
			if _, err := m.Query(context.Background(), conn.ID, "", "", sql, 10); err == nil {
				t.Errorf("%s: no error", sql)
			}
			// A session switched to read-write before must not matter.
			if _, err := s.db.Exec("SET SESSION TRANSACTION READ WRITE"); err != nil {
				t.Fatal(err)
			}
			if _, err := s.run(context.Background(), sql, 10, true); err == nil {
				t.Errorf("%s: the server ran it in a read-only session", sql)
			}
		}
		for _, sql := range []string{
			"SELECT * FROM users INTO OUTFILE '/tmp/flint-it-outfile'",
			"SELECT 'x' INTO DUMPFILE '/tmp/flint-it-outfile'",
			"SELECT 1 /*!50000 INTO OUTFILE '/tmp/flint-it-outfile' */",
			"/*! SET GLOBAL max_connections = ( */ SELECT 151 /*! ) */",
			"SET SESSION TRANSACTION READ WRITE",
			"COMMIT",
			"CALL p()",
		} {
			if _, err := m.Query(context.Background(), conn.ID, "", "", sql, 10); err == nil || !strings.Contains(err.Error(), "read-only") {
				t.Errorf("%s: %v", sql, err)
			}
		}
		if res, err := m.QueryReadOnly(context.Background(), conn.ID, "flint_it", "", "SELECT email FROM users", 1); err != nil || len(res.Rows) != 1 || !res.Truncated {
			t.Errorf("the agent's query = %+v, %v", res, err)
		}
		for _, sql := range []string{"SHOW TABLES", "DESCRIBE users", "EXPLAIN SELECT 1", "WITH x AS (SELECT 1 AS a) SELECT a FROM x", "(SELECT 1)"} {
			query(t, m, conn.ID, sql, 10)
		}
	})
}

func TestMySQLSchema(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		tables, err := m.Schema(context.Background(), conn.ID, "", false)
		if err != nil || len(tables.Tables) != 3 {
			t.Fatalf("tables = %+v, %v", tables, err)
		}
		if v := tables.Tables[0]; v.Name != "emails" || v.Kind != "view" || v.Schema != "flint_it" {
			t.Errorf("view = %+v", v)
		}
		if u := tables.Tables[2]; u.Name != "users" || u.Kind != "table" || len(u.Columns) != 3 || u.Columns[1] != (Column{"email", "varchar(100)"}) {
			t.Errorf("users = %+v", u)
		}
		if name := defaultDatabaseOf(t, m, conn.ID); name != "flint_it" {
			t.Errorf("default database = %q", name)
		}

		// Without a database in the profile nothing is selected, and nothing fails.
		m, conn = integrationManager(t, env, Connection{Driver: MySQL, User: "root"})
		if name := defaultDatabaseOf(t, m, conn.ID); name != "" {
			t.Errorf("default database = %q", name)
		}
		if tables, err := m.Schema(context.Background(), conn.ID, "", false); err != nil || len(tables.Tables) != 0 {
			t.Errorf("schema without a database = %+v, %v", tables, err)
		}
		if tables, err := m.Schema(context.Background(), conn.ID, "flint_it", false); err != nil || len(tables.Tables) != 3 {
			t.Errorf("schema of flint_it = %+v, %v", tables, err)
		}
	})
}

func TestMySQLExplain(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		explain := func(sql string, analyze bool) (*ExplainResult, error) {
			return m.Explain(context.Background(), conn.ID, "", "", sql, analyze, false)
		}
		const sql = "SELECT u.email, count(*) FROM users u JOIN old_engine o ON o.id = u.id WHERE u.email LIKE 'a%' GROUP BY u.email ORDER BY 2;"
		query(t, m, conn.ID, "INSERT INTO old_engine VALUES (1), (2)", 1)
		for _, analyze := range []bool{false, true} {
			res, err := explain(sql, analyze)
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%s\n%s", res.Statement, res.Raw)
			depth := 0
			for _, l := range res.Lines {
				t.Logf("%s%s", strings.Repeat("  ", l.Depth), l.Text)
				if l.Text == "" || l.Depth > depth+1 {
					t.Errorf("line %+v after depth %d", l, depth)
				}
				depth = l.Depth
			}
			if len(res.Lines) < 4 || res.Lines[0].Depth != 0 {
				t.Errorf("lines = %+v", res.Lines)
			}
		}
		if _, err := explain("DELETE FROM users WHERE id = 1", false); err != nil {
			t.Errorf("explaining a DELETE: %v", err)
		}
		if _, err := explain("DELETE FROM users", true); err == nil || !strings.Contains(err.Error(), "only read") {
			t.Errorf("analyzing a DELETE: %v", err)
		}
		if n := query1(t, m, conn.ID, "SELECT count(*) FROM users"); n != int64(2) {
			t.Errorf("EXPLAIN ran the DELETE: %v rows left", n)
		}
	})
}

func TestMySQLErrors(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		_, conn := mysqlFixture(t, env, Connection{})
		m := NewManager(nil)
		if err := m.Test(context.Background(), conn, ptr("wrong-password")); err == nil || !strings.Contains(err.Error(), "1045") || strings.Contains(err.Error(), "wrong-password") {
			t.Errorf("bad password = %v", err)
		}
		if err := m.Test(context.Background(), conn, ptr(testPassword)); err != nil {
			t.Errorf("Test = %v", err)
		}
		// The throwaway server's certificate is self-signed, or it has none.
		conn.TLS = true
		if err := m.Test(context.Background(), conn, ptr(testPassword)); err == nil {
			t.Error("a self-signed certificate was accepted")
		}
		if conn.TLSInsecure = true; os.Getenv(env) != "" && env == "FLINT_TEST_MYSQL" {
			if err := m.Test(context.Background(), conn, ptr(testPassword)); err != nil {
				t.Errorf("TLS without verification: %v", err)
			}
		}
	})
}

func TestMySQLKeysAndIndexes(t *testing.T) {
	onMySQL(t, func(t *testing.T, env string) {
		m, conn := mysqlFixture(t, env, Connection{})
		for _, sql := range []string{
			"CREATE TABLE teams (region INT, id INT, PRIMARY KEY (region, id))",
			`CREATE TABLE members (
				id INT PRIMARY KEY, region INT, team INT, ` + "`" + `boss id` + "`" + ` INT, bio TEXT, code VARCHAR(20),
				UNIQUE KEY code_key (code), KEY by_bio (bio(10), code), FULLTEXT KEY words (bio),
				CONSTRAINT in_team FOREIGN KEY (region, team) REFERENCES teams (region, id) ON DELETE CASCADE ON UPDATE SET NULL,
				CONSTRAINT has_boss FOREIGN KEY (` + "`" + `boss id` + "`" + `) REFERENCES members (id))`,
		} {
			query(t, m, conn.ID, sql, 10)
		}
		expression := env == "FLINT_TEST_MYSQL" // MariaDB has no functional indexes
		if expression {
			query(t, m, conn.ID, "CREATE UNIQUE INDEX low ON members ((lower(code)), id DESC)", 10)
		}
		schema, err := m.Schema(context.Background(), conn.ID, "", true)
		if err != nil {
			t.Fatal(err)
		}
		members := schemaTable(t, schema, "flint_it", "members")
		keys, indexes := map[string]string{}, map[string]string{}
		for _, k := range members.Keys {
			keys[k.Kind+" "+k.Name+" "+strings.Join(k.Columns, "+")] = k.Definition
		}
		for _, x := range members.Indexes {
			indexes[x.Name+" "+strings.Join(x.Columns, "+")] = x.Definition
		}
		wantKeys := map[string]string{
			"primary key PRIMARY id":          "PRIMARY KEY (id)",
			"unique code_key code":            "UNIQUE INDEX code_key (code)",
			"foreign key in_team region+team": "FOREIGN KEY (region, team) REFERENCES teams (region, id) ON UPDATE SET NULL ON DELETE CASCADE",
			"foreign key has_boss boss id":    "FOREIGN KEY (`boss id`) REFERENCES members (id)",
		}
		wantIndexes := map[string]string{
			"PRIMARY id":          "PRIMARY KEY (id)",
			"code_key code":       "UNIQUE INDEX code_key (code)",
			"by_bio bio+code":     "INDEX by_bio (bio(10), code)",
			"words bio":           "FULLTEXT INDEX words (bio)",
			"in_team region+team": "INDEX in_team (region, team)",
			"has_boss boss id":    "INDEX has_boss (`boss id`)",
		}
		if expression {
			wantKeys["unique low lower(`code`)+id"] = "UNIQUE INDEX low ((lower(`code`)), id DESC)"
			wantIndexes["low lower(`code`)+id"] = "UNIQUE INDEX low ((lower(`code`)), id DESC)"
		}
		if !reflect.DeepEqual(keys, wantKeys) {
			t.Errorf("keys = %q\nwant %q", keys, wantKeys)
		}
		if !reflect.DeepEqual(indexes, wantIndexes) {
			t.Errorf("indexes = %q\nwant %q", indexes, wantIndexes)
		}
		if members.Keys[0].Kind != "primary key" || !members.Indexes[slicesIndex(members.Indexes, "PRIMARY")].Primary {
			t.Errorf("the primary key: %+v, %+v", members.Keys, members.Indexes)
		}
	})
}

func slicesIndex(indexes []TableIndex, name string) int {
	return slices.IndexFunc(indexes, func(x TableIndex) bool { return x.Name == name })
}
