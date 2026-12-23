import { TreeRow } from '@flint-ide/ui'
import { useState } from 'react'
import type { Connection, SchemaObject, Table } from '../../../api/backend'
import { previewQuery } from '../lib/databases'
import { hasSchemas } from '../lib/drivers'
import { columnRole, groupSchemas, keyHint, keyRole, ownIndexes, type ObjectGroup } from '../lib/schemaTree'
import { callStatement, isCallable } from '../lib/sqlScripts'
import { useScratch } from '../../../store/scratch'
import { RoleIcon } from './RoleIcon'
import { columnMenu, objectMenu, schemaMenu, tableMenu } from './databaseMenu'
import { copyText, onMenu } from './menuActions'

interface Props {
  conn: Connection
  database: string
  tables: Table[]
  objects: SchemaObject[]
  onRefresh: () => void
}

/**
 * Objects of one database, grouped by type. Postgres nests the groups under schemas; a
 * database of the other engines is its own namespace, so they hang directly under it.
 */
export function SchemaTree({ conn, database, tables, objects, onRefresh }: Props) {
  // Rows the user has toggled; every other row keeps its default.
  const [toggled, setToggled] = useState<Record<string, boolean>>({})
  const createScratch = useScratch((s) => s.create)

  const schemas = groupSchemas(tables, objects)
  if (schemas.length === 0) return <TreeRow depth={3} className="muted" label="No tables or other objects." />

  const query = (sql: string) => void createScratch('sql', conn.id, sql, database)

  /** Twisty and click handler of an expandable row. */
  const expandable = (key: string, byDefault: boolean) => {
    const open = toggled[key] ?? byDefault
    return { open, twisty: open ? ('open' as const) : ('closed' as const), onClick: () => setToggled({ ...toggled, [key]: !open }) }
  }

  const columnRows = (t: Table, depth: number) => {
    const marked = t.keys.length + t.indexes.length > 0
    return t.columns.map((c) => {
      const is = columnRole(t, c.name)
      return (
        <TreeRow
          key={c.name}
          depth={depth}
          className="column-row"
          title={is?.title}
          icon={marked && <RoleIcon role={is?.role} />}
          onContextMenu={onMenu(() => columnMenu(conn.driver, t, c, { query, copy: copyText }))}
          label={<span className="col-name">{c.name}</span>}
        >
          <span className="col-type">{c.type}</span>
        </TreeRow>
      )
    })
  }

  const tableDetails = (t: Table, key: string, depth: number) => {
    // A view has neither keys nor indexes: a lone "Columns" group would only add a click.
    if (t.kind !== 'table' && t.keys.length === 0 && t.indexes.length === 0) return columnRows(t, depth)

    const indexes = ownIndexes(t)
    const section = (label: string, count: number, rows: () => React.ReactNode) => {
      if (count === 0) return null
      const row = expandable(`${key}\0${label}`, true)
      return (
        <div>
          <TreeRow depth={depth} twisty={row.twisty} onClick={row.onClick} label={label} badge={count} />
          {row.open && rows()}
        </div>
      )
    }
    return (
      <>
        {section('Columns', t.columns.length, () => columnRows(t, depth + 1))}
        {section('Keys', t.keys.length, () =>
          t.keys.map((k, i) => (
            <TreeRow
              key={i} // SQLite's constraints have no names, so two of them may read alike.
              depth={depth + 1}
              className="column-row"
              title={[k.name, k.definition].filter(Boolean).join('\n')}
              icon={<RoleIcon role={keyRole(k)} />}
              label={k.columns.join(', ')}
              hint={keyHint(k)}
            />
          )),
        )}
        {section('Indexes', indexes.length, () =>
          indexes.map((x) => (
            <TreeRow
              key={x.name}
              depth={depth + 1}
              className="column-row"
              title={x.definition}
              icon={<RoleIcon role={x.unique ? 'unique' : 'index'} />}
              label={x.name}
              hint={x.columns.join(', ')}
            />
          )),
        )}
      </>
    )
  }

  const tableRows = (list: Table[], depth: number) =>
    list.map((t) => {
      const key = `table\0${t.schema}\0${t.name}`
      const row = expandable(key, false)
      return (
        <div key={key}>
          <TreeRow
            depth={depth}
            twisty={row.twisty}
            title={`${t.kind} · double-click to preview`}
            onClick={row.onClick}
            onDoubleClick={() => query(previewQuery(conn.driver, t))}
            onContextMenu={onMenu(() => tableMenu(conn.driver, t, { query, copy: copyText, refresh: onRefresh }))}
            label={t.kind.includes('view') ? <em>{t.name}</em> : t.name}
          />
          {row.open && tableDetails(t, key, depth + 1)}
        </div>
      )
    })

  const objectRows = (list: SchemaObject[], depth: number) =>
    list.map((o) => {
      const signature = o.kind === 'sequence' ? o.name : `${o.name}(${o.arguments})`
      const callable = isCallable(o)
      const title = o.returns ? `${signature} → ${o.returns}` : signature
      return (
        <TreeRow
          key={signature}
          depth={depth}
          className="column-row"
          title={callable ? `${title} · double-click to call` : title}
          onDoubleClick={callable ? () => query(callStatement(o)) : undefined}
          onContextMenu={onMenu(() => objectMenu(conn.driver, o, { query, copy: copyText }))}
          label={signature}
        >
          {o.returns && <span className="col-type">{o.returns}</span>}
        </TreeRow>
      )
    })

  const groupRows = (schemaName: string, groups: ObjectGroup[], depth: number) =>
    groups.map((g) => {
      const row = expandable(`group\0${schemaName}\0${g.kind}`, groups.length === 1)
      return (
        <div key={g.kind}>
          <TreeRow depth={depth} twisty={row.twisty} onClick={row.onClick} label={g.label} badge={g.tables.length + g.objects.length} />
          {row.open && tableRows(g.tables, depth + 1)}
          {row.open && objectRows(g.objects, depth + 1)}
        </div>
      )
    })

  if (!hasSchemas(conn.driver)) return <>{schemas.map((s) => groupRows(s.name, s.groups, 3))}</>

  return (
    <>
      {schemas.map((s) => {
        const row = expandable(`schema\0${s.name}`, schemas.length === 1)
        return (
          <div key={s.name}>
            <TreeRow
              depth={3}
              twisty={row.twisty}
              onClick={row.onClick}
              onContextMenu={onMenu(() => schemaMenu(conn.driver, s.name, { query, copy: copyText }))}
              label={s.name}
              badge={s.count}
            />
            {row.open && groupRows(s.name, s.groups, 4)}
          </div>
        )
      })}
    </>
  )
}
