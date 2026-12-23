package db

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"net"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/go-sql-driver/mysql"
)

// mysqlSession is a pool of connections to one database of a MySQL or MariaDB server.
type mysqlSession struct {
	db       *sql.DB
	readOnly bool
}

func openMySQL(c Connection, password string) (*mysqlSession, error) {
	connector, err := mysql.NewConnector(mysqlConfig(c, password))
	if err != nil {
		return nil, fmt.Errorf("mysql config: %w", err)
	}
	db := sql.OpenDB(connector)
	db.SetConnMaxIdleTime(5 * time.Minute)
	return &mysqlSession{db: db, readOnly: c.ReadOnly}, nil
}

// mysqlConfig keeps the driver's defaults that matter for safety: one statement per call
// (no multiStatements) and no file of this machine sent to the server (LOAD DATA LOCAL).
func mysqlConfig(c Connection, password string) *mysql.Config {
	cfg := mysql.NewConfig()
	cfg.Net = "tcp"
	cfg.Addr = net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
	cfg.User = c.User
	cfg.Passwd = password
	cfg.DBName = c.DefaultDatabase()
	cfg.Timeout = 10 * time.Second
	cfg.Logger = &mysql.NopLogger{} // errors are returned; nothing belongs on Flint's stderr
	switch {
	case c.TLS && c.TLSInsecure:
		cfg.TLSConfig = "skip-verify"
	case c.TLS:
		cfg.TLSConfig = "true" // certificate and host name verified
	default:
		cfg.TLSConfig = "preferred" // like Postgres' sslmode=prefer
	}
	return cfg
}

func (s *mysqlSession) Ping(ctx context.Context) error { return s.db.PingContext(ctx) }

func (s *mysqlSession) Close() { _ = s.db.Close() }

func (s *mysqlSession) Query(ctx context.Context, sql string, limit int) (*QueryResult, error) {
	if err := refuseLoneTransaction(sql); err != nil {
		return nil, err
	}
	if firstKeyword(sql) == "USE" {
		return nil, errors.New("each statement runs on its own: pick the database next to the connection instead of USE")
	}
	if s.readOnly {
		if err := mysqlReads(sql); err != nil {
			return nil, err
		}
	}
	return s.run(ctx, sql, limit, s.readOnly)
}

// mysqlReads requires a statement that reads, for a read-only connection. The server
// enforces the rest in a read-only session (see run), except for what is refused here:
// a query that writes a file on the server, and a comment the server executes, which could
// turn the statement into another one than the first keyword says. The words are looked for
// everywhere, also in strings: a false positive costs a rewording.
func mysqlReads(sql string) error {
	if !isReadStatement(sql) {
		return ErrReadOnly
	}
	lower := strings.ToLower(sql)
	for _, word := range []string{"outfile", "dumpfile", "/*!", "/*m!"} {
		if strings.Contains(lower, word) {
			return fmt.Errorf("connection is read-only: a statement with %q in it is not allowed", word)
		}
	}
	return nil
}

// run executes one statement on a connection of its own. Cancelling ctx, or reaching the
// limit, stops it on the server. With readOnly the session is made read-only first, every
// time, so that nothing done to it before can have switched that off.
func (s *mysqlSession) run(ctx context.Context, stmt string, limit int, readOnly bool) (*QueryResult, error) {
	start := time.Now()
	conn, err := s.db.Conn(ctx)
	if err != nil {
		return nil, err
	}
	defer conn.Close()
	var id int64
	if err := conn.QueryRowContext(ctx, "SELECT CONNECTION_ID()").Scan(&id); err != nil {
		return nil, contextError(ctx, err)
	}

	// Left to itself the driver answers a cancelled context by hanging up, and the server
	// works on until it notices. So the statement gets a context of its own, ended only
	// after the server was told.
	runCtx, hangUp := context.WithCancel(context.WithoutCancel(ctx))
	defer hangUp()
	abort := sync.OnceFunc(func() {
		s.kill(id)
		hangUp()
	})
	stop := context.AfterFunc(ctx, abort)
	keep := isReadStatement(stmt) || isMySQLChange(stmt)
	defer func() {
		if !stop() {
			abort() // waits for a kill under way, which must not hit the connection's next user
			keep = false
		}
		if !keep {
			discard(conn)
		}
	}()

	if readOnly {
		// Not START TRANSACTION READ ONLY: DDL ends such a transaction first and then runs.
		if _, err := conn.ExecContext(runCtx, "SET SESSION TRANSACTION READ ONLY"); err != nil {
			return nil, contextError(ctx, err)
		}
		keep = keep && s.readOnly
	}

	rows, err := conn.QueryContext(runCtx, stmt)
	if err != nil {
		return nil, contextError(ctx, err)
	}
	defer rows.Close()
	res, err := collectRows(rows, limit, mysqlCell)
	if err != nil {
		return nil, contextError(ctx, err)
	}
	if ctx.Err() != nil {
		return nil, ctx.Err() // a killed SLEEP() returns a row, not an error
	}
	if res.Truncated && isReadStatement(stmt) {
		// Closing the rows would read the rest of them first. Only for reads: killing an
		// INSERT … RETURNING would undo it.
		abort()
		keep = false
	}
	if len(res.Columns) == 0 {
		_ = rows.Close()
		var changed int64
		if err := conn.QueryRowContext(runCtx, "SELECT ROW_COUNT()").Scan(&changed); err == nil {
			res.Affected = max(changed, 0) // -1 when the statement counts nothing
		}
	}
	return res.finish(stmt, start), nil
}

