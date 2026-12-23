package db

import (
	"regexp"
	"strings"
)

// Schema is the introspection of one database.
type Schema struct {
	// Tables holds tables and views: the relations autocomplete and the SQL agent see.
	Tables []Table `json:"tables"`
	// Objects holds everything else the schema tree lists (Postgres only).
	Objects []SchemaObject `json:"objects"`
}

// SchemaObject is a non-relation object of a schema.
type SchemaObject struct {
	Schema string `json:"schema"`
	Name   string `json:"name"`
	Kind   string `json:"kind"` // "function", "procedure", "aggregate" or "sequence"
	// Arguments tells overloads apart; Returns is "" for procedures and sequences.
	Arguments string `json:"arguments"`
	Returns   string `json:"returns"`
	// Parameters is what a call passes, in order (functions and procedures).
	Parameters []Parameter `json:"parameters"`
}

// Parameter is one argument of a call.
type Parameter struct {
	Name       string `json:"name"` // "" when undeclared
	Type       string `json:"type"`
	HasDefault bool   `json:"hasDefault"`
	Variadic   bool   `json:"variadic"`
}

// TableKey is a primary key, foreign key or unique constraint.
type TableKey struct {
	Name       string   `json:"name"`
	Kind       string   `json:"kind"` // "primary key", "foreign key" or "unique"
	Columns    []string `json:"columns"`
	Definition string   `json:"definition"`
}

// TableIndex is an index (in ClickHouse, a data skipping index).
type TableIndex struct {
	Name string `json:"name"`
	// Columns are the key columns in index order; an expression appears as its text.
	Columns    []string `json:"columns"`
	Unique     bool     `json:"unique"`
	Primary    bool     `json:"primary"`
	Definition string   `json:"definition"`
}

type tableRef struct{ schema, table string }

type keyRow struct {
	tableRef
	key TableKey
}

type indexRow struct {
	tableRef
	index TableIndex
}

// withDetails returns a copy of tables with each key and index on its table.
func withDetails(tables []Table, keys []keyRow, indexes []indexRow) []Table {
	out := append([]Table{}, tables...)
	at := make(map[tableRef]int, len(out))
	for i, t := range out {
		at[tableRef{t.Schema, t.Name}] = i
	}
	for _, k := range keys {
		if i, ok := at[k.tableRef]; ok {
			out[i].Keys = append(out[i].Keys, k.key)
		}
	}
	for _, x := range indexes {
		if i, ok := at[x.tableRef]; ok {
			out[i].Indexes = append(out[i].Indexes, x.index)
		}
	}
	return out
}

// complete returns s with every nil slice replaced by an empty one: the frontend gets
// arrays, never null.
func (s Schema) complete() Schema {
	tables := make([]Table, len(s.Tables))
	for i, t := range s.Tables {
		t.Columns = orEmpty(t.Columns)
		t.Keys = orEmpty(t.Keys)
		t.Indexes = orEmpty(t.Indexes)
		tables[i] = t
	}
	objects := make([]SchemaObject, len(s.Objects))
	for i, o := range s.Objects {
		o.Parameters = orEmpty(o.Parameters)
		objects[i] = o
	}
	return Schema{Tables: tables, Objects: objects}
}

func orEmpty[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// plainIdent are the names shown without quotes in a definition.
var plainIdent = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_$]*$`)

func identList(names []string, ident func(string) string) string {
	shown := make([]string, len(names))
	for i, name := range names {
		shown[i] = ident(name)
	}
	return strings.Join(shown, ", ")
}

// foreignKeyPart is one column of a foreign key, for the engines that list them so.
type foreignKeyPart struct {
	tableRef
	id   int // tells keys of the same name apart (SQLite)
	name string
	// target is the referenced table as shown; targetColumn is "" for its primary key.
	column, target, targetColumn string
	onUpdate, onDelete           string
}

// foreignKeys groups parts, which are in order, into keys and writes their definitions.
func foreignKeys(parts []foreignKeyPart, ident func(string) string) []keyRow {
	var out []keyRow
	for start := 0; start < len(parts); {
		first := parts[start]
		end := start
		var columns, targets []string
		for ; end < len(parts) && parts[end].tableRef == first.tableRef && parts[end].id == first.id && parts[end].name == first.name; end++ {
			columns = append(columns, parts[end].column)
			if parts[end].targetColumn != "" {
				targets = append(targets, parts[end].targetColumn)
			}
		}
		definition := "FOREIGN KEY (" + identList(columns, ident) + ") REFERENCES " + first.target
		if len(targets) > 0 {
			definition += " (" + identList(targets, ident) + ")"
		}
		for _, rule := range []struct{ event, action string }{{"UPDATE", first.onUpdate}, {"DELETE", first.onDelete}} {
			// RESTRICT and NO ACTION are the defaults of MariaDB and the others.
			if rule.action != "" && rule.action != "NO ACTION" && rule.action != "RESTRICT" {
				definition += " ON " + rule.event + " " + rule.action
			}
		}
		out = append(out, keyRow{first.tableRef, TableKey{Name: first.name, Kind: "foreign key", Columns: columns, Definition: definition}})
		start = end
	}
	return out
}
