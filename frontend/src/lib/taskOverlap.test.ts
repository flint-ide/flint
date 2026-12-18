import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { overlapNote } from './taskOverlap'

const titles: Record<string, string> = { b: 'Fix login', c: 'Refactor auth' }

describe('overlapNote', () => {
  it('says nothing without overlaps', () => {
    assert.equal(overlapNote(undefined, () => ''), null)
    assert.equal(overlapNote({ task: 'a', with: [] }, () => ''), null)
  })

  it('names the other task and the shared files, as "may conflict"', () => {
    const n = overlapNote({ task: 'a', with: [{ task: 'b', files: ['x.go', 'y.go'], more: 0 }] }, (id) => titles[id])
    assert.equal(n?.label, 'overlaps 1 task')
    assert.match(n!.tooltip, /may conflict/)
    assert.match(n!.tooltip, /also changed by “Fix login”: x\.go, y\.go$/)
  })

  it('counts several tasks, shortens long lists and falls back to the id', () => {
    const files = ['1', '2', '3', '4', '5', '6', '7']
    const n = overlapNote(
      { task: 'a', with: [{ task: 'b', files, more: 3 }, { task: 'zz', files: ['q'], more: 0 }] },
      (id) => titles[id],
    )
    assert.equal(n?.label, 'overlaps 2 tasks')
    assert.match(n!.tooltip, /“Fix login”: 1, 2, 3, 4, 5 and 5 more\n/)
    assert.match(n!.tooltip, /“zz”: q/)
  })
})
