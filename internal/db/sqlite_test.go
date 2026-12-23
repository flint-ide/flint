package db

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

const sqliteFixture = `
CREATE TABLE users (
	id INTEGER PRIMARY KEY, email TEXT NOT NULL, born DATE, created DATETIME, active BOOLEAN,
	score REAL, avatar BLOB, big INTEGER, domain TEXT AS (substr(email, instr(email, '@') + 1))
);
CREATE INDEX users_email ON users (email);
CREATE TABLE "odd ""name" (x);
CREATE VIEW active_users AS SELECT id, email FROM users WHERE active;
CREATE TABLE gone (y); CREATE VIEW broken AS SELECT y FROM gone; DROP TABLE gone;
CREATE VIRTUAL TABLE notes USING fts5(body);
INSERT INTO users (id, email, born, created, active, score, avatar, big) VALUES
	(1, 'a@x.test', '1990-05-01', '2024-01-02T03:04:05Z', 1, 1.5, x'ff00', 9007199254740993),
	(2, 'b@x.test', 'unknown', '2024-01-02 03:04:05', 0, NULL, NULL, NULL);`

// sqliteFile creates a database file with the fixture in it.
func sqliteFile(t *testing.T, name string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	db, err := sql.Open("sqlite", strings.Replace(sqliteDSN(path, false), "&mode=rw", "&mode=rwc", 1))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(sqliteFixture); err != nil {
		t.Fatal(err)
	}
	return path
}

func sqliteManager(t *testing.T, path string, readOnly bool) (*Manager, string) {
	t.Helper()
	secrets := newFakeSecrets()
	secrets.getErr, secrets.setErr, secrets.delErr = errKeychain, errKeychain, errKeychain // must not be needed
	store, err := OpenStore(t.TempDir(), secrets)
	if err != nil {
		t.Fatal(err)
	}
	saved, err := store.Save(Connection{Driver: SQLite, Path: path, ReadOnly: readOnly}, ptr(""))
	if err != nil {
		t.Fatal(err)
	}
	m := NewManager(store)
	t.Cleanup(m.CloseAll)
	return m, saved.ID
}

var errKeychain = errors.New("no keychain")

func TestSQLiteValues(t *testing.T) {
	name := "app db?mode=rwc#%41.sqlite" // characters a URI would read
	if runtime.GOOS == "windows" {
		name = "app db#%41.sqlite"
	}
	m, id := sqliteManager(t, sqliteFile(t, name), false)
	res, err := m.Query(context.Background(), id, "", "", "SELECT * FROM users ORDER BY id -- all;", 10)
	if err != nil {
		t.Fatal(err)
	}
	want := [][]any{
		{int64(1), "a@x.test", "1990-05-01", "2024-01-02T03:04:05Z", int64(1), 1.5, `\xff00`, "9007199254740993", "x.test"},
		{int64(2), "b@x.test", "unknown", "2024-01-02 03:04:05", int64(0), nil, nil, nil, "x.test"},
	}
	if !reflect.DeepEqual(res.Rows, want) {
		t.Errorf("rows = %#v\nwant   %#v", res.Rows, want)
	}
	if res.Columns[0] != (Column{"id", "INTEGER"}) || res.Columns[2].Name != "born" || res.Columns[3].Name != "created" || res.Command != "SELECT" {
		t.Errorf("columns = %+v, command %q", res.Columns, res.Command)
	}

	// Expressions have no declared type: the first value names it.
	res, err = m.Query(context.Background(), id, "", "", `SELECT NULL AS n, count(*) AS n, 'x' AS "a ""b", born FROM users`, 10)
	if err != nil {
		t.Fatal(err)
	}
	if got := res.Columns; got[0] != (Column{"n", ""}) || got[1] != (Column{"n", "INTEGER"}) || got[2] != (Column{`a "b`, "TEXT"}) || got[3].Name != "born" {
		t.Errorf("columns = %+v", got)
	}
}

