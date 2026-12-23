package db

import (
	"context"
	"database/sql"
	"fmt"
	"slices"
	"strings"
)

// sqliteTablesSQL leaves out SQLite's own tables and the shadow tables behind virtual ones.
const sqliteTablesSQL = `
SELECT name, CASE type WHEN 'view' THEN 'view' ELSE 'table' END
FROM pragma_table_list
WHERE schema = 'main' AND type <> 'shadow' AND name NOT LIKE 'sqlite\_%' ESCAPE '\'
ORDER BY name`

// sqliteIndexesSQL has one row per index column. An expression has no name; an index SQLite
// made for a constraint has no statement.
const sqliteIndexesSQL = `
SELECT l.name, l."unique", l.origin, coalesce(x.name, ''), x."desc", coalesce(m.sql, '')
FROM pragma_index_list(?1, 'main') AS l
JOIN pragma_index_xinfo(l.name, 'main') AS x ON x."key" = 1
LEFT JOIN main.sqlite_schema AS m ON m.type = 'index' AND m.name = l.name
ORDER BY l.name, x.seqno`

// sqliteForeignKeysSQL lists the keys as declared: SQLite numbers them from the last one.
const sqliteForeignKeysSQL = `
SELECT id, "from", "table", coalesce("to", ''), on_update, on_delete
FROM pragma_foreign_key_list(?1, 'main')
ORDER BY id DESC, seq`

func (s *sqliteSession) Schema(ctx context.Context) (Schema, error) {
	conn, err := s.conn(ctx)
	if err != nil {
		return Schema{}, err
	}
	defer conn.Close()
	var tables []Table
	err = sqliteEach(ctx, conn, sqliteTablesSQL, nil, func(rows *sql.Rows) error {
		t := Table{Schema: sqliteMain}
		err := rows.Scan(&t.Name, &t.Kind)
		tables = append(tables, t)
		return err
	})
	if err != nil {
		return Schema{}, fmt.Errorf("sqlite schema: %w", err)
	}
	for i := range tables {
		// One by one: a view of a dropped table, or a virtual table of an unknown module,
		// fails to describe itself and would take the whole list down with it.
		if err := sqliteDescribe(ctx, conn, &tables[i]); err != nil && ctx.Err() != nil {
			return Schema{}, ctx.Err()
		}
	}
	return Schema{Tables: tables}, nil
}

// sqliteDescribe reads a table's columns (generated ones included), keys and indexes.
func sqliteDescribe(ctx context.Context, conn *sql.Conn, t *Table) error {
	t.Columns = []Column{}
	type keyColumn struct {
		name     string
		position int
	}
	var primary []keyColumn
	err := sqliteEach(ctx, conn, "SELECT name, type, pk FROM pragma_table_xinfo(?1, 'main') WHERE hidden <> 1 ORDER BY cid", []any{t.Name}, func(rows *sql.Rows) error {
		var c Column
		var position int
		err := rows.Scan(&c.Name, &c.Type, &position)
		t.Columns = append(t.Columns, c)
		if position > 0 {
			primary = append(primary, keyColumn{c.Name, position})
		}
		return err
	})
	if err != nil || t.Kind == "view" {
		return err
	}
	if len(primary) > 0 {
		slices.SortFunc(primary, func(a, b keyColumn) int { return a.position - b.position })
		key := TableKey{Name: "primary key", Kind: "primary key"}
		for _, c := range primary {
			key.Columns = append(key.Columns, c.name)
		}
		key.Definition = "PRIMARY KEY (" + identList(key.Columns, sqliteName) + ")"
		t.Keys = append(t.Keys, key)
	}
	if err := sqliteIndexes(ctx, conn, t); err != nil {
		return err
	}
	return sqliteForeignKeys(ctx, conn, t)
}

