import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  callStatement,
  databaseSizeQuery,
  ddlStatement,
  deleteStatement,
  dropStatement,
  indexesQuery,
  inList,
  insertRowStatement,
  insertStatement,
  selectStatement,
  sqlLiteral,
  tableSizeQuery,
  tableSizesQuery,
  truncateStatement,
  updateStatement,
} from './sqlScripts'

const t = { schema: 'public', name: 'Order', kind: 'table', columns: [{ name: 'id', type: 'int' }, { name: 'note', type: 'text' }] }

describe('sqlLiteral', () => {
  it('quotes text, keeps numbers bare and escapes per dialect', () => {
    assert.equal(sqlLiteral('postgres', null), 'NULL')
    assert.equal(sqlLiteral('postgres', 42), '42')
    assert.equal(sqlLiteral('postgres', true), 'true')
    assert.equal(sqlLiteral('postgres', "it's \\"), "'it''s \\'")
    assert.equal(sqlLiteral('clickhouse', "it's \\"), "'it''s \\\\'")
    assert.equal(sqlLiteral('postgres', { a: 1 }), `'{"a":1}'`)
  })
})

describe('table statements', () => {
  it('lists the columns, quoting where needed', () => {
    assert.equal(selectStatement('postgres', t), 'SELECT id,\n       note\nFROM public."Order"\nLIMIT 100;\n')
    assert.match(insertStatement('postgres', t), /^INSERT INTO public\."Order" \(id, note\)\nVALUES \(\n {4}NULL, -- id int\n {4}NULL -- note text\n\);/)
    assert.match(updateStatement('postgres', t), /^UPDATE public\."Order"\nSET\n {4}id = NULL,\n {4}note = NULL\nWHERE false;/)
    assert.match(updateStatement('clickhouse', t), /\nALTER TABLE public\.`Order`\nUPDATE/)
    assert.equal(deleteStatement('clickhouse', t), 'DELETE FROM public.`Order`\nWHERE false;\n')
  })

  it('shows real DDL on ClickHouse and a labelled rebuild on Postgres', () => {
    assert.equal(ddlStatement('clickhouse', t), 'SHOW CREATE TABLE public.`Order`;\n')
    const pg = ddlStatement('postgres', t)
    assert.match(pg, /^-- Rebuilt from the column list/)
    assert.match(pg, /CREATE TABLE public\."Order" \(\n {4}id int,\n {4}note text\n\);/)
  })

  it('drops the right kind of object', () => {
    assert.equal(dropStatement('postgres', t), 'DROP TABLE public."Order";\n')
    assert.equal(dropStatement('postgres', { ...t, kind: 'materialized view' }), 'DROP MATERIALIZED VIEW public."Order";\n')
    assert.equal(dropStatement('clickhouse', { ...t, kind: 'materialized view' }), 'DROP VIEW public.`Order`;\n')
    assert.equal(dropStatement('clickhouse', { ...t, kind: 'dictionary' }), 'DROP DICTIONARY public.`Order`;\n')
  })

  it('quotes reserved words, so a column named user is not current_user', () => {
    const r = { schema: 'public', name: 'order', columns: [{ name: 'user', type: 'text' }, { name: 'id', type: 'int' }] }
    assert.equal(selectStatement('postgres', r), 'SELECT "user",\n       id\nFROM public."order"\nLIMIT 100;\n')
  })

  it('passes the quoted relation name to the Postgres size functions', () => {
    assert.match(tableSizeQuery('postgres', t), /pg_total_relation_size\('public\."Order"'\)/)
  })
})

describe('MySQL and SQLite statements', () => {
  const m = { schema: 'shop', name: "o'x", kind: 'table', columns: [{ name: 'key', type: 'int' }, { name: 'a`b', type: 'text' }] }

  it("quotes with the engine's own quotes", () => {
    assert.equal(selectStatement('mysql', m), "SELECT `key`,\n       `a``b`\nFROM shop.`o'x`\nLIMIT 100;\n")
    assert.equal(selectStatement('sqlite', m), 'SELECT "key",\n       "a`b"\nFROM shop."o\'x"\nLIMIT 100;\n')
    assert.equal(sqlLiteral('mysql', "a\\'"), "'a\\\\'''")
    assert.equal(sqlLiteral('sqlite', "a\\'"), "'a\\'''")
  })

  it('reads the DDL and the indexes from the engine', () => {
    assert.equal(ddlStatement('mysql', m), "SHOW CREATE TABLE shop.`o'x`;\n")
    assert.match(ddlStatement('sqlite', m), /FROM sqlite_schema\nWHERE tbl_name = 'o''x';/)
    assert.equal(indexesQuery('mysql', m), "SHOW INDEX FROM shop.`o'x`;\n")
    assert.match(indexesQuery('sqlite', m), /pragma_index_list\('o''x'\)/)
  })

  it('asks for sizes and empties a table the way the engine can', () => {
    assert.match(tableSizeQuery('mysql', m), /TABLE_SCHEMA = 'shop' AND TABLE_NAME = 'o''x'/)
    assert.match(tableSizeQuery('sqlite', m), /FROM dbstat/)
    assert.match(tableSizesQuery('mysql', 'shop'), /TABLE_SCHEMA = 'shop'/)
    assert.match(databaseSizeQuery('sqlite', 'main'), /pragma_page_count/)
    assert.equal(truncateStatement('mysql', m), "TRUNCATE TABLE shop.`o'x`;\n")
    assert.equal(truncateStatement('sqlite', m), 'DELETE FROM shop."o\'x";\n')
  })
})

