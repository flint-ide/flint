import type { SchemaObject, Table, TableIndex, TableKey } from '../../../api/backend'

/** The groups of a schema, in the order the tree shows them. */
const GROUPS = [
  ['table', 'Tables'],
  ['view', 'Views'],
  ['materialized view', 'Materialized Views'],
  ['foreign table', 'Foreign Tables'],
  ['dictionary', 'Dictionaries'],
  ['function', 'Functions'],
  ['procedure', 'Procedures'],
  ['aggregate', 'Aggregates'],
  ['sequence', 'Sequences'],
] as const

export interface ObjectGroup {
  kind: string
  label: string
  /** Set for the groups of relations, empty otherwise. */
  tables: Table[]
  /** Set for the other groups. */
  objects: SchemaObject[]
}

export interface SchemaNode {
  name: string
  count: number
  groups: ObjectGroup[]
}

/** Schemas (by name) of typed groups; empty groups are left out. */
export function groupSchemas(tables: Table[], objects: SchemaObject[]): SchemaNode[] {
  const names = [...new Set([...tables, ...objects].map((x) => x.schema))].sort((a, b) => a.localeCompare(b))
  return names.map((name) => {
    const own = tables.filter((t) => t.schema === name)
    const others = objects.filter((o) => o.schema === name)
    const groups = GROUPS.map(([kind, label]) => ({
      kind,
      label,
      tables: own.filter((t) => t.kind === kind),
      objects: others.filter((o) => o.kind === kind),
    })).filter((g) => g.tables.length + g.objects.length > 0)
    return { name, count: own.length + others.length, groups }
  })
}

/** What a column, key or index is, strongest first: the one icon of its row. */
export type Role = 'primary' | 'foreign' | 'unique' | 'index'

const KEY_ROLES: Record<string, Role> = { 'primary key': 'primary', 'foreign key': 'foreign', unique: 'unique' }

export function keyRole(k: Pick<TableKey, 'kind'>): Role {
  return KEY_ROLES[k.kind] ?? 'unique'
}

/** The strongest role of a column and, for its tooltip, everything it takes part in. */
export function columnRole(t: Pick<Table, 'keys' | 'indexes'>, column: string): { role: Role; title: string } | null {
  const keys = t.keys.filter((k) => k.columns.includes(column))
  const indexes = ownIndexes(t).filter((i) => i.columns.includes(column))
  const roles = keys.map(keyRole)
  const role = (['primary', 'foreign', 'unique'] as const).find((r) => roles.includes(r)) ?? (indexes.length > 0 ? 'index' : null)
  if (!role) return null
  const lines = [...keys.map((k) => k.definition), ...(indexes.length > 0 ? [`Indexed by ${indexes.map((i) => i.name).join(', ')}`] : [])]
  return { role, title: lines.join('\n') }
}

/** The indexes without those that only back a key, which is listed itself. */
export function ownIndexes(t: Pick<Table, 'keys' | 'indexes'>): TableIndex[] {
  const keys = new Set(t.keys.filter((k) => k.kind !== 'foreign key').map((k) => k.name))
  return t.indexes.filter((i) => !i.primary && !keys.has(i.name))
}

// A name as a definition shows it: plain or quoted parts, up to the column list or the next word.
const REFERENCED = /\) REFERENCES ((?:"(?:[^"]|"")*"|`(?:[^`]|``)*`|[^\s("`])+)/

/** Dimmed text after a key's columns: the table a foreign key points at, else the name someone gave the key. */
export function keyHint(k: Pick<TableKey, 'name' | 'kind' | 'definition'>): string {
  if (k.kind === 'foreign key') {
    const target = REFERENCED.exec(k.definition)?.[1]
    return target ? `→ ${target}` : k.name
  }
  const generated = k.name.toLowerCase() === 'primary' || k.name === k.kind || k.name.startsWith('sqlite_autoindex_')
  return generated ? '' : k.name
}
