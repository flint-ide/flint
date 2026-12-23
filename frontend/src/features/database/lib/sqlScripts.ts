// Statements generated from schema metadata for the Databases panel's menus and the
// result grid's "Copy as …" items. Pure strings; nothing here runs SQL.
import type { SchemaObject, Table } from '../../../api/backend'
import { qualifiedTable, quoteIdent } from './databases'

type TableRef = Pick<Table, 'schema' | 'name'>
type TableWithColumns = TableRef & Pick<Table, 'columns'>

/**
 * A value as a SQL literal: NULL, bare numbers and booleans, everything else a quoted
 * string (JSON documents serialized). ClickHouse and MySQL also treat backslash as an escape.
 */
export function sqlLiteral(driver: string, v: unknown): string {
  if (v === null || v === undefined) return 'NULL'
  if (typeof v === 'number' && Number.isFinite(v)) return String(v)
  if (typeof v === 'boolean') return v ? 'true' : 'false'
  const text = typeof v === 'object' ? JSON.stringify(v) : String(v)
  const escaped = driver === 'clickhouse' || driver === 'mysql' ? text.replaceAll('\\', '\\\\') : text
  return `'${escaped.replaceAll("'", "''")}'`
}

const columnList = (driver: string, t: TableWithColumns, sep = ', ') => t.columns.map((c) => quoteIdent(driver, c.name)).join(sep)

/** SELECT listing every column instead of *. */
export function selectStatement(driver: string, t: TableWithColumns): string {
  const cols = t.columns.length ? columnList(driver, t, ',\n       ') : '*'
  return `SELECT ${cols}\nFROM ${qualifiedTable(driver, t)}\nLIMIT 100;\n`
}

/** INSERT template: one NULL placeholder per column, its name and type in a comment. */
export function insertStatement(driver: string, t: TableWithColumns): string {
  const values = t.columns.map((c, i) => `    NULL${i < t.columns.length - 1 ? ',' : ''} -- ${c.name} ${c.type}`).join('\n')
  return `INSERT INTO ${qualifiedTable(driver, t)} (${columnList(driver, t)})\nVALUES (\n${values}\n);\n`
}

/** UPDATE template (ClickHouse: ALTER TABLE … UPDATE, a mutation); WHERE false until edited. */
export function updateStatement(driver: string, t: TableWithColumns): string {
  const sets = t.columns.map((c) => `    ${quoteIdent(driver, c.name)} = NULL`).join(',\n')
  if (driver === 'clickhouse') {
    return `-- Remove the key columns (ORDER BY, PARTITION BY): ClickHouse can't update them.\nALTER TABLE ${qualifiedTable(driver, t)}\nUPDATE\n${sets}\nWHERE false;\n`
  }
  return `UPDATE ${qualifiedTable(driver, t)}\nSET\n${sets}\nWHERE false;\n`
}

/** DELETE template; WHERE false until edited. */
export function deleteStatement(driver: string, t: TableRef): string {
  return `DELETE FROM ${qualifiedTable(driver, t)}\nWHERE false;\n`
}

/**
 * The table's DDL. The other engines keep the real one; Postgres has no built-in, so this is a
 * CREATE TABLE rebuilt from the columns (without keys, defaults or indexes, as it says).
 */
export function ddlStatement(driver: string, t: TableWithColumns): string {
  if (driver === 'clickhouse' || driver === 'mysql') return `SHOW CREATE TABLE ${qualifiedTable(driver, t)};\n`
  if (driver === 'sqlite') return `-- With its indexes and triggers.\nSELECT type, name, sql\nFROM sqlite_schema\nWHERE tbl_name = ${sqlLiteral(driver, t.name)};\n`
  const cols = t.columns.map((c) => `    ${quoteIdent(driver, c.name)} ${c.type}`).join(',\n')
  return `-- Rebuilt from the column list: constraints, defaults and indexes aren't included.\nCREATE TABLE ${qualifiedTable(driver, t)} (\n${cols}\n);\n`
}

const tableFilter = (driver: string, schemaCol: string, tableCol: string, t: TableRef) =>
  `${schemaCol} = ${sqlLiteral(driver, t.schema)} AND ${tableCol} = ${sqlLiteral(driver, t.name)}`

