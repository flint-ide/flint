package db

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// pgUserSchemas keeps the catalog, TOAST and temporary schemas out of the tree.
const pgUserSchemas = `
  n.nspname NOT IN ('pg_catalog', 'information_schema')
  AND n.nspname NOT LIKE 'pg_toast%'
  AND n.nspname NOT LIKE 'pg_temp%'`

const pgSchemaSQL = `
SELECT n.nspname, c.relname,
       CASE c.relkind WHEN 'v' THEN 'view' WHEN 'm' THEN 'materialized view'
                      WHEN 'f' THEN 'foreign table' ELSE 'table' END,
       a.attname, format_type(a.atttypid, a.atttypmod)
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
JOIN pg_attribute a ON a.attrelid = c.oid AND a.attnum > 0 AND NOT a.attisdropped
WHERE c.relkind IN ('r', 'v', 'm', 'f', 'p') AND` + pgUserSchemas + `
ORDER BY n.nspname, c.relname, a.attnum`

// A foreign key to a partitioned table has one extra constraint per referenced partition
// on the same table; the conparentid test hides those.
const pgKeysSQL = `
SELECT n.nspname::text, c.relname::text, con.conname::text,
       CASE con.contype WHEN 'p' THEN 'primary key' WHEN 'f' THEN 'foreign key' ELSE 'unique' END,
       ARRAY(SELECT a.attname::text
             FROM unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
             JOIN pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
             ORDER BY k.ord)::text[],
       coalesce(pg_get_constraintdef(con.oid), '')
FROM pg_constraint con
JOIN pg_class c ON c.oid = con.conrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE con.contype IN ('p', 'f', 'u')
  AND NOT EXISTS (SELECT 1 FROM pg_constraint p WHERE p.oid = con.conparentid AND p.conrelid = con.conrelid)
  AND` + pgUserSchemas + `
ORDER BY n.nspname, c.relname, con.contype <> 'p', con.conname`

// indkey is an int2vector (see pgEditColumnsSQL); 0 marks an expression, and the
// positions past indnkeyatts are INCLUDE columns.
const pgIndexesSQL = `
SELECT n.nspname::text, c.relname::text, i.relname::text, x.indisunique, x.indisprimary,
       ARRAY(SELECT coalesce(a.attname::text, pg_get_indexdef(x.indexrelid, k.ord::int4, true), '')
             FROM unnest(x.indkey::int2[]) WITH ORDINALITY AS k(attnum, ord)
             LEFT JOIN pg_attribute a ON a.attrelid = x.indrelid AND a.attnum = k.attnum
             WHERE k.ord <= x.indnkeyatts
             ORDER BY k.ord)::text[],
       coalesce(pg_get_indexdef(x.indexrelid), '')
FROM pg_index x
JOIN pg_class c ON c.oid = x.indrelid
JOIN pg_class i ON i.oid = x.indexrelid
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE` + pgUserSchemas + `
ORDER BY n.nspname, c.relname, i.relname`

// Window functions count as functions.
//
// The parameters are what a call passes: inputs, plus a procedure's OUTs, which CALL needs a
// place for. The last pronargdefaults inputs have defaults. proargtypes is a 0-based
// oidvector and the other arrays are 1-based, so both are matched by unnest's ordinality.
const pgObjectsSQL = `
SELECT n.nspname::text, p.proname::text,
       CASE p.prokind WHEN 'p' THEN 'procedure' WHEN 'a' THEN 'aggregate' ELSE 'function' END,
       coalesce(pg_get_function_identity_arguments(p.oid), ''), coalesce(pg_get_function_result(p.oid), ''),
       coalesce((
         SELECT json_agg(json_build_object(
                  'name', coalesce(p.proargnames[a.ord], ''),
                  'type', format_type(a.type, NULL),
                  'hasDefault', a.mode <> 'o' AND a.input > p.pronargs - p.pronargdefaults,
                  'variadic', a.mode = 'v') ORDER BY a.ord)
         FROM (SELECT u.type, u.ord, coalesce(p.proargmodes[u.ord], 'i') AS mode,
                      count(*) FILTER (WHERE coalesce(p.proargmodes[u.ord], 'i') IN ('i', 'b', 'v'))
                        OVER (ORDER BY u.ord) AS input
               FROM unnest(coalesce(p.proallargtypes, p.proargtypes::oid[]))
                    WITH ORDINALITY AS u(type, ord)) a
         WHERE a.mode IN ('i', 'b', 'v') OR (a.mode = 'o' AND p.prokind = 'p')), '[]'::json)
FROM pg_proc p
JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE` + pgUserSchemas + `
UNION ALL
SELECT n.nspname::text, c.relname::text, 'sequence', '', '', '[]'::json
FROM pg_class c
JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE c.relkind = 'S' AND` + pgUserSchemas + `
ORDER BY 1, 2, 4`

func (s *pgSession) Schema(ctx context.Context) (Schema, error) {
	rows, err := pgCollect(ctx, s, pgSchemaSQL, func(r pgx.CollectableRow) (schemaRow, error) {
		var sr schemaRow
		err := r.Scan(&sr.schema, &sr.table, &sr.kind, &sr.column, &sr.colType)
		return sr, err
	})
	if err != nil {
		return Schema{}, fmt.Errorf("postgres schema: %w", err)
	}
	tables := groupTables(rows)
	detailed, err := s.details(ctx, tables)
	if isUndefinedColumn(err) {
		// Before PostgreSQL 11 the catalog lacks prokind and friends: tables still work.
		return Schema{Tables: tables}, nil
	}
	if err != nil {
		return Schema{}, fmt.Errorf("postgres schema: %w", err)
	}
	return detailed, nil
}

// details adds keys, indexes and the non-relation objects to the tables.
func (s *pgSession) details(ctx context.Context, tables []Table) (Schema, error) {
	keys, err := pgCollect(ctx, s, pgKeysSQL, func(r pgx.CollectableRow) (keyRow, error) {
		var k keyRow
		err := r.Scan(&k.schema, &k.table, &k.key.Name, &k.key.Kind, &k.key.Columns, &k.key.Definition)
		return k, err
	})
	if err != nil {
		return Schema{}, fmt.Errorf("keys: %w", err)
	}
	indexes, err := pgCollect(ctx, s, pgIndexesSQL, func(r pgx.CollectableRow) (indexRow, error) {
		var x indexRow
		err := r.Scan(&x.schema, &x.table, &x.index.Name, &x.index.Unique, &x.index.Primary, &x.index.Columns, &x.index.Definition)
		return x, err
	})
	if err != nil {
		return Schema{}, fmt.Errorf("indexes: %w", err)
	}
	objects, err := pgCollect(ctx, s, pgObjectsSQL, func(r pgx.CollectableRow) (SchemaObject, error) {
		var o SchemaObject
		err := r.Scan(&o.Schema, &o.Name, &o.Kind, &o.Arguments, &o.Returns, &o.Parameters)
		return o, err
	})
	if err != nil {
		return Schema{}, fmt.Errorf("objects: %w", err)
	}
	return Schema{Tables: withDetails(tables, keys, indexes), Objects: objects}, nil
}

func pgCollect[T any](ctx context.Context, s *pgSession, sql string, scan pgx.RowToFunc[T]) ([]T, error) {
	rows, err := s.pool.Query(ctx, sql)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, scan)
}

// isUndefinedColumn reports SQLSTATE 42703.
func isUndefinedColumn(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "42703"
}
