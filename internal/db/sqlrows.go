package db

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"strings"
	"time"
)

// What the database/sql engines (SQLite, MySQL) share. A console statement never leaves
// state behind for the next one: they may run on different connections.

// collectRows reads at most limit rows into res. cell turns a driver value into the one
// shown and may fill in a column type the engine did not declare. The caller closes rows.
func collectRows(rows *sql.Rows, limit int, cell func(col *Column, v any) any) (*QueryResult, error) {
	types, err := rows.ColumnTypes()
	if err != nil {
		return nil, err
	}
	res := &QueryResult{Rows: [][]any{}, Columns: make([]Column, len(types))}
	values, targets := make([]any, len(types)), make([]any, len(types))
	for i, t := range types {
		res.Columns[i] = Column{Name: t.Name(), Type: t.DatabaseTypeName()}
		targets[i] = &values[i]
	}
	for rows.Next() {
		if len(res.Rows) >= limit {
			res.Truncated = true
			return res, nil
		}
		if err := rows.Scan(targets...); err != nil {
			return nil, err
		}
		row := make([]any, len(values))
		for i, v := range values {
			row[i] = cell(&res.Columns[i], v)
		}
		res.Rows = append(res.Rows, row)
	}
	return res, rows.Err()
}

// finish fills in what the result bar shows about a run.
func (r *QueryResult) finish(sql string, start time.Time) *QueryResult {
	r.Command = orText(firstKeyword(sql), "OK")
	r.ElapsedMs = time.Since(start).Milliseconds()
	return r
}

// discard closes the connection for good instead of returning it to the pool.
func discard(conn *sql.Conn) {
	_ = conn.Raw(func(any) error { return driver.ErrBadConn })
}

// refuseLoneTransaction refuses a statement that only opens a transaction. The next
// statement would run outside of it and be committed at once, whatever ROLLBACK follows.
func refuseLoneTransaction(stmt string) error {
	if strings.Contains(trimStatement(stmt), ";") {
		return nil // a script (or a compound statement) that ends what it begins
	}
	switch firstKeyword(stmt) {
	case "BEGIN", "SAVEPOINT":
	case "START":
		if !strings.Contains(strings.ToUpper(stmt), "TRANSACTION") {
			return nil // START REPLICA
		}
	default:
		return nil
	}
	return errors.New("each statement runs on its own, so a transaction can't stay open between two of them")
}

// trimStatement drops surrounding whitespace and trailing semicolons.
func trimStatement(sql string) string {
	return strings.TrimRight(strings.TrimSpace(sql), "; \t\r\n")
}

// contextError prefers the reason a run was stopped over the error the driver made of it.
func contextError(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	return err
}