func TestSQLiteChangesAndLimit(t *testing.T) {
	path := sqliteFile(t, "app.db")
	m, id := sqliteManager(t, path, false)
	ctx := context.Background()

	res, err := m.Query(ctx, id, "", "", "UPDATE users SET score = 2", 10)
	if err != nil || res.Affected != 2 || res.Command != "UPDATE" || len(res.Columns) != 0 {
		t.Errorf("update = %+v, %v", res, err)
	}
	// Runs once, although its date column can't be read back exactly.
	res, err = m.Query(ctx, id, "", "", "WITH n(e) AS (VALUES ('c@x.test')) INSERT INTO users (email, born) SELECT e, '2000-02-03' FROM n RETURNING id, born", 10)
	if err != nil || !reflect.DeepEqual(res.Rows, [][]any{{int64(3), "2000-02-03"}}) {
		t.Errorf("returning = %+v, %v", res, err)
	}
	// A selection of several statements runs as a script.
	if _, err = m.Query(ctx, id, "", "", "BEGIN; DELETE FROM users WHERE id = 3; INSERT INTO notes VALUES ('hi'); COMMIT;", 10); err != nil {
		t.Errorf("script: %v", err)
	}
	res, err = m.Query(ctx, id, "", "", "SELECT (SELECT count(*) FROM users), (SELECT count(*) FROM notes)", 10)
	if err != nil || !reflect.DeepEqual(res.Rows, [][]any{{int64(2), int64(1)}}) {
		t.Errorf("after the script = %+v, %v", res, err)
	}

	res, err = m.Query(ctx, id, "", "", "WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT i FROM n", 50)
	if err != nil || len(res.Rows) != 50 || !res.Truncated {
		t.Errorf("limit: %d rows, %v", len(res.Rows), err)
	}

	for _, sql := range []string{"BEGIN", " begin immediate;", "SAVEPOINT a"} {
		if _, err := m.Query(ctx, id, "", "", sql, 10); err == nil || !strings.Contains(err.Error(), "each statement runs on its own") {
			t.Errorf("%q: %v", sql, err)
		}
	}
	// A transaction a script leaves open ends with it: nothing stays locked or half done.
	if _, err := m.Query(ctx, id, "", "", "BEGIN IMMEDIATE; DELETE FROM users", 10); err != nil {
		t.Fatal(err)
	}
	if res, err = m.Query(ctx, id, "", "", "UPDATE users SET score = 3", 10); err != nil || res.Affected != 2 {
		t.Errorf("after an open transaction = %+v, %v", res, err)
	}

	// The file is opened for every statement, so a replaced one is not read from a stale handle.
	if err := os.Rename(sqliteFile(t, "new.db"), path); err != nil {
		t.Fatal(err)
	}
	if res, err = m.Query(ctx, id, "", "", "SELECT score FROM users WHERE id = 1", 10); err != nil || res.Rows[0][0] != 1.5 {
		t.Errorf("replaced file = %+v, %v", res, err)
	}
}

// What the guide says about selections: a trigger's body holds semicolons, foreign keys are
// checked only when the same run turns them on, and the last statement's rows are shown.
func TestSQLiteScripts(t *testing.T) {
	m, id := sqliteManager(t, sqliteFile(t, "app.db"), false)
	run := func(sql string) (*QueryResult, error) {
		t.Helper()
		return m.Query(context.Background(), id, "", "", sql, 10)
	}
	setup := `CREATE TABLE posts (author INTEGER REFERENCES users (id));
CREATE TRIGGER greet AFTER INSERT ON posts BEGIN INSERT INTO notes VALUES ('new'); INSERT INTO notes VALUES ('post'); END`
	if _, err := run(setup); err != nil {
		t.Fatal(err)
	}
	if _, err := run("PRAGMA foreign_keys = ON; INSERT INTO posts VALUES (99)"); err == nil || !strings.Contains(err.Error(), "FOREIGN KEY") {
		t.Errorf("with foreign keys: %v", err)
	}
	if _, err := run("INSERT INTO posts VALUES (99)"); err != nil {
		t.Errorf("without foreign keys: %v", err)
	}
	res, err := run("SELECT 1; SELECT count(*) FROM notes")
	if err != nil || !reflect.DeepEqual(res.Rows, [][]any{{int64(2)}}) {
		t.Errorf("last statement = %+v, %v", res, err)
	}
}

