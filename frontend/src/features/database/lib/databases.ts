import type { Connection, DatabaseInfo, Table } from '../../../api/backend'
import { driverInfo } from './drivers'

/** The parts of a connection that pick its default database. */
type ConnectionRef = { driver: string; database: string }

/**
 * Display name of a connection's default database until the server says otherwise: the
 * profile's, else "postgres" (what Go opens) or "default" (ClickHouse leaves it to the server).
 * "" for MySQL, where nothing is selected until the user picks a database.
 */
export function defaultDatabase(conn: ConnectionRef): string {
  return conn.database || driverInfo(conn.driver).database
}

/**
 * The database argument sent to Go and used as cache key for a remembered choice
 * ("" = the profile's default). It's "" when the profile has no database: Go then opens
 * "postgres", or ClickHouse's server-side default.
 */
export function resolveDatabase(conn: Pick<Connection, 'database'>, database: string | undefined): string {
  return database || conn.database
}

/** Name of the default database: flagged by the server's list, else the display fallback. */
export function defaultDatabaseName(list: DatabaseInfo[] | undefined, conn: ConnectionRef): string {
  return list?.find((d) => d.default)?.name ?? defaultDatabase(conn)
}

/** Cache key of one database's schema; database names may contain anything but NUL. */
export function schemaKey(connId: string, database: string): string {
  return `${connId}\u0000${database}`
}

/** True when the schema cache key belongs to the connection (any of its databases). */
export function isSchemaKeyOf(key: string, connId: string): boolean {
  return key.startsWith(`${connId}\u0000`)
}

/**
 * Words that can't (or, like user and current_date, mustn't) stand bare as a column
 * name: Postgres' reserved key words plus the ClickHouse clauses that break a column
 * list. Quoting a few extra words is harmless; missing one silently reads current_user.
 */
const RESERVED = new Set(
  (
    'all analyse analyze and any array as asc asymmetric authorization between binary both case cast check collate collation column ' +
    'concurrently constraint create cross current_catalog current_date current_role current_schema current_time current_timestamp ' +
    'current_user default deferrable desc distinct do else end except false fetch final for foreign format freeze from full grant group ' +
    'having ilike in initially inner intersect into is isnull join lateral leading left like limit localtime localtimestamp natural not ' +
    'notnull null offset on only or order outer overlaps placing prewhere primary references returning right sample select session_user ' +
    'settings similar some symmetric system_user table tablesample then to trailing true union unique user using variadic verbose when where window with'
  ).split(' '),
)

/** More words MySQL, MariaDB or SQLite reserve; Postgres and ClickHouse take them bare. */
const RESERVED_ELSEWHERE = new Set(
  (
    'accessible add alter asensitive autoincrement before begin bigint blob by call cascade change char character commit condition continue convert ' +
    'database day_hour day_microsecond day_minute day_second delayed delete_domain_id deterministic do_domain_ids dual float4 float8 grouping ' +
    'hour_microsecond hour_minute hour_second ignore_domain_ids inout insensitive int1 int2 int3 int4 int8 io_before_gtids master_bind ' +
    'master_demote_to_replica master_demote_to_slave master_ssl_verify_server_cert middleint minute_microsecond minute_second ' +
    'no_write_to_binlog optimizer_costs page_checksum parse_vcol_expr portion raise read_write ref_system_id second_microsecond ' +
    'sql_big_result sql_buffer_result sql_cache sql_calc_found_rows sql_no_cache sql_small_result sqlstate sqlwarning ssl ' +
    'stats_auto_recalc stats_persistent stats_sample_pages varcharacter ' +
    'cube cume_dist cursor databases dec decimal declare delete dense_rank describe distinctrow div double drop each elseif empty enclosed ' +
    'escape escaped exists exit explain first_value float force fulltext function generated get glob groups high_priority if ignore index ' +
    'infile insert int integer interval io_after_gtids iterate json_table key keys kill lag last_value lead leave linear lines load lock ' +
    'long longblob longtext loop low_priority match maxvalue mediumblob mediumint mediumtext mod modifies nothing nth_value ntile numeric ' +
    'of optimize option optionally out outfile over partition percent_rank precision procedure purge range rank read reads real recursive ' +
    'regexp release rename repeat replace require resignal restrict return revoke rlike rollback row row_number rows savepoint schema ' +
    'schemas sensitive separator set show signal smallint spatial specific sql sqlexception starting stored straight_join system ' +
    'terminated tinyblob tinyint tinytext transaction trigger undo unlock unsigned update usage use utc_date utc_time ' +
    'utc_timestamp values varbinary varchar varying virtual while without write xor year_month zerofill'
  ).split(' '),
)

/**
 * An identifier ready to paste into SQL: bare when it's plain lowercase, else quoted with the
 * dialect's quote (backtick for ClickHouse and MySQL, double quote otherwise), the quote doubled inside.
 */
export function quoteIdent(driver: string, name: string): string {
  const reserved = RESERVED.has(name) || ((driver === 'mysql' || driver === 'sqlite') && RESERVED_ELSEWHERE.has(name))
  if (/^[a-z_][a-z0-9_]*$/.test(name) && !reserved) return name
  const q = driver === 'clickhouse' || driver === 'mysql' ? '`' : '"'
  return `${q}${name.replaceAll(q, q + q)}${q}`
}

/** "schema.table", each part quoted as needed (outside Postgres the schema is the database). */
export function qualifiedTable(driver: string, t: Pick<Table, 'schema' | 'name'>): string {
  return `${quoteIdent(driver, t.schema)}.${quoteIdent(driver, t.name)}`
}

/** The statement a table preview opens with. */
export function previewQuery(driver: string, t: Pick<Table, 'schema' | 'name'>): string {
  return `SELECT *\nFROM ${qualifiedTable(driver, t)}\nLIMIT 100;\n`
}

/** The statement that counts a table's rows. */
export function countQuery(driver: string, t: Pick<Table, 'schema' | 'name'>): string {
  return `SELECT count(*)\nFROM ${qualifiedTable(driver, t)};\n`
}

/** A password-less URL of the connection, e.g. postgresql://app@db:5432/shop, for psql, mysqlsh or clickhouse-client. */
export function connectionUrl(conn: ConnectionRef & Pick<Connection, 'host' | 'port' | 'user'>): string {
  const scheme = conn.driver === 'postgres' ? 'postgresql' : conn.driver
  const user = conn.user ? `${encodeURIComponent(conn.user)}@` : ''
  return `${scheme}://${user}${conn.host}:${conn.port}/${encodeURIComponent(defaultDatabase(conn))}`
}

/**
 * The databases offered by a console's picker: the server's list, plus the current choice
 * if the list hasn't loaded (or no longer has it) so the picker never shows a blank value.
 */
export function databaseChoices(list: DatabaseInfo[] | undefined, current: string): DatabaseInfo[] {
  const known = list ?? []
  if (!current || known.some((d) => d.name === current)) return known
  return [{ name: current, canConnect: true, default: false }, ...known]
}
