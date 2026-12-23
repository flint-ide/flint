import type { Driver } from '../../../api/backend'

/** What the UI shows of an engine. */
interface DriverInfo {
  name: string
  /** The two letters of its badge. */
  badge: string
  port: (tls: boolean) => number
  /** The database opened when the profile names none, as far as Flint can tell. */
  database: string
}

export const DRIVERS: Record<Driver, DriverInfo> = {
  postgres: { name: 'PostgreSQL', badge: 'PG', port: () => 5432, database: 'postgres' },
  mysql: { name: 'MySQL / MariaDB', badge: 'MY', port: () => 3306, database: '' },
  sqlite: { name: 'SQLite', badge: 'SL', port: () => 0, database: 'main' },
  // ClickHouse is reached over HTTP(S); a different port (a proxy, a custom setup) goes in the Port field.
  clickhouse: { name: 'ClickHouse', badge: 'CH', port: (tls) => (tls ? 8443 : 8123), database: 'default' },
}

/** An engine by the id in a profile, which may come from a newer Flint. */
export function driverInfo(driver: string): DriverInfo {
  return DRIVERS[driver as Driver] ?? { name: driver, badge: '??', port: () => 0, database: '' }
}

/** Postgres databases have schemas; elsewhere the tables hang directly under the database. */
export function hasSchemas(driver: string): boolean {
  return driver === 'postgres'
}

/** What the console's second EXPLAIN button does; null for SQLite, which can't measure a run. */
export function analyzeAction(driver: string | undefined): { label: string; title: string } | null {
  switch (driver) {
    case 'sqlite':
      return null
    case 'clickhouse':
      return { label: 'Pipeline', title: 'EXPLAIN PIPELINE of the statement under the cursor' }
    case 'mysql':
      return { label: 'Analyze', title: 'EXPLAIN ANALYZE: runs the statement and measures it (statements that only read)' }
  }
  return { label: 'Analyze', title: 'EXPLAIN ANALYZE: runs the statement in a rolled-back transaction' }
}

/** Heading of a plan. */
export function explainTitle(driver: string, analyze: boolean): string {
  if (driver === 'clickhouse') return analyze ? 'EXPLAIN PIPELINE' : 'EXPLAIN PLAN'
  if (driver === 'sqlite') return 'EXPLAIN QUERY PLAN'
  return analyze ? 'EXPLAIN ANALYZE' : 'EXPLAIN'
}
