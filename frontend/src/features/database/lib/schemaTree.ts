import type { SchemaObject, Table, TableKey } from '../../../api/backend'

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

export interface ColumnMark {
  label: 'PK' | 'FK' | 'IX'
  title: string
}

/** What a column takes part in. The primary key's own index doesn't count as IX. */
export function columnMarks(t: Pick<Table, 'keys' | 'indexes'>, column: string): ColumnMark[] {
  const keys = (kind: TableKey['kind']) => t.keys.filter((k) => k.kind === kind && k.columns.includes(column))
  const definitions = (list: TableKey[]) => list.map((k) => k.definition).join('\n')
  const primary = keys('primary key')
  const foreign = keys('foreign key')
  const indexes = t.indexes.filter((i) => !i.primary && i.columns.includes(column))
  const marks: (ColumnMark | false)[] = [
    primary.length > 0 && { label: 'PK', title: definitions(primary) },
    foreign.length > 0 && { label: 'FK', title: definitions(foreign) },
    indexes.length > 0 && { label: 'IX', title: `Indexed by ${indexes.map((i) => i.name).join(', ')}` },
  ]
  return marks.filter((m): m is ColumnMark => m !== false)
}