func sqliteIndexes(ctx context.Context, conn *sql.Conn, t *Table) error {
	type part struct {
		column     string
		descending bool
	}
	parts := map[string][]part{}
	origins := map[string]string{} // "c": CREATE INDEX, "u": UNIQUE, "pk": PRIMARY KEY
	err := sqliteEach(ctx, conn, sqliteIndexesSQL, []any{t.Name}, func(rows *sql.Rows) error {
		var x TableIndex
		var p part
		var origin string
		if err := rows.Scan(&x.Name, &x.Unique, &origin, &p.column, &p.descending, &x.Definition); err != nil {
			return err
		}
		if _, known := origins[x.Name]; !known {
			x.Primary = origin == "pk"
			origins[x.Name] = origin
			t.Indexes = append(t.Indexes, x)
		}
		parts[x.Name] = append(parts[x.Name], p)
		return nil
	})
	if err != nil {
		return err
	}
	for i := range t.Indexes {
		x := &t.Indexes[i]
		written := sqliteIndexTerms(x.Definition)
		var shown []string
		for n, p := range parts[x.Name] {
			term := sqliteName(p.column)
			if p.column == "" {
				p.column = "expression"
				if len(written) == len(parts[x.Name]) {
					p.column = written[n]
				}
				term = p.column
			} else if p.descending {
				term += " DESC"
			}
			x.Columns = append(x.Columns, p.column)
			shown = append(shown, term)
		}
		list := " (" + strings.Join(shown, ", ") + ")"
		switch origins[x.Name] {
		case "pk":
			x.Definition = "PRIMARY KEY" + list
		case "u":
			x.Definition = "UNIQUE" + list
			t.Keys = append(t.Keys, TableKey{Name: x.Name, Kind: "unique", Columns: x.Columns, Definition: x.Definition})
		}
	}
	return nil
}

// sqliteForeignKeys adds the foreign keys, named after the table they reference: SQLite
// doesn't tell the name of a constraint.
func sqliteForeignKeys(ctx context.Context, conn *sql.Conn, t *Table) error {
	var parts []foreignKeyPart
	err := sqliteEach(ctx, conn, sqliteForeignKeysSQL, []any{t.Name}, func(rows *sql.Rows) error {
		p := foreignKeyPart{tableRef: tableRef{t.Schema, t.Name}}
		var target string
		err := rows.Scan(&p.id, &p.column, &target, &p.targetColumn, &p.onUpdate, &p.onDelete)
		p.name, p.target = "→ "+target, sqliteName(target)
		parts = append(parts, p)
		return err
	})
	if err != nil {
		return err
	}
	for _, k := range foreignKeys(parts, sqliteName) {
		t.Keys = append(t.Keys, k.key)
	}
	return nil
}

// sqliteEach hands each row of a metadata query to scan.
func sqliteEach(ctx context.Context, conn *sql.Conn, query string, args []any, scan func(*sql.Rows) error) error {
	rows, err := conn.QueryContext(ctx, query, args...)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		if err := scan(rows); err != nil {
			return err
		}
	}
	return rows.Err()
}

// sqliteIndexTerms splits the list of a CREATE INDEX statement: "(a, lower(b))" is a and
// lower(b). nil when it has none.
func sqliteIndexTerms(statement string) []string {
	var terms []string
	depth, start := 0, 0
	for i := 0; i < len(statement); i++ {
		switch c := statement[i]; c {
		case '\'', '"', '`', '[':
			if c == '[' {
				c = ']'
			}
			// A doubled quote ends one text and starts the next: the same to this loop.
			end := strings.IndexByte(statement[i+1:], c)
			if end < 0 {
				return nil
			}
			i += end + 1
		case '(':
			if depth++; depth == 1 {
				start = i + 1
			}
		case ',', ')':
			if depth == 1 {
				terms = append(terms, strings.TrimSpace(statement[start:i]))
				start = i + 1
			}
			if c == ')' {
				if depth--; depth == 0 {
					return terms
				}
			}
		}
	}
	return nil
}

// sqliteName quotes a name for display, when it needs it.
func sqliteName(name string) string {
	if plainIdent.MatchString(name) {
		return name
	}
	return sqliteIdent(name)
}
