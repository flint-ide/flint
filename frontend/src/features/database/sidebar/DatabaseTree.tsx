import { IconButton, TreeRow } from '@flint-ide/ui'
import { RefreshCw, SquareTerminal } from '@flint-ide/ui/icons'
import { useEffect, useState } from 'react'
import type { Connection, DatabaseInfo } from '../../../api/backend'
import { defaultDatabase, resolveDatabase, schemaKey } from '../lib/databases'
import { useDatabase } from '../store/database'
import { useScratch } from '../../../store/scratch'
import { DatabaseIcon } from '../../../components/icons/DatabaseIcon'
import { databaseMenu } from './databaseMenu'
import { copyText, onMenu } from './menuActions'
import { SchemaTree } from './SchemaTree'

/** "Databases (N)" under a connection: every database on the server, each browsable on its own. */
export function DatabasesNode({ conn }: { conn: Connection }) {
  const [open, setOpen] = useState(true)
  const entry = useDatabase((s) => s.databases[conn.id])
  const fallback = defaultDatabase(conn)
  const count = entry && !entry.loading && !entry.error ? ` (${entry.list.length})` : ''

  return (
    <>
      <TreeRow depth={1} twisty={open ? 'open' : 'closed'} label={`Databases${count}`} onClick={() => setOpen(!open)} />
      {open && entry?.loading && <TreeRow depth={2} className="muted" label="Loading databases…" />}
      {open && entry?.error && (
        <>
          <TreeRow depth={2} className="error selectable" title={entry.error} label={entry.error} />
          {/* The list is a convenience: the default database still works without it. */}
          <DatabaseNode conn={conn} info={{ name: fallback, canConnect: true, default: true }} />
        </>
      )}
      {open && entry && !entry.loading && !entry.error && entry.list.map((d) => <DatabaseNode key={d.name} conn={conn} info={d} />)}
    </>
  )
}

function DatabaseNode({ conn, info }: { conn: Connection; info: DatabaseInfo }) {
  const isDefault = info.default
  const [open, setOpen] = useState(isDefault && info.canConnect)
  // Consoles opened on the default database keep following the profile's default.
  const scratchDatabase = isDefault ? '' : info.name
  const database = resolveDatabase(conn, scratchDatabase)
  const schema = useDatabase((s) => s.schemas[schemaKey(conn.id, database)])
  const loadSchema = useDatabase((s) => s.loadSchema)
  const createScratch = useScratch((s) => s.create)

  useEffect(() => {
    if (open && info.canConnect) void loadSchema(conn.id, database)
  }, [open, info.canConnect, conn.id, database, loadSchema])

  const newConsole = () => void createScratch('sql', conn.id, undefined, scratchDatabase)
  const refresh = () => void loadSchema(conn.id, database, true)
  const query = (sql: string) => void createScratch('sql', conn.id, sql, scratchDatabase)
  const menu = onMenu(() => databaseMenu(conn.driver, info, { newConsole, refresh, query, copy: copyText }))

  if (!info.canConnect) {
    return (
      <TreeRow
        depth={2}
        twisty="none"
        // Not clickable: dimmed with a plain cursor.
        style={{ color: 'var(--fg-faint)', cursor: 'default' }}
        title="No CONNECT privilege on this database"
        onContextMenu={menu}
        icon={<DatabaseIcon locked />}
        label={info.name}
      />
    )
  }

  return (
    <div>
      <TreeRow
        depth={2}
        twisty={open ? 'open' : 'closed'}
        onClick={() => setOpen(!open)}
        onContextMenu={menu}
        title={isDefault ? 'Default database of this connection' : undefined}
        icon={<DatabaseIcon />}
        label={isDefault ? <strong>{info.name}</strong> : info.name}
        actions={
          <>
            <IconButton variant="ghost" size="sm" aria-label="New SQL console in this database" title="New SQL console in this database" onClick={newConsole}><SquareTerminal /></IconButton>
            <IconButton variant="ghost" size="sm" aria-label="Refresh schema" title="Refresh schema" onClick={refresh}><RefreshCw /></IconButton>
          </>
        }
      />
      {open && (
        <>
          {schema?.loading && <TreeRow depth={3} className="muted" label="Loading schema…" />}
          {schema?.error && <TreeRow depth={3} className="error selectable" title={schema.error} label={schema.error} />}
          {schema && !schema.loading && !schema.error && (
            <SchemaTree conn={conn} database={scratchDatabase} tables={schema.tables} objects={schema.objects} onRefresh={refresh} />
          )}
        </>
      )}
    </div>
  )
}