describe('row statements', () => {
  it('builds an INSERT of a result row and an IN list without duplicates', () => {
    assert.equal(insertRowStatement('postgres', 'users', ['id', 'Name'], [1, null]), 'INSERT INTO users (id, "Name") VALUES (1, NULL);')
    assert.equal(inList('postgres', [1, 'a', 1, null]), "(1, 'a')")
  })
})

describe('callStatement', () => {
  const param = (name: string, type: string, extra: { hasDefault?: boolean; variadic?: boolean } = {}) => ({
    name,
    type,
    hasDefault: false,
    variadic: false,
    ...extra,
  })
  const call = (parameters: ReturnType<typeof param>[], kind = 'function', name = 'f') =>
    callStatement({ schema: 'flint_it_call', name, kind, parameters })
  const optional = { hasDefault: true }

  // The Go integration test (TestPostgresCallParameters) runs these shapes on a server.
  it('names each argument and comments out the ones with a default', () => {
    assert.equal(
      call([param('p_id', 'bigint'), param('p_limit', 'integer', optional), param('p_note', 'text', optional)], 'function', 'defaults'),
      'SELECT *\nFROM flint_it_call.defaults(\n    p_id => NULL::bigint\n    -- , p_limit => NULL::integer -- optional\n    -- , p_note => NULL::text -- optional\n);\n',
    )
  })

  it('has no leading comma when every argument is optional', () => {
    assert.equal(
      call([param('a', 'integer', optional), param('b', 'integer', optional)]),
      'SELECT *\nFROM flint_it_call.f(\n    -- a => NULL::integer -- optional\n    -- , b => NULL::integer -- optional\n);\n',
    )
  })

  it('calls with empty parentheses when there is nothing to pass', () => {
    assert.equal(call([], 'function', 'none'), 'SELECT *\nFROM flint_it_call.none();\n')
  })

  it('uses CALL for a procedure', () => {
    assert.equal(call([param('p_out', 'integer')], 'procedure'), 'CALL flint_it_call.f(\n    p_out => NULL::integer\n);\n')
  })

  it('goes positional when any argument is unnamed, keeping the names as comments', () => {
    assert.equal(
      call([param('p_a', 'integer'), param('', 'text', optional), param('p_c', 'text', optional)]),
      'SELECT *\nFROM flint_it_call.f(\n    NULL::integer -- p_a\n    -- , NULL::text -- optional\n    -- , NULL::text -- optional: p_c\n);\n',
    )
  })

  it('marks a VARIADIC argument and passes it as an array', () => {
    assert.equal(
      call([param('p_values', 'integer[]', { variadic: true })], 'function', 'sum_all'),
      'SELECT *\nFROM flint_it_call.sum_all(\n    VARIADIC p_values => NULL::integer[]\n);\n',
    )
  })

  it('does not cast to a pseudo-type', () => {
    assert.equal(
      call([param('a', 'anyelement'), param('b', '"any"'), param('c', 'anycompatiblearray'), param('d', 'anything')]),
      'SELECT *\nFROM flint_it_call.f(\n    a => NULL\n    , b => NULL\n    , c => NULL\n    , d => NULL::anything\n);\n',
    )
  })

  it('quotes identifiers and keeps a multi-line name inside its comment', () => {
    assert.equal(
      callStatement({ schema: 'My', name: 'do"it', kind: 'function', parameters: [param('User', 'text'), param('a\nb', 'text', optional)] }),
      'SELECT *\nFROM "My"."do""it"(\n    "User" => NULL::text\n    -- , "a\n    -- b" => NULL::text -- optional\n);\n',
    )
  })
})
