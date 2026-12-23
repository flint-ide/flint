// The outline (lib/outline.ts) of the file in an editor, kept in the editor's state:
// from its language server when that answers, else from its syntax tree. Neither source
// is asked while the user types: the outline moves with the text and is renewed after a
// pause, only in an editor that is shown.
import { StateEffect, StateField, type EditorState, type Extension } from '@codemirror/state'
import { EditorView, ViewPlugin, type ViewUpdate } from '@codemirror/view'
import { ensureSyntaxTree, language, syntaxTree } from '@codemirror/language'
import type { lsp } from '../wails/models'
import { Outline, buildOutline, serverSymbols } from './outline'
import { isOutlined, treeSymbols } from './outlineTree'

/** The pause in typing before a source is read again. */
const TYPING_MS = 700
const SHOWN_MS = 50
// A long file's syntax tree is complete only near the viewport. The rest is parsed in short
// slices, and only when no server has answered by then: a complete tree makes the grammar
// do slightly more for every key in a file of 10,000 lines.
const REST_AFTER_MS = 1500
const REST_SLICE_MS = 8
const REST_PAUSE_MS = 24
/** A command (Next Function) that needs the whole tree now may wait this long for it. */
const NOW_MS = 150

/** Replaces the outline of an editor. */
export const setOutline = StateEffect.define<Outline>()

export const outlineField = StateField.define<Outline>({
  create: () => Outline.empty,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setOutline)) return e.value
    return tr.docChanged ? value.edited(tr.changes.desc) : value
  },
})

/** The outline of an editor as it is known now; empty for one that keeps none. */
export const outlineOf = (state: EditorState): Outline => state.field(outlineField, false) ?? Outline.empty

/** Whether an update replaced the outline (and did not just move it). */
export const outlineReplaced = (u: ViewUpdate): boolean => u.transactions.some((tr) => tr.effects.some((e) => e.is(setOutline)))

const grammar = (state: EditorState): string => state.facet(language)?.name ?? ''

function fromTree(state: EditorState, tree = syntaxTree(state)): Outline {
  const items = buildOutline(state.doc, treeSymbols(state.doc, tree, grammar(state)))
  return new Outline(items, 'tree', tree.length >= state.doc.length)
}

/** The outline for a command, reading a tree that is not finished yet as far as a short wait allows. */
export function outlineNow(view: EditorView): Outline {
  const known = outlineOf(view.state)
  if (known.source === 'server' || (known.source === 'tree' && known.complete) || !isOutlined(grammar(view.state))) return known
  const tree = ensureSyntaxTree(view.state, view.state.doc.length, NOW_MS)
  return tree ? fromTree(view.state, tree) : known.size ? known : fromTree(view.state)
}

/** Runs `read` after a delay, a later call replacing an earlier one; for a hidden editor once it is shown. */
class Reader {
  private timer: ReturnType<typeof setTimeout> | undefined
  private due = false

  constructor(
    private readonly view: EditorView,
    private readonly read: () => void,
  ) {}

  in(ms: number) {
    clearTimeout(this.timer)
    this.timer = setTimeout(() => {
      this.due = !this.view.dom.offsetParent
      if (!this.due) this.read()
    }, ms)
  }

  shown() {
    if (this.due && this.view.dom.offsetParent) this.in(SHOWN_MS)
  }

  stop() {
    clearTimeout(this.timer)
  }
}