func TestSQLiteCancel(t *testing.T) {
	m, id := sqliteManager(t, sqliteFile(t, "app.db"), false)
	done := make(chan error, 1)
	go func() {
		_, err := m.Query(context.Background(), id, "", "q1",
			"WITH RECURSIVE n(i) AS (SELECT 1 UNION ALL SELECT i + 1 FROM n) SELECT count(*) FROM n", 10)
		done <- err
	}()
	waitFor(t, func() bool { return m.isRunning("q1") })
	time.Sleep(50 * time.Millisecond) // inside the statement, not before it
	m.Cancel("q1")
	select {
	case err := <-done:
		if err == nil || err.Error() != "query cancelled" {
			t.Errorf("err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the query went on after Cancel")
	}
}

// Read-only is the engine's: every way to write is tried without a check of the statement.
func TestSQLiteReadOnly(t *testing.T) {
	path := sqliteFile(t, "app.db")
	before, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	m, id := sqliteManager(t, path, true)
	dir := t.TempDir()
	other := filepath.Join(dir, "other.db")
	for _, sql := range []string{
		"DELETE FROM users",
		"WITH x AS (SELECT 1) DELETE FROM users",
		"CREATE TABLE t (a)",
		"SELECT 1; DELETE FROM users",
		"PRAGMA query_only = 0; DELETE FROM users",
		"PRAGMA writable_schema = 1; DELETE FROM sqlite_schema",
		"PRAGMA user_version = 7",
		"ATTACH '" + other + "' AS o",
		"ATTACH 'file:" + filepath.ToSlash(other) + "?mode=rwc' AS o; CREATE TABLE o.t (a)",
		"ATTACH 'file:" + filepath.ToSlash(path) + "?mode=rw' AS o; DELETE FROM o.users",
		"VACUUM INTO '" + other + "'",
		"SELECT load_extension('" + other + "')",
		"SELECT writefile('" + other + "', 'x')",
	} {
		if res, err := m.Query(context.Background(), id, "", "", sql, 10); err == nil {
			t.Errorf("%s: no error, %+v", sql, res)
		}
	}
	if after, _ := os.ReadFile(path); !slices.Equal(before, after) {
		t.Error("the file changed")
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("another file was written: %v", entries)
	}
	// What reads still works, PRAGMA included.
	res, err := m.Query(context.Background(), id, "", "", "PRAGMA table_info(users)", 100)
	if err != nil || len(res.Rows) != 8 {
		t.Errorf("pragma = %+v, %v", res, err)
	}
	// The agent's path adds the statement check in front.
	if _, err := m.QueryReadOnly(context.Background(), id, "", "", "DELETE FROM users", 5); err == nil || !strings.Contains(err.Error(), "only reading statements") {
		t.Errorf("agent delete: %v", err)
	}
	if res, err := m.QueryReadOnly(context.Background(), id, "main", "", "SELECT email FROM users", 1); err != nil || len(res.Rows) != 1 || !res.Truncated {
		t.Errorf("agent select = %+v, %v", res, err)
	}
}

// A database in WAL mode keeps recent changes in a second file, which reading must find.
func TestSQLiteReadOnlyWAL(t *testing.T) {
	path := sqliteFile(t, "app.db")
	db, err := sql.Open("sqlite", sqliteDSN(path, false))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	for _, sql := range []string{"PRAGMA journal_mode = WAL", "INSERT INTO users (email) VALUES ('wal@x.test')"} {
		if _, err := db.Exec(sql); err != nil {
			t.Fatal(err)
		}
	}
	m, id := sqliteManager(t, path, true)
	if n := query1(t, m, id, "SELECT count(*) FROM users"); n != int64(3) {
		t.Errorf("rows = %v while the application has the file open", n)
	}
	_ = db.Close()
	if n := query1(t, m, id, "SELECT count(*) FROM users"); n != int64(3) {
		t.Errorf("rows = %v after it closed it", n)
	}
}

func TestSQLiteSchema(t *testing.T) {
	m, id := sqliteManager(t, sqliteFile(t, "app.db"), true)
	tables, err := m.Schema(context.Background(), id, "", false)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string][]Column{}
	for _, tb := range tables.Tables {
		if tb.Schema != "main" || tb.Columns == nil {
			t.Errorf("table %+v", tb)
		}
		got[tb.Kind+" "+tb.Name] = tb.Columns
	}
	if len(got) != 5 || got["view broken"] == nil || len(got["table notes"]) != 1 || len(got[`table odd "name`]) != 1 {
		t.Errorf("tables = %v", got)
	}
	if users := got["table users"]; len(users) != 9 || users[0] != (Column{"id", "INTEGER"}) || users[8] != (Column{"domain", "TEXT"}) {
		t.Errorf("users = %+v", got["table users"])
	}
	if v := got["view active_users"]; len(v) != 2 || v[1] != (Column{"email", "TEXT"}) {
		t.Errorf("view = %+v", v)
	}
	dbs, err := m.Databases(context.Background(), id)
	if err != nil || !reflect.DeepEqual(dbs, []DatabaseInfo{{Name: "main", CanConnect: true, Default: true}}) {
		t.Errorf("databases = %+v, %v", dbs, err)
	}
	if _, err := m.Schema(context.Background(), id, "other", false); err == nil {
		t.Error("another database opened")
	}
}

