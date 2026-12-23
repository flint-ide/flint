import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { SchemaObject, Table } from '../../../api/backend'
import { columnRole, groupSchemas, keyHint, ownIndexes } from './schemaTree'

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

describe('keys and indexes', () => {
  const index = { unique: false, primary: false, definition: '' }
  const t: Pick<Table, 'keys' | 'indexes'> = {
    keys: [
      { name: 'orders_pkey', kind: 'primary key', columns: ['id', 'owner'], definition: 'PRIMARY KEY (id, owner)' },
      { name: 'fk', kind: 'foreign key', columns: ['owner'], definition: 'FOREIGN KEY (owner) REFERENCES users(id)' },
      { name: 'team_fk', kind: 'foreign key', columns: ['team'], definition: 'FOREIGN KEY (team) REFERENCES teams(id)' },
      { name: 'code_key', kind: 'unique', columns: ['code'], definition: 'UNIQUE (code)' },
    ],
    indexes: [
      { ...index, name: 'orders_pkey', columns: ['id', 'owner'], unique: true, primary: true },
      { ...index, name: 'code_key', columns: ['code'], unique: true },
      { ...index, name: 'team_fk', columns: ['team'] }, // MySQL names a foreign key's index after it
      { ...index, name: 'by_date', columns: ['date'] },
    ],
  }

  it('gives a column its strongest role and tells all of them', () => {
    assert.deepEqual(columnRole(t, 'id'), { role: 'primary', title: 'PRIMARY KEY (id, owner)' })
    assert.deepEqual(columnRole(t, 'owner'), { role: 'primary', title: 'PRIMARY KEY (id, owner)\nFOREIGN KEY (owner) REFERENCES users(id)' })
    assert.deepEqual(columnRole(t, 'team'), { role: 'foreign', title: 'FOREIGN KEY (team) REFERENCES teams(id)\nIndexed by team_fk' })
    assert.deepEqual(columnRole(t, 'code'), { role: 'unique', title: 'UNIQUE (code)' })
    assert.deepEqual(columnRole(t, 'date'), { role: 'index', title: 'Indexed by by_date' })
    assert.equal(columnRole(t, 'note'), null)
  })

  it('leaves out the indexes behind keys', () => {
    assert.deepEqual(ownIndexes(t).map((i) => i.name), ['team_fk', 'by_date'])
  })

  it('says where a foreign key points, and a name only when someone chose it', () => {
    const foreign = (definition: string) => keyHint({ name: 'fk', kind: 'foreign key', definition })
    assert.equal(foreign('FOREIGN KEY (a, b) REFERENCES shop.orders(id, line) ON DELETE CASCADE'), '→ shop.orders')
    assert.equal(foreign('FOREIGN KEY (a) REFERENCES users ON DELETE CASCADE'), '→ users')
    assert.equal(foreign('FOREIGN KEY (a) REFERENCES "order (old)" (id)'), '→ "order (old)"')
    assert.equal(foreign('FOREIGN KEY (a) REFERENCES `my db`.users (id)'), '→ `my db`.users')
    assert.equal(foreign('?'), 'fk')
    const named = (name: string, kind: string) => keyHint({ name, kind, definition: '' })
    assert.equal(named('orders_pkey', 'primary key'), 'orders_pkey')
    assert.equal(named('PRIMARY', 'primary key'), '')
    assert.equal(named('primary key', 'primary key'), '')
    assert.equal(named('sqlite_autoindex_users_1', 'unique'), '')
  })
})
