import { Badge, Button, EmptyState, IconButton, PanelHeader, TreeRow } from '@flint-ide/ui'
import { Pencil, Plus, RefreshCw, SquareTerminal, X } from '@flint-ide/ui/icons'
import { useState } from 'react'
import type { Connection } from '../../../api/backend'
import { defaultDatabase } from '../lib/databases'
import { useDatabase } from '../store/database'
import { useScratch } from '../../../store/scratch'
import { confirmAction } from '../../../store/dialog'
import { DriverBadge } from '../DriverBadge'
import { ConnectionForm } from './ConnectionForm'
import { DatabasesNode } from './DatabaseTree'
import { connectionMenu } from './databaseMenu'
import { copyText, onMenu } from './menuActions'
import { keyringName } from '../../../lib/platform'

/** Connections list; each expands into its server's databases, each with a lazily loaded schema tree. */
export function DatabasePanel() {
  const connections = useDatabase((s) => s.connections)
  // In the store so the palette's "New Database Connection…" can open the form.
  const editing = useDatabase((s) => s.editing)
  const setEditing = useDatabase((s) => s.setEditing)

  return (
    <div className="panel">
      <PanelHeader
        title="Databases"
        actions={<IconButton variant="ghost" size="sm" aria-label="New connection" title="New connection" onClick={() => setEditing('new')}><Plus /></IconButton>}
      />
      <div className="tree scroll">
        {connections.length === 0 && (
          <EmptyState
            variant="default"
            title="No connections yet"
            action={<Button variant="ghost" size="sm" onClick={() => setEditing('new')}>Add a connection</Button>}
          />
        )}
        {connections.map((c) => (
          <ConnectionNode key={c.id} conn={c} onEdit={() => setEditing(c)} />
        ))}
      </div>
      {editing && <ConnectionForm initial={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />}
    </div>
  )
}

function ConnectionNode({ conn, onEdit }: { conn: Connection; onEdit: () => void }) {
  const [open, setOpen] = useState(false)
  const loadDatabases = useDatabase((s) => s.loadDatabases)
  const removeConnection = useDatabase((s) => s.removeConnection)
  const createScratch = useScratch((s) => s.create)

  const toggle = () => {
    if (!open) void loadDatabases(conn.id)
    setOpen(!open)
  }

  const remove = async () => {
    const kept = conn.driver === 'sqlite' ? 'The database file is kept.' : `Its password is removed from the ${keyringName()}.`
    if (await confirmAction(`Delete connection "${conn.name}"? ${kept}`, 'Delete')) {
      await removeConnection(conn.id)
    }
  }

  const newConsole = () => void createScratch('sql', conn.id)
  const refresh = () => void loadDatabases(conn.id, true)
  const menu = onMenu(() => connectionMenu(conn, { newConsole, refresh, edit: onEdit, remove: () => void remove(), copy: copyText }))

  return (
    <div>
      <TreeRow
        twisty={open ? 'open' : 'closed'}
        onClick={toggle}
        onContextMenu={menu}
        icon={<DriverBadge driver={conn.driver} />}
        label={<span title={conn.driver === 'sqlite' ? conn.path : `${conn.user}@${conn.host}:${conn.port}/${defaultDatabase(conn)}`}>{conn.name}</span>}
        actions={
          <>
            <IconButton variant="ghost" size="sm" aria-label="New SQL console" title="New SQL console" onClick={newConsole}><SquareTerminal /></IconButton>
            <IconButton variant="ghost" size="sm" aria-label="Refresh databases" title="Refresh databases" onClick={refresh}><RefreshCw /></IconButton>
            <IconButton variant="ghost" size="sm" aria-label="Edit" title="Edit" onClick={onEdit}><Pencil /></IconButton>
            <IconButton variant="ghost" size="sm" aria-label="Delete" title="Delete" onClick={() => void remove()}><X /></IconButton>
          </>
        }
      >
        {conn.readOnly && <Badge size="sm" title="Read-only">RO</Badge>}
      </TreeRow>
      {open && <DatabasesNode conn={conn} />}
    </div>
  )
}