// isMySQLChange reports a plain data change. Other statements (SET, CREATE TEMPORARY
// TABLE, LOCK TABLES, CALL) may leave something behind in the session.
func isMySQLChange(sql string) bool {
	switch firstKeyword(sql) {
	case "INSERT", "UPDATE", "DELETE", "REPLACE":
		return true
	}
	return false
}

// kill stops the statement running on the server's connection id.
func (s *mysqlSession) kill(id int64) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, _ = s.db.ExecContext(ctx, "KILL QUERY "+strconv.FormatInt(id, 10))
}

func mysqlCell(col *Column, v any) any {
	switch x := v.(type) {
	case []byte:
		if col.Type == "BIT" && len(x) <= 8 {
			var n uint64
			for _, b := range x {
				n = n<<8 | uint64(b)
			}
			return normalize(n)
		}
	case float32:
		// Widened by its text: 1.1 stays 1.1 instead of becoming 1.100000023841858.
		if f, err := strconv.ParseFloat(strconv.FormatFloat(float64(x), 'g', -1, 32), 64); err == nil {
			return normalize(f)
		}
	}
	return normalize(v)
}

// introspect runs a metadata query and hands each row to scan.
func (s *mysqlSession) introspect(ctx context.Context, sql string, scan func(row []any)) error {
	res, err := s.run(ctx, sql, math.MaxInt, s.readOnly)
	if err != nil {
		return err
	}
	for _, row := range res.Rows {
		scan(row)
	}
	return nil
}

// mysqlSchemaSQL introspects the session's database only. The second sort key keeps tables
// apart whose names differ in case only: information_schema compares without it.
const mysqlSchemaSQL = `
SELECT c.TABLE_SCHEMA, c.TABLE_NAME, IF(t.TABLE_TYPE LIKE '%VIEW', 'view', 'table'), c.COLUMN_NAME, c.COLUMN_TYPE
FROM information_schema.COLUMNS AS c
INNER JOIN information_schema.TABLES AS t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
WHERE c.TABLE_SCHEMA = DATABASE()
ORDER BY c.TABLE_NAME, BINARY c.TABLE_NAME, c.ORDINAL_POSITION`

func (s *mysqlSession) Schema(ctx context.Context) (Schema, error) {
	var collected []schemaRow
	err := s.introspect(ctx, mysqlSchemaSQL, func(row []any) {
		collected = append(collected, schemaRow{
			schema: cell(row, 0), table: cell(row, 1), kind: cell(row, 2), column: cell(row, 3), colType: cell(row, 4),
		})
	})
	if err != nil {
		return Schema{}, fmt.Errorf("mysql schema: %w", err)
	}
	return Schema{Tables: groupTables(collected)}, nil
}

// mysqlDatabasesSQL is SHOW DATABASES: the server hides what the user can't see.
const mysqlDatabasesSQL = `
SELECT SCHEMA_NAME, COALESCE(SCHEMA_NAME = DATABASE(), 0)
FROM information_schema.SCHEMATA
ORDER BY SCHEMA_NAME`

func (s *mysqlSession) Databases(ctx context.Context) ([]DatabaseInfo, error) {
	dbs := []DatabaseInfo{}
	err := s.introspect(ctx, mysqlDatabasesSQL, func(row []any) {
		dbs = append(dbs, DatabaseInfo{Name: cell(row, 0), CanConnect: true, Default: truthy(row, 1)})
	})
	if err != nil {
		return nil, fmt.Errorf("mysql databases: %w", err)
	}
	return dbs, nil
}
