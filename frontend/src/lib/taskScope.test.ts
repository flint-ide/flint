import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { groupByScope } from './taskScope'

describe('groupByScope', () => {
  const files = [{ path: 'src/a.go' }, { path: 'go.mod' }, { path: 'src/b.go' }, { path: 'Makefile' }]

  it('puts the files outside first, keeping the order of each group', () => {
    const g = groupByScope(files, ['Makefile', 'go.mod'])
    assert.equal(g.scoped, true)
    assert.deepEqual(g.outside.map((f) => f.path), ['go.mod', 'Makefile'])
    assert.deepEqual(g.inside.map((f) => f.path), ['src/a.go', 'src/b.go'])
  })

  it('keeps one flat list when nothing is outside or no scope was sent', () => {
    for (const outside of [[], null, undefined, ['not/changed.txt']]) {
      const g = groupByScope(files, outside)
      assert.equal(g.scoped, false)
      assert.deepEqual(g.outside, [])
      assert.deepEqual(g.inside, files)
    }
  })

  it('takes no files', () => {
    assert.deepEqual(groupByScope(null, ['x']), { scoped: false, outside: [], inside: [] })
  })
})
