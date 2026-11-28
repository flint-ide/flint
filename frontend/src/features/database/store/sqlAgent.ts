// "Ask agent" under a SQL console's error: the statement, the error, the driver
// and the database's table names (lib/failurePrompts.ts builds the prompt). The
// connection's host, user, password and name never go along: SqlErrorInfo has no
// field for them.
import { askAgent } from '../../../lib/askAgent'
import { sqlErrorPrompt, type SqlTable } from '../../../lib/failurePrompts'
import { defaultDatabaseName, schemaKey } from '../lib/databases'
import { useDatabase } from './database'

/** What a console's failed run knows (its RunState). */
export interface FailedSql {
  connId: string
  /** "" = the profile's default database. */
  database: string
  driver: string
  readOnly: boolean
  sql: string
  error: string
}

/** How long the table list may take to load before the hand-off goes without it. */
const SCHEMA_WAIT_MS = 3000

/** The tables of connId's database, loading them if needed; [] when they can't be had quickly. */
async function tablesOf(connId: string, database: string): Promise<SqlTable[]> {
  const key = schemaKey(connId, database)
  const cached = useDatabase.getState().schemas[key]
  if (!cached || cached.error) {
    const load = useDatabase.getState().loadSchema(connId, database).catch(() => undefined)
    await Promise.race([load, new Promise((resolve) => setTimeout(resolve, SCHEMA_WAIT_MS))])
  }
  const entry = useDatabase.getState().schemas[key]
  return entry && !entry.loading && !entry.error ? entry.tables.map((t) => ({ schema: t.schema || undefined, name: t.name })) : []
}

/** Hands a failed statement to the agent chat (draft, or sent right away). */
export async function askAgentAboutSql(f: FailedSql, send = false): Promise<void> {
  const { connections, databases } = useDatabase.getState()
  const conn = connections.find((c) => c.id === f.connId)
  const database = f.database || (conn ? defaultDatabaseName(databases[f.connId]?.list, conn) : '')
  const tables = database ? await tablesOf(f.connId, database) : []
  const prompt = sqlErrorPrompt({ driver: f.driver, database, readOnly: f.readOnly, sql: f.sql, error: f.error, tables })
  await askAgent({ prompt, send })
}
