import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { snippet } from '@codemirror/autocomplete'
import { history, undo } from '@codemirror/commands'
import { EditorSelection, EditorState, type TransactionSpec } from '@codemirror/state'
import type { EditorView } from '@codemirror/view'
import type { NextEdit } from './nextEdit'
import { dismissNextEdit, goOrTake, setShown, shownField } from './nextEditWidget'

// The parts of an EditorView the commands use, without a DOM.
class View {
  state: EditorState
  visible = true
  constructor(doc: string, cursor: number, extensions: Parameters<typeof EditorState.create>[0] = {}) {
    this.state = EditorState.create({ doc, selection: { anchor: cursor }, extensions: [shownField, history(), extensions.extensions ?? []] })
  }
  dispatch = (spec: TransactionSpec) => {
    this.state = (spec as { state?: EditorState }).state ?? this.state.update(spec).state
  }
  coordsAtPos = () => (this.visible ? { top: 10, bottom: 20 } : null)
  scrollDOM = { getBoundingClientRect: () => ({ top: 0, bottom: 100 }) }
  get view() {
    return this as unknown as EditorView
  }
  get doc() {
    return this.state.sliceDoc()
  }
  get shown() {
    return this.state.field(shownField)
  }
  show(...edits: NextEdit[]) {
    this.dispatch({ effects: setShown.of(edits) })
  }
}

const put = (from: number, insert: string, to = from): NextEdit => ({ block: false, changes: [{ from, to, insert }] })

describe('goOrTake', () => {
  it('is Tab as usual when nothing is shown', () => {
    assert.equal(goOrTake(new View('a', 0).view), false)
  })

  it('takes an edit at the cursor, and one undo takes it back', () => {
    const v = new View('one\ntwo', 3)
    v.show({ block: false, changes: [{ from: 0, to: 3, insert: 'ONE' }, { from: 4, to: 7, insert: 'TWO!' }] })
    assert.equal(goOrTake(v.view), true)
    assert.equal(v.doc, 'ONE\nTWO!')
    assert.equal(v.state.selection.main.head, 8)
    assert.equal(v.shown, null)
    undo({ state: v.state, dispatch: (tr) => v.dispatch(tr as TransactionSpec) })
    assert.equal(v.doc, 'one\ntwo')
  })

  it('goes to an edit some lines away first, then to the next one', () => {
    const v = new View('1\n2\n3\n4\n5\n6', 0)
    v.show(put(5, '!'), put(11, '?'))
    goOrTake(v.view)
    assert.deepEqual([v.state.selection.main.head, v.doc], [5, '1\n2\n3\n4\n5\n6'])
    goOrTake(v.view)
    assert.equal(v.doc, '1\n2\n3!\n4\n5\n6')
    assert.deepEqual(v.shown?.edits, [put(12, '?')])
    goOrTake(v.view)
    goOrTake(v.view)
    assert.equal(v.doc, '1\n2\n3!\n4\n5\n6?')
  })

  it('goes to an edit that is scrolled out of view before taking it', () => {
    const v = new View('ab', 2)
    v.show(put(1, '-'))
    v.visible = false
    goOrTake(v.view)
    assert.deepEqual([v.doc, v.state.selection.main.head], ['ab', 1])
    v.visible = true
    goOrTake(v.view)
    assert.equal(v.doc, 'a-b')
  })

  it('writes the line breaks of the file', () => {
    const v = new View('a\r\nb', 1, { extensions: EditorState.lineSeparator.of('\r\n') })
    v.show(put(1, '\nx'))
    goOrTake(v.view)
    assert.equal(v.doc, 'a\r\nx\r\nb')
  })
})

describe('a shown prediction', () => {
  const shown = () => {
    const v = new View('ab\ncd', 2)
    v.show(put(2, 'xyz'), put(5, '!'))
    return v
  }

  it('stays while its text is typed, and the others move along', () => {
    const v = shown()
    v.dispatch({ changes: { from: 2, insert: 'x' }, selection: { anchor: 3 }, userEvent: 'input.type' })
    assert.deepEqual(v.shown?.edits, [put(3, 'yz'), put(6, '!')])
  })

  it('goes away with Esc, a cursor move or another edit', () => {
    for (const spec of [
      { selection: { anchor: 0 } },
      { changes: { from: 2, insert: 'q' }, userEvent: 'input.type' },
      { changes: { from: 1, to: 2 }, userEvent: 'delete.backward' },
      { changes: { from: 2, insert: 'x' }, userEvent: 'input.paste' },
    ] as TransactionSpec[]) {
      const v = shown()
      v.dispatch(spec)
      assert.equal(v.shown, null, JSON.stringify(spec))
    }
    const v = shown()
    assert.equal(dismissNextEdit(v.view), true)
    assert.equal(v.shown, null)
    assert.equal(dismissNextEdit(v.view), false)
  })

  it('leaves Tab and Esc to a snippet and waits behind it', () => {
    const v = new View('', 0)
    snippet('for (${i}; ${n}) {}')(v.view, null, 0, 0)
    v.show(put(0, 'x'))
    assert.equal(v.shown?.hidden, true)
    assert.equal(goOrTake(v.view), false)
    assert.equal(dismissNextEdit(v.view), false)
    const cursors = new View('ab', 0, { extensions: EditorState.allowMultipleSelections.of(true) })
    cursors.show(put(0, 'x'))
    cursors.dispatch({ selection: EditorSelection.create([EditorSelection.cursor(0), EditorSelection.cursor(1)]) })
    assert.equal(cursors.shown, null)
  })
})
