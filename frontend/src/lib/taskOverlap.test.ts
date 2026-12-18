import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { fileMarkers, moreFilesText, overlapEntries, overlapNote, shortTitle } from './taskOverlap'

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

describe('overlap details', () => {
  const o = { task: 'a', with: [{ task: 'b', files: ['x.go', 'y.go'], more: 2 }, { task: 'c', files: ['y.go'], more: 0 }] }

  it('lists the other tasks with titles, falling back to the id', () => {
    const e = overlapEntries(o, (id) => titles[id])
    assert.deepEqual(e.map((x) => x.title), ['Fix login', 'Refactor auth'])
    assert.equal(overlapEntries(undefined, () => '').length, 0)
    assert.equal(overlapEntries(o, () => undefined)[0].title, 'b')
  })

  it('says how many shared files are not listed, and nothing when all are', () => {
    assert.equal(moreFilesText(0), '')
    assert.equal(moreFilesText(1), 'and 1 more shared file not listed')
    assert.equal(moreFilesText(2), 'and 2 more shared files not listed')
  })

  it('marks listed files with the one other task, or counts several', () => {
    const m = fileMarkers(o, (id) => titles[id])
    assert.equal(m.get('x.go')?.label, 'also in Fix login')
    assert.deepEqual(m.get('x.go')?.tasks, ['b'])
    assert.equal(m.get('y.go')?.label, 'also in 2 tasks')
    assert.match(m.get('y.go')!.tooltip, /“Fix login”, “Refactor auth”.*may conflict/)
    assert.equal(m.has('z.go'), false)
    assert.equal(fileMarkers(undefined, () => '').size, 0)
  })

  it('shortens long titles in the label only', () => {
    assert.equal(shortTitle('short'), 'short')
    assert.equal(shortTitle('A very long task title indeed', 12), 'A very long…')
    const long = 'Rewrite the whole authentication layer'
    const m = fileMarkers({ task: 'a', with: [{ task: 'b', files: ['f'], more: 0 }] }, () => long)
    assert.ok(m.get('f')!.label.endsWith('…'))
    assert.ok(m.get('f')!.tooltip.includes(long))
  })
})