/** The table's indexes (ClickHouse: its data skipping indexes). */
export function indexesQuery(driver: string, t: TableRef): string {
  if (driver === 'clickhouse') {
    return `SELECT name, type_full, expr, granularity\nFROM system.data_skipping_indices\nWHERE ${tableFilter(driver, 'database', 'table', t)};\n`
  }
  if (driver === 'mysql') return `SHOW INDEX FROM ${qualifiedTable(driver, t)};\n`
  if (driver === 'sqlite') {
    return `SELECT i.name, i."unique", i.origin, (SELECT group_concat(c.name, ', ') FROM pragma_index_info(i.name) AS c) AS columns\nFROM pragma_index_list(${sqlLiteral(driver, t.name)}) AS i;\n`
  }
  return `SELECT indexname, indexdef\nFROM pg_indexes\nWHERE ${tableFilter(driver, 'schemaname', 'tablename', t)};\n`
}

const MYSQL_SIZE = 'round((DATA_LENGTH + INDEX_LENGTH) / 1024 / 1024, 2)'

/** The table's size on disk. */
export function tableSizeQuery(driver: string, t: TableRef): string {
  if (driver === 'clickhouse') {
    return `SELECT formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows, count() AS parts\nFROM system.parts\nWHERE active AND ${tableFilter(driver, 'database', 'table', t)};\n`
  }
  if (driver === 'mysql') {
    return `SELECT ${MYSQL_SIZE} AS size_mib, TABLE_ROWS AS approx_rows, ENGINE\nFROM information_schema.TABLES\nWHERE ${tableFilter(driver, 'TABLE_SCHEMA', 'TABLE_NAME', t)};\n`
  }
  if (driver === 'sqlite') {
    return `-- With its indexes.\nSELECT s.name, sum(s.pgsize) AS bytes\nFROM dbstat AS s\nJOIN sqlite_schema AS m ON m.name = s.name\nWHERE m.tbl_name = ${sqlLiteral(driver, t.name)}\nGROUP BY s.name;\n`
  }
  const rel = sqlLiteral(driver, qualifiedTable(driver, t))
  return `SELECT pg_size_pretty(pg_total_relation_size(${rel})) AS total,\n       pg_size_pretty(pg_relation_size(${rel})) AS data,\n       pg_size_pretty(pg_indexes_size(${rel})) AS indexes;\n`
}

/** Tables of a Postgres schema or of another engine's database, biggest first. */
export function tableSizesQuery(driver: string, name: string): string {
  if (driver === 'clickhouse') {
    return `SELECT table, formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows\nFROM system.parts\nWHERE active AND database = ${sqlLiteral(driver, name)}\nGROUP BY table\nORDER BY sum(bytes_on_disk) DESC;\n`
  }
  if (driver === 'mysql') {
    return `SELECT TABLE_NAME, ${MYSQL_SIZE} AS size_mib, TABLE_ROWS AS approx_rows\nFROM information_schema.TABLES\nWHERE TABLE_SCHEMA = ${sqlLiteral(driver, name)} AND TABLE_TYPE = 'BASE TABLE'\nORDER BY DATA_LENGTH + INDEX_LENGTH DESC;\n`
  }
  if (driver === 'sqlite') {
    return `-- With their indexes.\nSELECT m.tbl_name AS "table", sum(s.pgsize) AS bytes\nFROM dbstat AS s\nJOIN sqlite_schema AS m ON m.name = s.name\nGROUP BY m.tbl_name\nORDER BY bytes DESC;\n`
  }
  return `SELECT c.relname AS table, pg_size_pretty(pg_total_relation_size(c.oid)) AS size, c.reltuples::bigint AS approx_rows\nFROM pg_class c\nJOIN pg_namespace n ON n.oid = c.relnamespace\nWHERE n.nspname = ${sqlLiteral(driver, name)} AND c.relkind IN ('r', 'p', 'm')\nORDER BY pg_total_relation_size(c.oid) DESC;\n`
}

/** Size of the database the console is connected to. */
export function databaseSizeQuery(driver: string, name: string): string {
  if (driver === 'clickhouse') {
    return `SELECT formatReadableSize(sum(bytes_on_disk)) AS size, sum(rows) AS rows\nFROM system.parts\nWHERE active AND database = ${sqlLiteral(driver, name)};\n`
  }
  if (driver === 'mysql') {
    return `SELECT round(sum(DATA_LENGTH + INDEX_LENGTH) / 1024 / 1024, 2) AS size_mib, count(*) AS tables\nFROM information_schema.TABLES\nWHERE TABLE_SCHEMA = ${sqlLiteral(driver, name)};\n`
  }
  if (driver === 'sqlite') return `SELECT page_count * page_size AS bytes, freelist_count * page_size AS free_bytes\nFROM pragma_page_count, pragma_page_size, pragma_freelist_count;\n`
  return `SELECT pg_size_pretty(pg_database_size(current_database())) AS size;\n`
}

