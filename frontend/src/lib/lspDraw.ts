// What the editor draws by itself from a language server's answers (inlay
// hints, semantic colors): one view plugin asks for the lines around the viewport and draws
// the answer. It never holds up typing or scrolling: requests start after a
// pause, only for an editor that is shown, and an answer for a text that has
// changed since is dropped. Between answers what is drawn moves with the text.
import { Prec, StateEffect, StateField, type Extension, type Text } from '@codemirror/state'
import { Decoration, EditorView, ViewPlugin, WidgetType, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import type { lsp } from '../wails/models'
import { useSettings } from '../store/settings'
import type { EditorSettings } from './settings'
import type { LspClient } from './lspClient'
import { fromLsp, linesToAsk, toLsp, tokenRanges } from './lspText'

/** The pause in typing before asking again, and the shortest time between two requests of one scroll. */
const TYPING_MS = 350
const SCROLL_MS = 80

interface Drawing<T> {
  /** The kind Go names in lsp:refresh. */
  kind: string
  /** The editor setting that turns it on. */
  setting: 'inlayHints' | 'semanticHighlighting'
  /** The answer for a range; null when the server has none to give (it is asked again once it says so). */
  load: (range: lsp.Range) => Promise<T | null>
  draw: (doc: Text, answer: T) => DecorationSet
}

/** Asks for one kind of answer and draws it; `flush` sends pending edits first. */
function drawing<T>(client: LspClient, flush: (view: EditorView) => Promise<unknown>, d: Drawing<T>): Extension {
  const set = StateEffect.define<DecorationSet>()
  const field = StateField.define<DecorationSet>({
    create: () => Decoration.none,
    update(value, tr) {
      for (const e of tr.effects) if (e.is(set)) return e.value
      return tr.docChanged ? value.map(tr.changes) : value
    },
    provide: (f) => EditorView.decorations.from(f),
  })
  const isOn = (editor: EditorSettings) => editor[d.setting]

  const plugin = ViewPlugin.fromClass(
    class {
      on = isOn(useSettings.getState().settings.editor)
      /** The drawn range; null when what is drawn (if anything) is out of date. */
      covered: { from: number; to: number } | null = null
      /** The server has nothing to give, so scrolling and typing don't ask it. */
      idle = false
      timer: ReturnType<typeof setTimeout> | undefined
      /** Counts requests, so only the last one's answer is drawn. */
      seq = 0
      off: (() => void)[]
      constructor(readonly view: EditorView) {
        this.off = [
          client.subscribeRefresh?.((kind) => {
            if (kind && kind !== d.kind) return
            this.idle = false
            this.again()
          }) ?? (() => undefined),
          useSettings.subscribe((s) => {
            const on = isOn(s.settings.editor)
            if (on === this.on) return
            this.on = on
            this.idle = false
            if (on) this.again()
            else this.clear()
          }),
        ]
        this.again()
      }
      update(u: ViewUpdate) {
        if (u.docChanged) {
          this.covered = null
          this.ask(TYPING_MS, true)
        } else if ((u.viewportChanged || u.geometryChanged) && !this.isCovered()) {
          this.ask(SCROLL_MS, false)
        } else if (u.focusChanged && u.view.hasFocus) {
          this.again() // another file may have changed what is right here
        }
      }
      isCovered(): boolean {
        const { from, to } = this.view.viewport
        return !!this.covered && this.covered.from <= from && this.covered.to >= to
      }
      again() {
        this.covered = null
        this.ask(SCROLL_MS, false)
      }
      ask(delay: number, restart: boolean) {
        if (!this.on || this.idle) return
        if (this.timer !== undefined && !restart) return
        clearTimeout(this.timer)
        this.timer = setTimeout(() => {
          this.timer = undefined
          void this.load()
        }, delay)
      }
      async load() {
        const { view } = this
        // A hidden tab asks when it is shown (a geometry change).
        if (!this.on || this.isCovered() || !view.dom.offsetParent) return
        const seq = ++this.seq
        const doc = view.state.doc
        const range = linesToAsk(doc, view.viewport)
        let answer: T | null
        try {
          await flush(view)
          answer = await d.load({ start: toLsp(doc, range.from), end: toLsp(doc, range.to) })
        } catch {
          // Not ready, or it failed: what is drawn stays, and the next edit or refresh asks again.
          if (seq === this.seq && view.state.doc === doc) this.covered = range
          return
        }
        if (seq !== this.seq || view.state.doc !== doc || !this.on) return
        this.covered = range
        this.idle = answer === null
        this.show(answer === null ? Decoration.none : d.draw(doc, answer))
      }
      clear() {
        this.seq++
        clearTimeout(this.timer)
        this.timer = undefined
        this.show(Decoration.none)
      }
      show(value: DecorationSet) {
        if (value.size || this.view.state.field(field).size) this.view.dispatch({ effects: set.of(value) })
      }
      destroy() {
        this.seq++
        clearTimeout(this.timer)
        this.off.forEach((fn) => fn())
      }
    },
  )
  return [field, plugin]
}

class HintWidget extends WidgetType {
  constructor(
    readonly hint: lsp.InlayHint,
    readonly tooltip: (id: number) => Promise<string>,
  ) {
    super()
  }
  eq(other: HintWidget) {
    const a = this.hint
    const b = other.hint
    return a.id === b.id && this.sameLook(b)
  }
  sameLook(b: lsp.InlayHint) {
    const a = this.hint
    return a.label === b.label && a.tooltip === b.tooltip && a.padLeft === b.padLeft && a.padRight === b.padRight
  }
  toDOM() {
    const { label, padLeft, padRight } = this.hint
    const el = document.createElement('span')
    el.className = `cm-lsp-inlay${padLeft ? ' pad-left' : ''}${padRight ? ' pad-right' : ''}`
    el.textContent = label
    this.attach(el)
    el.onmouseenter = () => {
      const id = Number(el.dataset.hint)
      if (!id) return
      el.dataset.hint = '' // asked once
      void this.tooltip(id).then((text) => (el.title = plainText(text)), () => undefined)
    }
    return el
  }
  /** Each answer numbers its hints anew: the same hint keeps its element. */
  updateDOM(dom: HTMLElement, _view: EditorView, from: WidgetType) {
    if (!(from instanceof HintWidget) || !from.sameLook(this.hint)) return false
    this.attach(dom)
    return true
  }
  attach(el: HTMLElement) {
    el.dataset.hint = this.hint.id ? String(this.hint.id) : ''
    el.title = plainText(this.hint.tooltip)
  }
}

const plainText = (markdown: string) => markdown.replace(/```[a-z]*\n?/g, '').trim()

function drawHints(doc: Text, hints: readonly lsp.InlayHint[], tooltip: (id: number) => Promise<string>): DecorationSet {
  // A hint about the text after it (a parameter's name) stays in front of what is typed there; one
  // about the text before it (a type) stays behind.
  return Decoration.set(
    hints.map((h) => Decoration.widget({ widget: new HintWidget(h, tooltip), side: h.padLeft ? 1 : -1 }).range(fromLsp(doc, h.position))),
    true,
  )
}

const TOKEN_MARKS = new Map<string, Decoration>()

/** The mark of a syntax color (Go: tokenStyles). */
function tokenMark(style: string): Decoration {
  let mark = TOKEN_MARKS.get(style)
  if (!mark) TOKEN_MARKS.set(style, (mark = Decoration.mark({ class: `cm-lsp-token-${style}` })))
  return mark
}

function drawTokens(doc: Text, { styles, data }: lsp.SemanticTokens): DecorationSet {
  return Decoration.set(
    tokenRanges(doc, data ?? []).map((t) => tokenMark(styles![t.style]).range(t.from, t.to)),
    true,
  )
}

/** Everything the client's server can draw by itself; nothing for a client that lacks the requests. */
export function lspDrawings(client: LspClient, flush: (view: EditorView) => Promise<unknown>): Extension {
  const { inlayHints, inlayHintTooltip, semanticTokens } = client
  return [
    inlayHints
      ? drawing(client, flush, {
          kind: 'inlayHint',
          setting: 'inlayHints',
          load: inlayHints,
          draw: (doc, hints) => drawHints(doc, hints, inlayHintTooltip ?? (async () => '')),
        })
      : [],
    semanticTokens
      ? // Marks of the highest precedence are innermost, so their color wins over the grammar's.
        Prec.highest(drawing(client, flush, { kind: 'semanticTokens', setting: 'semanticHighlighting', load: semanticTokens, draw: drawTokens }))
      : [],
  ]
}
