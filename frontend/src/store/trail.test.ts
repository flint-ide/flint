import { afterEach, beforeEach, describe, it, mock } from 'node:test'
import assert from 'node:assert/strict'
import { EditorState, type TransactionSpec } from '@codemirror/state'
import type { EditorView, ViewUpdate } from '@codemirror/view'
import { go } from '@codemirror/lang-go'
import { outlineField, outlineNow, setOutline } from '../lib/outlineField'
import { JUMP } from '../lib/trail'
import { registerView, useEditor } from './editor'
import { Recorder, currentPlace, goToPlace, jumpTo, subscribeTrail } from './trail'

const A = 'package p\n\nfunc start() {\n\tplan()\n}\n\nfunc plan() {\n\treturn\n}\n'
const B = 'package p\n\nfunc other() {\n\tstart()\n}\n'

/** What a file's editor is to the trail: a state, transactions and the recorder. */
class FakeView {
  state: EditorState
  recorder: Recorder
  scrollDOM = {}
  constructor(path: string, text: string) {
    this.state = EditorState.create({ doc: text, extensions: [go().language, outlineField] })
    this.recorder = new Recorder(this as unknown as EditorView, path)
  }
  dispatch(spec: TransactionSpec) {
    const tr = this.state.update(spec)
    this.state = tr.state
    this.recorder.update({ transactions: [tr], docChanged: tr.docChanged, state: tr.state, startState: tr.startState } as unknown as ViewUpdate)
  }
  focus() {}
  at = (part: string) => this.state.doc.toString().indexOf(part)
}

const st = () => useEditor.getState()
const names = () => st().trail.map((p) => p.chain.join('/'))
const settled = () => new Promise<void>((done) => queueMicrotask(done))
let closers: (() => void)[] = []

function show(path: string, text: string): FakeView {
  const view = new FakeView(path, text)
  st().openFile(path)
  closers.push(registerView(`file:${path}`, view as unknown as EditorView))
  // The editor would do this by itself, a moment after it opened.
  view.dispatch({ effects: setOutline.of(outlineNow(view as unknown as EditorView)) })
  return view
}

beforeEach(() => {
  useEditor.setState({ tabs: [], activeId: null, backStack: [], forwardStack: [], hidden: [], trail: [] })
  closers = [subscribeTrail()]
})
afterEach(() => closers.forEach((close) => close()))

describe('recording the trail', () => {
  it('records both ends of a jump into another file', async () => {
    const a = show('/a.go', A)
    a.dispatch({ selection: { anchor: a.at('plan()') } })
    assert.deepEqual(names(), []) // moving the cursor is no visit
    st().openFile('/b.go', { line: 4, from: 1, to: 1 })
    assert.deepEqual(names(), ['start'])
    const b = new FakeView('/b.go', B)
    closers.push(registerView('file:/b.go', b as unknown as EditorView))
    b.dispatch({ selection: { anchor: b.at('start()') }, userEvent: JUMP })
    await settled()
    assert.deepEqual(names(), ['start']) // no outline yet
    b.dispatch({ effects: setOutline.of(outlineNow(b as unknown as EditorView)) })
    await settled()
    assert.deepEqual(names(), ['other', 'start'])
  })

  it('records a jump inside a file, and a function once', async () => {
    const a = show('/a.go', A)
    a.dispatch({ selection: { anchor: a.at('plan()') } })
    jumpTo(a as unknown as EditorView, a.at('plan() {'))
    await settled()
    assert.deepEqual(names(), ['plan', 'start'])
    jumpTo(a as unknown as EditorView, a.at('start() {'))
    await settled()
    assert.deepEqual(names(), ['start', 'plan'])
  })

  it('does not record a restored tab or a switch of tabs', () => {
    const a = show('/a.go', A)
    a.dispatch({ selection: { anchor: a.at('plan()') } })
    st().openTerminal('t1', 'zsh')
    st().setActive('file:/a.go')
    st().addTab({ id: 'file:/c.go', kind: 'file', path: '/c.go', openedIn: '', title: 'c.go', dirty: false, reveal: { line: 1, from: 0, to: 0, nonce: 1, quiet: true } })
    assert.deepEqual(names(), [])
  })

  it('records an edit once the user pauses', () => {
    mock.timers.enable({ apis: ['setTimeout'] })
    try {
      const a = show('/a.go', A)
      const type = () => a.dispatch({ changes: { from: a.at('return'), insert: 'x' }, selection: { anchor: a.at('return') + 1 }, userEvent: 'input.type' })
      type()
      mock.timers.tick(600)
      type()
      mock.timers.tick(600)
      assert.deepEqual(names(), [])
      mock.timers.tick(400)
      assert.deepEqual(names(), ['plan'])
      a.dispatch({ changes: { from: 0, insert: '// from disk\n' }, userEvent: 'external' })
      mock.timers.tick(2000)
      assert.deepEqual(names(), ['plan'])
    } finally {
      mock.timers.reset()
    }
  })

  it('goes back to a function that has moved in an open file', () => {
    const a = show('/a.go', A)
    a.dispatch({ selection: { anchor: a.at('return') } })
    const place = currentPlace()!
    a.dispatch({ changes: { from: a.at('func start'), insert: '// one\n// two\n' } })
    goToPlace(place)
    const tab = st().tabs[0]
    assert.ok(tab.kind === 'file' && tab.reveal)
    assert.deepEqual([tab.reveal.line, tab.reveal.from], [10, 1])
  })

  it('goes back into a closed file by its line, then by the name', async () => {
    goToPlace({ path: '/a.go', chain: ['plan'], below: 1, column: 1, line: 4 })
    const a = new FakeView('/a.go', A)
    closers.push(registerView('file:/a.go', a as unknown as EditorView))
    a.dispatch({ selection: { anchor: a.state.doc.line(4).from + 1 }, userEvent: JUMP })
    a.dispatch({ effects: setOutline.of(outlineNow(a as unknown as EditorView)) })
    await settled()
    assert.equal(a.state.selection.main.head, a.at('return'))
    await settled()
    assert.deepEqual(names(), ['plan'])
  })

  it('follows renamed files and forgets deleted ones', () => {
    const place = { chain: ['f'], below: 0, column: 0, line: 1 }
    for (const path of ['/p/src/a.go', '/p/srcx/b.go']) st().visit({ path, ...place })
    st().renamePath('/p/src', '/p/lib')
    assert.deepEqual(st().trail.map((p) => p.path), ['/p/srcx/b.go', '/p/lib/a.go'])
    st().closePaths(['/p/lib'])
    assert.deepEqual(st().trail.map((p) => p.path), ['/p/srcx/b.go'])
  })
})
