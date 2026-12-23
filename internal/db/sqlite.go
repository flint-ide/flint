package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// sqliteMain is the name SQLite gives the database of the opened file.
const sqliteMain = "main"

// sqliteSession is one SQLite database file. It keeps no connection open: opening a file
// costs next to nothing, while an idle handle would keep showing a file that was replaced
// (a test suite recreating its database) and block its deletion on Windows.
type sqliteSession struct {
	db       *sql.DB
	path     string
	readOnly bool
}

func openSQLite(c Connection) (*sqliteSession, error) {
	if c.DefaultDatabase() != sqliteMain {
		return nil, fmt.Errorf("a SQLite connection has one database, %q", sqliteMain)
	}
	db, err := sql.Open("sqlite", sqliteDSN(c.Path, c.ReadOnly))
	if err != nil {
		return nil, fmt.Errorf("sqlite: %w", err)
	}
	db.SetMaxIdleConns(0)
	return &sqliteSession{db: db, path: c.Path, readOnly: c.ReadOnly}, nil
}

// sqliteDSN is the file as a SQLite URI, so no character of its name can add an option.
func sqliteDSN(path string, readOnly bool) string {
	path = filepath.ToSlash(path)
	if !strings.HasPrefix(path, "/") {
		path = "/" + path // C:/data/app.db
	}
	mode := "rw" // never "rwc": a mistyped path must not create an empty database
	if readOnly {
		mode = "ro"
	}
	q := url.Values{}
	q.Set("mode", mode)
	q.Add("_pragma", "busy_timeout(5000)")
	// The file may come from anyone: functions named in its schema (views, triggers,
	// defaults) are not trusted, and damaged pages are looked for while reading.
	q.Add("_pragma", "trusted_schema(0)")
	q.Add("_pragma", "cell_size_check(1)")
	u := url.URL{Scheme: "file", Path: path, RawQuery: q.Encode()}
	return u.String()
}

// conn opens the file for one statement.
func (s *sqliteSession) conn(ctx context.Context) (*sql.Conn, error) {
	// Checked first: SQLite's own error is "unable to open database file" for all of these,
	// and opening a FIFO would wait forever.
	info, err := os.Stat(s.path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a file", s.path)
	}
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	if s.readOnly {
		// mode=ro covers this file only: ATTACH would still create another one, and so would
		// VACUUM INTO, which attaches its target.
		if _, err := sqlite.Limit(conn, sqlite3.SQLITE_LIMIT_ATTACHED, 0); err != nil {
			_ = conn.Close()
			return nil, err
		}
	}
	return conn, nil
}

func (s *sqliteSession) Ping(ctx context.Context) error {
	conn, err := s.conn(ctx)
	if err != nil {
		return err
	}
	defer conn.Close()
	// Reads the header: anything opens as a database until its first page is needed.
	var n int
	return conn.QueryRowContext(ctx, "SELECT count(*) FROM main.sqlite_schema").Scan(&n)
}

func (s *sqliteSession) Close() { _ = s.db.Close() }

func (s *sqliteSession) Query(ctx context.Context, sql string, limit int) (*QueryResult, error) {
	if err := refuseLoneTransaction(sql); err != nil {
		return nil, err
	}
	start := time.Now()
	conn, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()

	before, err := sqliteChanges(ctx, conn)
	if err != nil {
		return nil, err
	}
	res, err := sqliteRows(ctx, conn, sql, limit)
	if err != nil {
		return nil, contextError(ctx, err)
	}
	if after, err := sqliteChanges(ctx, conn); err == nil && len(res.Columns) == 0 {
		res.Affected = after - before
	}
	return res.finish(sql, start), nil
}

// sqliteChanges counts the rows changed since the file was opened.
func sqliteChanges(ctx context.Context, conn *sql.Conn) (n int64, err error) {
	err = conn.QueryRowContext(ctx, "SELECT total_changes()").Scan(&n)
	return n, err
}

func sqliteRows(ctx context.Context, conn *sql.Conn, stmt string, limit int) (*QueryResult, error) {
	rows, err := conn.QueryContext(ctx, stmt)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	if exact, err := sqliteExactDates(rows, stmt); err != nil {
		return nil, err
	} else if exact != "" {
		if again, err := conn.QueryContext(ctx, exact); err == nil {
			_ = rows.Close()
			rows = again
		}
	}
	return collectRows(rows, limit, sqliteCell)
}

// sqliteExactDates rewrites a query so that date columns arrive as stored, or returns ""
// when there is nothing to rewrite. The driver parses text of columns declared DATE,
// DATETIME or TIMESTAMP into a time, which forgets how it was written ("…T10:00Z" or
// "… 10:00"), and that text is what a WHERE has to match. An expression has no declared
// type, so the unary plus, which leaves every value alone, turns the parsing off.
func sqliteExactDates(rows *sql.Rows, stmt string) (string, error) {
	types, err := rows.ColumnTypes()
	if err != nil {
		return "", err
	}
	stmt = trimStatement(stmt)
	dates := false
	names, columns := make([]string, len(types)), make([]string, len(types))
	for i, t := range types {
		names[i] = fmt.Sprintf("c%d", i)
		columns[i] = names[i]
		if isSQLiteDate(t.DatabaseTypeName()) {
			dates = true
			columns[i] = "+" + columns[i]
		}
		columns[i] += " AS " + sqliteIdent(t.Name())
	}
	// analyzeModifies also stands for "running it twice is not harmless".
	if !dates || strings.Contains(stripLiterals(stmt), ";") || analyzeModifies(stmt) {
		return "", nil
	}
	return fmt.Sprintf("WITH flint_result(%s) AS (%s\n) SELECT %s FROM flint_result",
		strings.Join(names, ", "), stmt, strings.Join(columns, ", ")), nil
}

