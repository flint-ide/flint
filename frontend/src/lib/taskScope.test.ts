import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { groupByScope, scopeWording } from './taskScope'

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

describe('scopeWording', () => {
  it("names the task's expected paths and says they are not enforced", () => {
    const w = scopeWording(['src/**', 'docs'], 'task')
    assert.equal(w.outside, 'Outside the expected paths')
    assert.equal(w.inside, 'In the expected paths')
    assert.match(w.tooltip, /expected paths: src\/\*\*, docs\. A review aid only/)
  })

  it("names the agent's scope otherwise", () => {
    for (const from of ['agent', '']) {
      const w = scopeWording(['src/**'], from)
      assert.equal(w.outside, 'Outside the requested scope')
      assert.equal(w.inside, 'In scope')
      assert.match(w.tooltip, /^The agent's scope: src\/\*\*\./)
    }
  })
})
