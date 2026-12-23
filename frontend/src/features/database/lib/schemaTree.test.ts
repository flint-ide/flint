import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { SchemaObject, Table } from '../../../api/backend'
import { columnMarks, groupSchemas } from './schemaTree'

const table = (schema: string, name: string, kind = 'table'): Table => ({ schema, name, kind, columns: [], keys: [], indexes: [] })
const object = (schema: string, name: string, kind: string): SchemaObject => ({ schema, name, kind, arguments: '', returns: '', parameters: [] })

describe('groupSchemas', () => {
  it('groups by schema and kind in a fixed order, keeping function-only schemas', () => {
    const got = groupSchemas(
      [table('public', 'v', 'view'), table('public', 't')],
      [object('public', 's', 'sequence'), object('api', 'f', 'function'), object('public', 'p', 'procedure')],
    )
    assert.deepEqual(got.map((s) => [s.name, s.count, s.groups.map((g) => g.label)]), [
      ['api', 1, ['Functions']],
      ['public', 4, ['Tables', 'Views', 'Procedures', 'Sequences']],
    ])
  })

  it('has nothing to show for an empty database', () => {
    assert.deepEqual(groupSchemas([], []), [])
  })
})

describe('columnMarks', () => {
  const t: Pick<Table, 'keys' | 'indexes'> = {
    keys: [
      { name: 'pk', kind: 'primary key', columns: ['id'], definition: 'PRIMARY KEY (id)' },
      { name: 'fk', kind: 'foreign key', columns: ['owner'], definition: 'FOREIGN KEY (owner) REFERENCES users(id)' },
    ],
    indexes: [
      { name: 'pk', columns: ['id'], unique: true, primary: true, definition: '' },
      { name: 'by_owner', columns: ['owner'], unique: false, primary: false, definition: '' },
    ],
  }

  it('marks keys and indexed columns', () => {
    assert.deepEqual(columnMarks(t, 'id'), [{ label: 'PK', title: 'PRIMARY KEY (id)' }])
    assert.deepEqual(columnMarks(t, 'owner'), [
      { label: 'FK', title: 'FOREIGN KEY (owner) REFERENCES users(id)' },
      { label: 'IX', title: 'Indexed by by_owner' },
    ])
    assert.deepEqual(columnMarks(t, 'name'), [])
  })
})
