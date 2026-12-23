package db

import (
	"context"
	"fmt"
	"math"
	"slices"
	"strings"
)

// The schema queries cover the session's database only. The second sort key keeps tables
// apart whose names differ in case only: information_schema compares without it.

const mysqlSchemaSQL = `
SELECT c.TABLE_SCHEMA, c.TABLE_NAME, IF(t.TABLE_TYPE LIKE '%VIEW', 'view', 'table'), c.COLUMN_NAME, c.COLUMN_TYPE
FROM information_schema.COLUMNS AS c
INNER JOIN information_schema.TABLES AS t ON t.TABLE_SCHEMA = c.TABLE_SCHEMA AND t.TABLE_NAME = c.TABLE_NAME
WHERE c.TABLE_SCHEMA = DATABASE()
ORDER BY c.TABLE_NAME, BINARY c.TABLE_NAME, c.ORDINAL_POSITION`

// mysqlIndexesSQL has one row per index column. Every column of the view, because EXPRESSION
// exists in MySQL 8 only.
const mysqlIndexesSQL = `
SELECT * FROM information_schema.STATISTICS
WHERE TABLE_SCHEMA = DATABASE()
ORDER BY TABLE_NAME, BINARY TABLE_NAME, INDEX_NAME, SEQ_IN_INDEX`

const mysqlForeignKeysSQL = `
SELECT k.TABLE_SCHEMA, k.TABLE_NAME, k.CONSTRAINT_NAME, k.COLUMN_NAME,
       IF(k.REFERENCED_TABLE_SCHEMA = k.TABLE_SCHEMA, '', k.REFERENCED_TABLE_SCHEMA),
       k.REFERENCED_TABLE_NAME, k.REFERENCED_COLUMN_NAME, r.UPDATE_RULE, r.DELETE_RULE
FROM information_schema.KEY_COLUMN_USAGE AS k
INNER JOIN information_schema.REFERENTIAL_CONSTRAINTS AS r
  ON r.CONSTRAINT_SCHEMA = k.CONSTRAINT_SCHEMA AND r.CONSTRAINT_NAME = k.CONSTRAINT_NAME
  AND r.TABLE_NAME = k.TABLE_NAME AND BINARY r.TABLE_NAME = BINARY k.TABLE_NAME
WHERE k.TABLE_SCHEMA = DATABASE() AND k.REFERENCED_TABLE_NAME IS NOT NULL
ORDER BY k.TABLE_NAME, BINARY k.TABLE_NAME, k.CONSTRAINT_NAME, k.ORDINAL_POSITION`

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
	res, err := s.run(ctx, mysqlIndexesSQL, math.MaxInt, s.readOnly)
	if err != nil {
		return Schema{}, fmt.Errorf("mysql indexes: %w", err)
	}
	keys, indexes := mysqlIndexes(res)
	var parts []foreignKeyPart
	err = s.introspect(ctx, mysqlForeignKeysSQL, func(row []any) {
		target := mysqlIdent(cell(row, 5))
		if schema := cell(row, 4); schema != "" {
			target = mysqlIdent(schema) + "." + target
		}
		parts = append(parts, foreignKeyPart{
			tableRef: tableRef{cell(row, 0), cell(row, 1)}, name: cell(row, 2),
			column: cell(row, 3), target: target, targetColumn: cell(row, 6), onUpdate: cell(row, 7), onDelete: cell(row, 8),
		})
	})
	if err != nil {
		return Schema{}, fmt.Errorf("mysql foreign keys: %w", err)
	}
	keys = append(keys, foreignKeys(parts, mysqlIdent)...)
	return Schema{Tables: withDetails(groupTables(collected), keys, indexes)}, nil
}

// mysqlIndexes reads the rows of mysqlIndexesSQL. In MySQL a primary key or unique
// constraint is a unique index, so those are keys as well; the primary key comes first.
func mysqlIndexes(res *QueryResult) (keys []keyRow, indexes []indexRow) {
	at := map[string]int{}
	for i, c := range res.Columns {
		at[strings.ToUpper(c.Name)] = i
	}
	// text is "" for NULL and for a column this server doesn't have.
	text := func(row []any, column string) string {
		i, ok := at[column]
		if !ok || row[i] == nil {
			return ""
		}
		return cell(row, i)
	}
	var parts []string // of the last index, as its definition shows them
	for n, row := range res.Rows {
		ref, name := tableRef{text(row, "TABLE_SCHEMA"), text(row, "TABLE_NAME")}, text(row, "INDEX_NAME")
		if n == 0 || indexes[len(indexes)-1].tableRef != ref || indexes[len(indexes)-1].index.Name != name {
			parts = nil
			indexes = append(indexes, indexRow{ref, TableIndex{
				Name: name, Unique: text(row, "NON_UNIQUE") == "0", Primary: name == "PRIMARY",
			}})
		}
		index := &indexes[len(indexes)-1].index
		column := text(row, "COLUMN_NAME")
		part := mysqlIdent(column)
		if column == "" {
			column = text(row, "EXPRESSION")
			part = "(" + column + ")"
		}
		kind := text(row, "INDEX_TYPE")
		if length := text(row, "SUB_PART"); length != "" && kind != "SPATIAL" {
			part += "(" + length + ")"
		}
		if text(row, "COLLATION") == "D" {
			part += " DESC"
		}
		index.Columns = append(index.Columns, column)
		parts = append(parts, part)
		index.Definition = mysqlIndexDefinition(*index, kind, parts)
	}
	for _, x := range indexes {
		kind := "unique"
		switch {
		case x.index.Primary:
			kind = "primary key"
		case !x.index.Unique:
			continue
		}
		keys = append(keys, keyRow{x.tableRef, TableKey{Name: x.index.Name, Kind: kind, Columns: x.index.Columns, Definition: x.index.Definition}})
	}
	slices.SortStableFunc(keys, func(a, b keyRow) int { return rankKey(a.key) - rankKey(b.key) })
	return keys, indexes
}

func rankKey(k TableKey) int {
	if k.Kind == "primary key" {
		return 0
	}
	return 1
}

func mysqlIndexDefinition(x TableIndex, kind string, parts []string) string {
	list := "(" + strings.Join(parts, ", ") + ")"
	if x.Primary {
		return "PRIMARY KEY " + list
	}
	prefix, suffix := "", ""
	switch {
	case x.Unique:
		prefix = "UNIQUE "
	case kind == "FULLTEXT" || kind == "SPATIAL":
		prefix = kind + " "
	}
	if kind != "BTREE" && kind != "FULLTEXT" && kind != "SPATIAL" {
		suffix = " USING " + kind
	}
	return prefix + "INDEX " + mysqlIdent(x.Name) + " " + list + suffix
}

// mysqlIdent quotes a name for display, when it needs it.
func mysqlIdent(name string) string {
	if plainIdent.MatchString(name) {
		return name
	}
	return "`" + strings.ReplaceAll(name, "`", "``") + "`"
}
