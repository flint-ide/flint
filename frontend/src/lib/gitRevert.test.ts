import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { history, undo } from '@codemirror/commands'
import { EditorState } from '@codemirror/state'
import { blockAtLine, revertChange, splitBaseLines, type ChangeBlock } from './gitRevert'

// Minimal line diff (common prefix/suffix as one block) to drive the tests without Go.
function blocks(base: string, cur: string): ChangeBlock[] {
  const a = splitBaseLines(base)
  const b = splitBaseLines(cur)
  let s = 0
  while (s < a.length && s < b.length && a[s] === b[s]) s++
  let e = 0
  while (e < a.length - s && e < b.length - s && a[a.length - 1 - e] === b[b.length - 1 - e]) e++
  return s === a.length && s === b.length ? [] : [{ fromA: s, toA: a.length - e, fromB: s, toB: b.length - e }]
}

function revert(base: string, cur: string, crlf = false): string {
  const state = EditorState.create({ doc: cur, extensions: crlf ? [EditorState.lineSeparator.of('\r\n')] : [] })
  const [block] = blocks(base, cur)
  const tr = state.update({ changes: revertChange(state.doc, base, block, state.lineBreak) })
  return tr.state.sliceDoc()
}

describe('revertChange', () => {
  const cases: [string, string, string][] = [
    ['modified middle', 'a\nb\nc', 'a\nX\nc'],
    ['added middle', 'a\nc', 'a\nb\nc'],
    ['added at start', 'b\nc', 'a\nb\nc'],
    ['added at end', 'a\nb', 'a\nb\nc'],
    ['deleted middle', 'a\nb\nc', 'a\nc'],
    ['deleted at start', 'a\nb\nc', 'b\nc'],
    ['deleted at end', 'a\nb\nc', 'a\nb'],
    ['trailing newline added', 'a\nb', 'a\nb\n'],
    ['trailing newline removed', 'a\nb\n', 'a\nb'],
    ['empty base', '', 'a\nb'],
    ['empty file', 'a\nb', ''],
    ['everything replaced', 'a\nb', 'x\ny\nz'],
  ]
  for (const [name, base, cur] of cases) {
    it(name, () => assert.equal(revert(base, cur), base))
  }

  it('keeps CRLF line breaks', () => {
    const base = 'a\r\nb\r\nc'
    assert.equal(revert(base, 'a\r\nc', true), base)
    assert.equal(revert(base, 'a\r\nX\r\nc', true), base)
    assert.equal(revert('a\r\nb', 'a\r\nb\r\nc', true), 'a\r\nb')
  })

  it('reverting every block in turn restores the base, and undo returns the change', () => {
    const base = 'a\nb\nc\nd\ne'
    let state = EditorState.create({ doc: 'a\nB\nc\nd\nE\nf', extensions: [history()] })
    const original = state.doc.toString()
    // Blocks are recomputed per revert, like the click handler does.
    const diff = (s: EditorState) => {
      const a = splitBaseLines(base)
      const b = splitBaseLines(s.doc.toString())
      const out: ChangeBlock[] = []
      if (b[1] !== a[1]) out.push({ fromA: 1, toA: 2, fromB: 1, toB: 2 })
      if (b[4] !== a[4] || b.length > a.length) out.push({ fromA: 4, toA: 5, fromB: 4, toB: b.length })
      return out
    }
    for (let block = diff(state)[0]; block; block = diff(state)[0]) {
      state = state.update({ changes: revertChange(state.doc, base, block, state.lineBreak), userEvent: 'revert' }).state
    }
    assert.equal(state.doc.toString(), base)
    // Adjacent reverts may merge into one history event: undo until the text stops changing.
    for (let prev = ''; prev !== state.doc.toString(); ) {
      prev = state.doc.toString()
      undo({ state, dispatch: (tr) => (state = tr.state) })
    }
    assert.equal(state.doc.toString(), original)
  })
})

describe('blockAtLine', () => {
  const list: ChangeBlock[] = [
    { fromA: 1, toA: 2, fromB: 1, toB: 3 },
    { fromA: 4, toA: 6, fromB: 5, toB: 5 },
  ]
  it('finds changed and added lines in range', () => {
    assert.equal(blockAtLine(list, 2, 8), list[0])
    assert.equal(blockAtLine(list, 3, 8), undefined)
  })
  it('maps a deletion to the line after it, clamped at the end', () => {
    assert.equal(blockAtLine(list, 5, 8), list[1])
    const end = { fromA: 2, toA: 3, fromB: 4, toB: 4 }
    assert.equal(blockAtLine([end], 3, 4), end)
    assert.equal(blockAtLine([end], 2, 4), undefined)
  })
})
