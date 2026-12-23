import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { ChangeSet, Text, type ChangeSpec } from '@codemirror/state'
import { EditHistory, MAX_EDITS } from './editHistory'

class File {
  doc: Text
  constructor(readonly history: EditHistory, readonly path: string, text: string) {
    this.doc = Text.of(text.split('\n'))
  }
  edit(...changes: { from: number; to?: number; insert?: string }[]) {
    const set = ChangeSet.of(changes as ChangeSpec, this.doc.length)
    const before = this.doc
    this.doc = set.apply(before)
    this.history.record(this.path, before, this.doc, set)
  }
  type(at: number, text: string) {
    ;[...text].forEach((ch, i) => this.edit({ from: at + i, insert: ch }))
  }
  find(s: string) {
    return this.doc.toString().indexOf(s)
  }
}

const numbered = (n: number) => Array.from({ length: n }, (_, i) => `line ${i + 1}`).join('\n')

describe('EditHistory', () => {
  it('makes typing one edit with its context', () => {
    const h = new EditHistory()
    const f = new File(h, '/p/a.go', numbered(9))
    f.type(f.find('line 5') + 6, ' new')
    assert.deepEqual(h.edits(), [{ path: '/p/a.go', diff: '@@ -2,7 +2,7 @@\n line 2\n line 3\n line 4\n-line 5\n+line 5 new\n line 6\n line 7\n line 8\n' }])
    assert.equal(h.before('/p/a.go')!.toString(), numbered(9))
    assert.equal(h.before('/p/b.go'), null)
  })

  it('joins edits near each other and splits distant ones', () => {
    const h = new EditHistory()
    const f = new File(h, 'a', numbered(40))
    f.edit({ from: 0, to: 4, insert: 'row' })
    f.edit({ from: f.find('line 4'), to: f.find('line 4') + 4, insert: 'row' })
    assert.deepEqual(h.edits().map((e) => e.diff), ['@@ -1,7 +1,7 @@\n-line 1\n+row 1\n line 2\n line 3\n-line 4\n+row 4\n line 5\n line 6\n line 7\n'])
    f.edit({ from: f.find('line 30'), insert: 'x\n' })
    assert.equal(h.edits().length, 2)
    assert.equal(h.edits()[1].diff, '@@ -27,6 +27,7 @@\n line 27\n line 28\n line 29\n+x\n line 30\n line 31\n line 32\n')
    // Going back up starts another one.
    f.edit({ from: 0, insert: '!' })
    assert.equal(h.edits().length, 3)
  })

  it('forgets what was taken back', () => {
    const h = new EditHistory()
    const f = new File(h, 'a', numbered(5))
    f.type(0, 'ab')
    f.edit({ from: 0, to: 2 })
    assert.deepEqual(h.edits(), [])
  })

  it('keeps edits of several files in order', () => {
    const h = new EditHistory()
    const a = new File(h, 'a', 'x')
    const b = new File(h, 'b', 'y')
    a.type(1, '1')
    b.type(1, '2')
    a.type(2, '3')
    assert.deepEqual(h.edits().map((e) => [e.path, e.diff]), [
      ['a', '@@ -1,1 +1,1 @@\n-x\n+x1\n'],
      ['b', '@@ -1,1 +1,1 @@\n-y\n+y2\n'],
      ['a', '@@ -1,1 +1,1 @@\n-x1\n+x13\n'],
    ])
  })

  it('starts again after a change it was not told about', () => {
    const h = new EditHistory()
    const f = new File(h, 'a', 'one\ntwo')
    f.type(3, '!')
    f.doc = Text.of(['agent', 'wrote', 'this']) // reloaded from disk
    f.type(5, '?')
    assert.deepEqual(h.edits().map((e) => e.diff), ['@@ -1,2 +1,2 @@\n-one\n+one!\n two\n', '@@ -1,3 +1,3 @@\n-agent\n+agent?\n wrote\n this\n'])
  })

  it('keeps the newest few and drops huge edits', () => {
    const h = new EditHistory()
    const f = new File(h, 'a', numbered(400))
    for (let i = 1; i <= MAX_EDITS + 3; i++) f.edit({ from: f.doc.line(i * 20).to, insert: `#${i}` })
    assert.equal(h.edits().length, MAX_EDITS)
    assert.match(h.edits()[MAX_EDITS - 1].diff, /#9/)
    f.edit({ from: 0, to: f.doc.length, insert: 'short' })
    assert.ok(h.edits().every((e) => !e.diff.includes('short')))
    h.clear()
    assert.deepEqual(h.edits(), [])
  })

  it('takes one change at several cursors as one edit', () => {
    const h = new EditHistory()
    const f = new File(h, 'a', 'a\nb\nc')
    f.edit({ from: 0, insert: '-' }, { from: 4, insert: '-' })
    assert.deepEqual(h.edits().map((e) => e.diff), ['@@ -1,3 +1,3 @@\n-a\n+-a\n b\n-c\n+-c\n'])
  })
})
