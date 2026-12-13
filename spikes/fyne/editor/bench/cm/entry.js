import {EditorView, lineNumbers, highlightActiveLine, highlightActiveLineGutter, drawSelection, keymap} from '@codemirror/view'
import {EditorState, EditorSelection} from '@codemirror/state'
import {go} from '@codemirror/lang-go'
import {syntaxHighlighting, defaultHighlightStyle, foldGutter, bracketMatching} from '@codemirror/language'
import {history, defaultKeymap, historyKeymap} from '@codemirror/commands'

const exts = [lineNumbers(), highlightActiveLineGutter(), foldGutter(), history(), drawSelection(),
  EditorState.allowMultipleSelections.of(true), syntaxHighlighting(defaultHighlightStyle), bracketMatching(),
  highlightActiveLine(), keymap.of([...defaultKeymap, ...historyKeymap]), go(),
  EditorView.theme({'&': {height: '100vh'}, '.cm-scroller': {fontFamily: 'monospace', fontSize: '14px'}})]
const view = new EditorView({parent: document.body, state: EditorState.create({doc: '', extensions: exts})})
const frame = () => new Promise(r => requestAnimationFrame(() => setTimeout(r, 0)))
const lat = []
let pending = null
document.addEventListener('keydown', e => { pending = e.timeStamp; requestAnimationFrame(() => setTimeout(() => { if (pending != null) { lat.push(performance.now() - pending); pending = null } }, 0)) }, true)
window.bench = {
  async open(text) {
    await frame()
    const t0 = performance.now()
    view.setState(EditorState.create({doc: text, extensions: exts}))
    await frame()
    return performance.now() - t0
  },
  place(where, n) {
    const doc = view.state.doc
    let start = where === 'end' ? doc.lines - n : Math.floor(doc.lines / 2)
    // Same line as the Fyne harness: first real Go code after the middle.
    if (where !== 'end') while (!/^\t.* := .*\(/.test(doc.line(start).text)) start++
    const ranges = []
    for (let i = 0; i < n; i++) { const l = doc.line(start + i); ranges.push(EditorSelection.cursor(l.to)) }
    view.dispatch({selection: EditorSelection.create(ranges, 0), scrollIntoView: true})
    view.focus()
  },
  lat() { const r = lat.slice(); lat.length = 0; return r },
  async scroll(step, n) {
    const out = []
    const sc = view.scrollDOM
    for (let i = 0; i < n; i++) {
      const t0 = performance.now()
      sc.scrollTop += step === 'page' ? sc.clientHeight : 57
      await frame()
      out.push(performance.now() - t0)
    }
    return out
  },
}