func TestSQLiteExplain(t *testing.T) {
	m, id := sqliteManager(t, sqliteFile(t, "app.db"), false)
	explain := func(sql string, analyze bool) (*ExplainResult, error) {
		return m.Explain(context.Background(), id, "", "", sql, analyze, false)
	}
	res, err := explain("SELECT * FROM users u WHERE email = ';' UNION SELECT * FROM users ORDER BY 1;", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(res.Lines) < 4 || res.Lines[0].Depth != 0 || res.Lines[1].Depth != 1 || !strings.Contains(res.Raw, "USING INDEX users_email") || res.Plan != nil {
		t.Errorf("plan = %+v", res)
	}
	if _, err := explain("SELECT 1; DELETE FROM users", false); err == nil || !strings.Contains(err.Error(), "one statement") {
		t.Errorf("two statements: %v", err)
	}
	if _, err := explain("SELECT 1", true); err == nil || !strings.Contains(err.Error(), "EXPLAIN ANALYZE") {
		t.Errorf("analyze: %v", err)
	}
	if _, err := explain("DELETE FROM users", false); err != nil {
		t.Errorf("explaining a DELETE: %v", err)
	}
	if n := query1(t, m, id, "SELECT count(*) FROM users"); n != int64(2) {
		t.Errorf("explain ran the statement: %v rows left", n)
	}
}

func TestSQLiteBadFiles(t *testing.T) {
	dir := t.TempDir()
	missing := filepath.Join(dir, "missing.db")
	text := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(text, []byte(strings.Repeat("not a database\n", 100)), 0o600); err != nil {
		t.Fatal(err)
	}
	m := NewManager(nil)
	for path, want := range map[string]string{missing: "missing.db", dir: "is not a file", text: "not a database", "app.db": "full path"} {
		if err := m.Test(context.Background(), Connection{Driver: SQLite, Path: path}, ptr("")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v, want %q", path, err, want)
		}
	}
	if _, err := os.Stat(missing); err == nil {
		t.Error("testing a mistyped path created the file")
	}
}

func query1(t *testing.T, m *Manager, id, sql string) any {
	t.Helper()
	res, err := m.Query(context.Background(), id, "", "", sql, 1)
	if err != nil || len(res.Rows) != 1 {
		t.Fatalf("%s: %+v, %v", sql, res, err)
	}
	return res.Rows[0][0]
}

func (m *Manager) isRunning(queryID string) bool {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.running[queryID] != nil
}