func isSQLiteDate(declared string) bool {
	return declared == "DATE" || declared == "DATETIME" || declared == "TIMESTAMP"
}

func sqliteIdent(name string) string {
	return `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
}

// sqliteCell names the storage class of a column without a declared type (an expression)
// after its first value.
func sqliteCell(col *Column, v any) any {
	if col.Type == "" {
		switch v.(type) {
		case int64:
			col.Type = "INTEGER"
		case float64:
			col.Type = "REAL"
		case string:
			col.Type = "TEXT"
		case []byte:
			col.Type = "BLOB"
		}
	}
	if t, ok := v.(time.Time); ok { // a date sqliteExactDates could not keep (RETURNING)
		if col.Type == "DATE" && t.Equal(t.Truncate(24*time.Hour)) {
			return t.Format(time.DateOnly)
		}
		return t.Format("2006-01-02 15:04:05.999999999")
	}
	return normalize(v)
}

// Explain runs EXPLAIN QUERY PLAN, which doesn't execute the statement. SQLite can't
// measure a run, so there is no analyze.
func (s *sqliteSession) Explain(ctx context.Context, sql string, analyze bool) (*ExplainResult, error) {
	if analyze {
		return nil, errors.New("SQLite has no EXPLAIN ANALYZE")
	}
	target, err := explainTarget(sql)
	if err != nil {
		return nil, err
	}
	// The prefix covers the first statement only; the others would run.
	if strings.Contains(stripLiterals(target), ";") {
		return nil, errors.New("EXPLAIN takes one statement at a time")
	}
	stmt := "EXPLAIN QUERY PLAN " + target
	start := time.Now()
	conn, err := s.conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, stmt)
	if err != nil {
		return nil, contextError(ctx, err)
	}
	defer rows.Close()
	res := &ExplainResult{Driver: SQLite, Statement: stmt}
	depth := map[int]int{0: -1} // by node id; 0 is the root, which has no row
	var raw strings.Builder
	for rows.Next() {
		var id, parent, unused int
		var detail string
		if err := rows.Scan(&id, &parent, &unused, &detail); err != nil {
			return nil, err
		}
		depth[id] = depth[parent] + 1
		res.Lines = append(res.Lines, ExplainLine{Depth: depth[id], Text: detail})
		raw.WriteString(strings.Repeat("  ", depth[id]) + detail + "\n")
	}
	if err := rows.Err(); err != nil {
		return nil, contextError(ctx, err)
	}
	res.Raw = strings.TrimRight(raw.String(), "\n")
	res.ElapsedMs = time.Since(start).Milliseconds()
	return res, nil
}

// sqliteTablesSQL leaves out SQLite's own tables and the shadow tables behind virtual ones.
const sqliteTablesSQL = `
SELECT name, CASE type WHEN 'view' THEN 'view' ELSE 'table' END
FROM pragma_table_list
WHERE schema = 'main' AND type <> 'shadow' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
ORDER BY name`

func (s *sqliteSession) Schema(ctx context.Context) (Schema, error) {
	conn, err := s.conn(ctx)
	if err != nil {
		return Schema{}, err
	}
	defer conn.Close()
	rows, err := conn.QueryContext(ctx, sqliteTablesSQL)
	if err != nil {
		return Schema{}, fmt.Errorf("sqlite schema: %w", err)
	}
	defer rows.Close()
	var tables []Table
	for rows.Next() {
		t := Table{Schema: sqliteMain}
		if err := rows.Scan(&t.Name, &t.Kind); err != nil {
			return Schema{}, err
		}
		tables = append(tables, t)
	}
	if err := rows.Err(); err != nil {
		return Schema{}, fmt.Errorf("sqlite schema: %w", err)
	}
	for i := range tables {
		// One by one: a view of a dropped table, or a virtual table of an unknown module,
		// fails to describe itself and would take the whole list down with it.
		tables[i].Columns, err = sqliteColumns(ctx, conn, tables[i].Name)
		if err != nil && ctx.Err() != nil {
			return Schema{}, ctx.Err()
		}
	}
	return Schema{Tables: tables}, nil
}

// sqliteColumns lists a table's columns, generated ones included; never nil.
func sqliteColumns(ctx context.Context, conn *sql.Conn, table string) ([]Column, error) {
	columns := []Column{}
	rows, err := conn.QueryContext(ctx,
		"SELECT name, type FROM pragma_table_xinfo(?, 'main') WHERE hidden <> 1 ORDER BY cid", table)
	if err != nil {
		return columns, err
	}
	defer rows.Close()
	for rows.Next() {
		var c Column
		if err := rows.Scan(&c.Name, &c.Type); err != nil {
			return columns, err
		}
		columns = append(columns, c)
	}
	return columns, rows.Err()
}

// Databases lists the file as the connection's only database.
func (s *sqliteSession) Databases(context.Context) ([]DatabaseInfo, error) {
	return []DatabaseInfo{{Name: sqliteMain, CanConnect: true, Default: true}}, nil
}
