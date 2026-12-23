import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { EditorState, type TransactionSpec } from '@codemirror/state'
import type { EditorView } from '@codemirror/view'
import { go } from '@codemirror/lang-go'
import { crumbSiblings, crumbsAt } from './outline'
import { outlineField, outlineNow, outlineOf, setOutline, stepFunction } from './outlineField'

const GO = `package p

type Cart struct{ n int }

func (c *Cart) Add() {
	c.n++
}

func (c *Cart) Total() int { return c.n }

func (s *Store) Load() {
	open := func() {}
}

func run() {}
`
/** An editor without a page: enough for what reads and changes only the state. */
function editor(text: string) {
  const view = {
    state: EditorState.create({ doc: text, extensions: [go().language, outlineField] }),
    dispatch: (spec: TransactionSpec) => void (view.state = view.state.update(spec).state),
    scrollDOM: { getBoundingClientRect: () => ({ top: 0, height: 1000 }) },
    lineBlockAt: () => ({ top: 300 }),
    documentTop: 0,
    defaultLineHeight: 20,
  }
  return view as unknown as EditorView
}
const at = (part: string) => GO.indexOf(part)
const labels = (v: EditorView, pos: number) => crumbsAt(outlineOf(v.state), pos).map((c) => c.label)

describe('the outline of an editor', () => {
  it('is there for a command before any source has answered', () => {
    const view = editor(GO)
    assert.equal(outlineOf(view.state).size, 0)
    const now = outlineNow(view)
    assert.deepEqual([now.source, now.complete], ['tree', true])
    assert.deepEqual(now.topLevel().map((i) => now.at(i).name), ['Cart', 'Add', 'Total', 'Load', 'run'])
  })

  it('moves with the text and is kept until it is replaced', () => {
    const view = editor(GO)
    view.dispatch({ effects: setOutline.of(outlineNow(view)) })
    view.dispatch({ changes: { from: 0, insert: '// a comment\n' } })
    assert.deepEqual(labels(view, 13 + at('c.n++')), ['Cart', 'Add'])
    assert.equal(outlineNow(view), outlineOf(view.state)) // known, so nothing is read again
  })

  it('has breadcrumbs with the type of a method, wherever that is declared', () => {
    const view = editor(GO)
    view.dispatch({ effects: setOutline.of(outlineNow(view)) })
    const outline = outlineOf(view.state)
    const lists = (pos: number) => crumbsAt(outline, pos).map((c) => `${c.label}: ${crumbSiblings(outline, c).map((i) => outline.at(i).name)}`)
    assert.deepEqual(lists(at('c.n++')), ['Cart: Cart,Add,Total,Load,run', 'Add: Add,Total'])
    assert.deepEqual(lists(at('open')), ['Store: Cart,Add,Total,Load,run', 'Load: Load'])
    assert.deepEqual(lists(0), ['…: Cart,Add,Total,Load,run'])
    assert.deepEqual(crumbsAt(outlineOf(editor('').state), 0), [])
  })

  it('steps to the name of the next and the previous function, and stays at the ends', () => {
    const view = editor(GO)
    const word = () => view.state.sliceDoc(view.state.selection.main.head).match(/^\w+/)?.[0]
    const seen = [1, 1, -1, -1].map((step) => (stepFunction(view, step as 1 | -1), word()))
    assert.deepEqual(seen, ['Add', 'Total', 'Add', 'Add'])
    view.dispatch({ selection: { anchor: GO.length } })
    stepFunction(view, 1)
    assert.equal(view.state.selection.main.head, GO.length)
  })
})
