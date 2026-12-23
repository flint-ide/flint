import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { splitStatements, statementAt } from './sqlStatement'

describe('splitStatements', () => {
  it('splits on semicolons and trims', () => {
    const sqls = splitStatements('select 1;\n  select 2 ;\n').map((s) => s.sql)
    assert.deepEqual(sqls, ['select 1', 'select 2'])
  })

  it('ignores semicolons in strings, identifiers and comments', () => {
    const text = `select ';' as a, "x;y", \`b;c\` -- c;omment
from t /* ; */ where s = 'it''s;';
select 2`
    const sqls = splitStatements(text).map((s) => s.sql)
    assert.equal((sqls).length, 2)
    assert.equal(sqls[1], 'select 2')
  })

  it('handles postgres dollar quoting', () => {
    const text = 'create function f() returns int as $body$ select 1; $body$ language sql; select 3'
    const sqls = splitStatements(text).map((s) => s.sql)
    assert.equal((sqls).length, 2)
    assert.ok((sqls[0]).includes('$body$ select 1; $body$'))
  })

  it('handles backslash escapes in single quotes', () => {
    const sqls = splitStatements("select 'a\\';b'; select 2").map((s) => s.sql)
    assert.deepEqual(sqls, ["select 'a\\';b'", 'select 2'])
  })

  it('reads comments and quotes the way MySQL does', () => {
    const sqls = (text: string) => splitStatements(text, 'mysql').map((s) => s.sql)
    assert.deepEqual(sqls("select 1 # don't; stop\n; select 2"), ["select 1 # don't; stop", 'select 2'])
    assert.deepEqual(sqls('select 5--3; select 2 -- ; x'), ['select 5--3', 'select 2 -- ; x'])
    assert.deepEqual(sqls('select "a\\";b"; select $$; select 3'), ['select "a\\";b"', 'select $$', 'select 3'])
    assert.deepEqual(sqls('# only a note\n;-- another\n'), [])
  })

  it('takes a backslash as text in SQLite', () => {
    const sqls = splitStatements("select 'C:\\'; select 2", 'sqlite').map((s) => s.sql)
    assert.deepEqual(sqls, ["select 'C:\\'", 'select 2'])
  })

  it('drops comment-only chunks', () => {
    assert.deepEqual(splitStatements('-- just a note\n;\n/* x */'), [])
  })

  it('reports offsets into the original text', () => {
    const text = 'select 1;\n\n  select 2'
    const [, second] = splitStatements(text)
    assert.equal(text.slice(second.from, second.to), 'select 2')
  })
})

describe('statementAt', () => {
  const text = 'select 1;\n\nselect 2;\nselect 3'

  it('finds the statement under the cursor', () => {
    assert.equal(statementAt(text, text.indexOf('2'))?.sql, 'select 2')
  })

  it('treats the position just after a semicolon as the previous statement', () => {
    assert.equal(statementAt(text, text.indexOf(';') + 1)?.sql, 'select 1')
  })

  it('resolves blank lines to the preceding statement', () => {
    assert.equal(statementAt(text, text.indexOf('\n\n') + 1)?.sql, 'select 1')
  })

  it('returns null for empty input', () => {
    assert.equal(statementAt('  ', 0), null)
  })
})