/** Reads the syntax tree while no server has answered. */
const treeSource = ViewPlugin.fromClass(
  class {
    reader: Reader
    opened = Date.now()
    constructor(readonly view: EditorView) {
      this.reader = new Reader(view, () => this.read())
      this.reader.in(0)
    }
    update(u: ViewUpdate) {
      const { source, complete } = outlineOf(u.state)
      if (source === 'server') return this.reader.stop()
      if (u.docChanged) this.reader.in(TYPING_MS)
      else if (u.startState.facet(language) !== u.state.facet(language) || (source === 'none' && outlineOf(u.startState).source === 'server')) this.reader.in(0)
      else if (!complete && u.viewportChanged) this.reader.in(REST_PAUSE_MS) // the grammar follows the viewport
      else if (u.geometryChanged) this.reader.shown()
    }
    read() {
      const { state } = this.view
      if (!isOutlined(grammar(state))) return
      const rest = Date.now() - this.opened >= REST_AFTER_MS
      const tree = rest ? ensureSyntaxTree(state, state.doc.length, REST_SLICE_MS) : syntaxTree(state)
      if (!tree) return this.reader.in(REST_PAUSE_MS)
      const found = fromTree(state, tree)
      this.view.dispatch({ effects: setOutline.of(found) })
      if (!found.complete) this.reader.in(REST_AFTER_MS)
    }
    destroy() {
      this.reader.stop()
    }
  },
)

/** Keeps the outline of an editor; a language server adds its own with serverOutline. */
export const outlineExtension: Extension = [outlineField, treeSource]

export interface OutlineServer {
  /** The document's symbols; null when the server has none to give. */
  symbols: () => Promise<lsp.Symbol[] | null>
  /** Hears that the server (re)started: kind ''. */
  subscribe?: (fn: (kind: string) => void) => () => void
}

/** Asks a language server; `flush` sends it pending edits first. */
export function serverOutline(server: OutlineServer, flush: (view: EditorView) => Promise<unknown>): Extension {
  return ViewPlugin.fromClass(
    class {
      reader: Reader
      off: (() => void) | undefined
      /** The server has none, so typing doesn't ask it. */
      idle = false
      /** Counts questions, so only the last one's answer counts. */
      seq = 0
      constructor(readonly view: EditorView) {
        this.reader = new Reader(view, () => void this.ask())
        this.off = server.subscribe?.((kind) => {
          if (kind) return
          this.idle = false
          this.reader.in(SHOWN_MS)
        })
        this.reader.in(SHOWN_MS)
      }
      update(u: ViewUpdate) {
        if (u.docChanged && !this.idle) this.reader.in(TYPING_MS)
        else if (u.geometryChanged) this.reader.shown()
      }
      async ask() {
        const { view } = this
        const seq = ++this.seq
        const { doc } = view.state
        let symbols: lsp.Symbol[] | null
        try {
          await flush(view)
          symbols = await server.symbols()
        } catch {
          return // the next edit or a restart asks again
        }
        if (seq !== this.seq || view.state.doc !== doc) return // an edit has already asked again
        this.idle = symbols === null
        if (symbols?.length) view.dispatch({ effects: setOutline.of(new Outline(buildOutline(doc, serverSymbols(doc, symbols)), 'server')) })
        else if (outlineOf(view.state).source === 'server') view.dispatch({ effects: setOutline.of(Outline.empty) })
      }
      destroy() {
        this.seq++
        this.reader.stop()
        this.off?.()
        // No server any more (its settings changed): the syntax tree takes over.
        const { view } = this
        setTimeout(() => view.dom.isConnected && outlineOf(view.state).source === 'server' && view.dispatch({ effects: setOutline.of(Outline.empty) }))
      }
    },
  )
}

/** Moves the cursor to the name of the next (1) or previous (-1) function; the text scrolls only when it must. */
export function stepFunction(view: EditorView, step: 1 | -1): void {
  const outline = outlineNow(view)
  const i = outline.nextFunction(view.state.selection.main.head, step)
  if (i < 0) return
  const pos = outline.at(i).nameFrom
  const { top, height } = view.scrollDOM.getBoundingClientRect()
  const at = view.lineBlockAt(pos).top + view.documentTop - top
  const visible = at > height * 0.15 && at < height * 0.65
  view.dispatch({
    selection: { anchor: pos },
    effects: visible ? [] : EditorView.scrollIntoView(pos, { y: 'start', yMargin: view.defaultLineHeight * 4 }),
    userEvent: 'select',
  })
}