/** Most frequent values of a column. */
export function distinctValuesQuery(driver: string, t: TableRef, column: string): string {
  const c = quoteIdent(driver, column)
  return `SELECT ${c}, count(*) AS count\nFROM ${qualifiedTable(driver, t)}\nGROUP BY ${c}\nORDER BY count DESC\nLIMIT 100;\n`
}

/** Rows where a column is NULL. */
export function nullRowsQuery(driver: string, t: TableRef, column: string): string {
  return `SELECT *\nFROM ${qualifiedTable(driver, t)}\nWHERE ${quoteIdent(driver, column)} IS NULL\nLIMIT 100;\n`
}

/** Removes every row; opened in a console for review, never run for you. */
export function truncateStatement(driver: string, t: TableRef): string {
  if (driver === 'sqlite') return `DELETE FROM ${qualifiedTable(driver, t)};\n` // it has no TRUNCATE
  return `TRUNCATE TABLE ${qualifiedTable(driver, t)};\n`
}

/** Drops the table or view; opened in a console for review, never run for you. */
export function dropStatement(driver: string, t: TableRef & Pick<Table, 'kind'>): string {
  return `DROP ${dropKind(driver, t.kind)} ${qualifiedTable(driver, t)};\n`
}

function dropKind(driver: string, kind: string): string {
  if (kind === 'materialized view') return driver === 'clickhouse' ? 'VIEW' : 'MATERIALIZED VIEW'
  if (kind.includes('view')) return 'VIEW'
  if (kind === 'dictionary') return 'DICTIONARY'
  return 'TABLE'
}

/** Whether callStatement can call the object: trigger functions only run from a trigger. */
export function isCallable(o: Pick<SchemaObject, 'kind' | 'returns'>): boolean {
  return (o.kind === 'function' || o.kind === 'procedure') && o.returns !== 'trigger' && o.returns !== 'event_trigger'
}

// Casting to a pseudo-type is an error.
const PSEUDO_TYPE = /^("any"|any(element|array|nonarray|enum|range|multirange)|anycompatible(array|nonarray|range|multirange)?|record(\[\])?)$/

/**
 * Call template of a Postgres function or procedure, NULL for every argument. Arguments with
 * a default are commented out; commas lead so uncommenting them from the top stays valid.
 */
export function callStatement(o: Pick<SchemaObject, 'schema' | 'name' | 'kind' | 'parameters'>): string {
  const named = o.parameters.every((p) => p.name)
  const lines = o.parameters.map((p, i) => {
    const value = PSEUDO_TYPE.test(p.type) ? 'NULL' : `NULL::${p.type}`
    const argument = named ? `${quoteIdent('postgres', p.name)} => ${value}` : value
    const notes = [p.hasDefault ? 'optional' : '', named ? '' : p.name.replace(/\s+/g, ' ')].filter(Boolean).join(': ')
    const line = `${i ? ', ' : ''}${p.variadic ? 'VARIADIC ' : ''}${argument}${notes ? ` -- ${notes}` : ''}`
    // A quoted name may span lines: each one needs its own comment marker.
    return `    ${p.hasDefault ? `-- ${line.replace(/\r\n?|\n/g, '\n    -- ')}` : line}`
  })
  const call = `${qualifiedTable('postgres', o)}(${lines.length ? `\n${lines.join('\n')}\n` : ''})`
  return o.kind === 'procedure' ? `CALL ${call};\n` : `SELECT *\nFROM ${call};\n`
}

/** INSERT of one result row with its values; table is already qualified/quoted. */
export function insertRowStatement(driver: string, table: string, columns: readonly string[], row: readonly unknown[]): string {
  const cols = columns.map((c) => quoteIdent(driver, c)).join(', ')
  return `INSERT INTO ${table} (${cols}) VALUES (${row.map((v) => sqlLiteral(driver, v)).join(', ')});`
}

/** A column's distinct values as an IN list, e.g. for a follow-up WHERE; NULL never matches IN, so it's left out. */
export function inList(driver: string, values: readonly unknown[]): string {
  const unique = [...new Set(values.filter((v) => v !== null && v !== undefined).map((v) => sqlLiteral(driver, v)))]
  return `(${unique.join(', ')})`
}
