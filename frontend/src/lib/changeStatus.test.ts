import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { changeMap } from './changeStatus'

const f = (path: string, kind: string) => ({ path, kind, origPath: '' })

describe('changeMap', () => {
  it('marks a modified file and its folders', () => {
    const m = changeMap([{ root: '/r', files: [f('a/b/c.ts', 'modified')] }])
    assert.equal(m.get('/r/a/b/c.ts'), 'modified')
    assert.equal(m.get('/r/a/b'), 'modified')
    assert.equal(m.get('/r/a'), 'modified')
    assert.equal(m.get('/r'), 'modified')
    assert.equal(m.get('/r/other'), undefined)
  })

  it('colours the folders of an untracked folder\'s files and a listed directory', () => {
    const m = changeMap([{ root: '/r', files: [f('new/x.ts', 'untracked'), f('new/deep/y.ts', 'untracked'), f('sub/', 'untracked')] }])
    assert.equal(m.get('/r/new'), 'untracked')
    assert.equal(m.get('/r/new/deep'), 'untracked')
    assert.equal(m.get('/r/sub'), 'untracked')
  })

  it('lets conflicts beat modified beat new in a parent folder', () => {
    const files = [f('d/a', 'untracked'), f('d/b', 'modified'), f('d/c', 'conflicted'), f('e/a', 'untracked'), f('e/b', 'modified'), f('g/a', 'untracked'), f('g/b', 'added')]
    const m = changeMap([{ root: '/r', files }])
    assert.equal(m.get('/r/d'), 'conflicted')
    assert.equal(m.get('/r/e'), 'modified')
    assert.equal(m.get('/r/g'), 'added')
    assert.equal(m.get('/r'), 'conflicted')
  })

  it('maps a rename to its new path and a deletion to no folder', () => {
    const m = changeMap([{ root: '/r', files: [{ path: 'n/new.ts', origPath: 'o/old.ts', kind: 'renamed' }, f('gone/x.ts', 'deleted')] }])
    assert.equal(m.get('/r/n/new.ts'), 'renamed')
    assert.equal(m.get('/r/o/old.ts'), undefined)
    assert.equal(m.get('/r/gone/x.ts'), 'deleted')
    assert.equal(m.get('/r/gone'), undefined)
  })

  it('handles two repositories', () => {
    const m = changeMap([{ root: '/a', files: [f('x', 'modified')] }, { root: '/b', files: [f('y/z', 'added')] }])
    assert.equal(m.get('/a/x'), 'modified')
    assert.equal(m.get('/b/y'), 'added')
    assert.equal(m.get('/a/y'), undefined)
  })

  it('gives a nested repository its own subtree', () => {
    const m = changeMap([
      { root: '/a', files: [f('sub/', 'untracked'), f('sub/inner/q', 'untracked'), f('top', 'modified')] },
      { root: '/a/sub', files: [f('inner/q', 'conflicted')] },
    ])
    assert.equal(m.get('/a/sub/inner/q'), 'conflicted')
    assert.equal(m.get('/a/sub'), 'conflicted')
    assert.equal(m.get('/a/top'), 'modified')
    assert.equal(m.get('/a'), 'modified')
  })
})

it('colours Windows files and the folders above them', () => {
  const map = changeMap([{ root: 'C:\\p', files: [{ path: 'src/db/a.go', kind: 'modified' }] }] as unknown as Parameters<typeof changeMap>[0])
  assert.deepEqual([...map.keys()].sort(), ['C:\\p', 'C:\\p\\src', 'C:\\p\\src\\db', 'C:\\p\\src\\db\\a.go'])
})
