// Sticky headers: the first lines of the function and the types around the top of the
// editor stay in view while they are scrolled through (Settings ▸ Editor). Which ones is
// lib/stickyLines.ts; here they are measured with the editor's own measuring and drawn into
// one element that the browser itself keeps in place, so scrolling never waits for it.
import type { EditorState, Extension } from '@codemirror/state'
import { EditorSelection } from '@codemirror/state'
import { EditorView, ViewPlugin, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import { highlightingFor, syntaxTree } from '@codemirror/language'
import { highlightTree } from '@lezer/highlight'
import { useSettings } from '../store/settings'
import { outlineOf, outlineReplaced } from './outlineField'
import { stickyLines, type StickyLine } from './stickyLines'

const MAX_LINES = 4
/** Of the editor's height, at most this part: a low editor keeps its text. */
const MAX_PART = 0.25
const MAX_LENGTH = 400
const NOTHING = { text: '', style: '' }
const TOKEN = /^cm-lsp-token-/

interface Header {
  from: number
  shift: number
  number: number
  text: string
}

interface Measured {
  headers: Header[]
  line: number
  width: number
  scrollLeft: number
  /** Right edge of the line numbers, and where the text begins, from the editor's left edge. */
  numbers: number
  textLeft: number
}

interface Piece {
  text: string
  style: string
}

/** A line's text in pieces of one color each: the grammar's, or the language server's where it has drawn one. */
function pieces(state: EditorState, from: number, text: string): { list: Piece[]; semantic: boolean } {
  const to = from + text.length
  const styles = new Array<string>(text.length).fill('')
  const paint = (a: number, b: number, style: string) => styles.fill(style, Math.max(a, from) - from, Math.max(Math.min(b, to), from) - from)
  highlightTree(syntaxTree(state), { style: (tags) => highlightingFor(state, tags) }, paint, from, to)
  let semantic = false
  for (const set of state.facet(EditorView.decorations)) {
    if (typeof set === 'function') continue
    ;(set as DecorationSet).between(from, to, (a, b, deco) => {
      const style: unknown = deco.spec.class
      if (typeof style !== 'string' || !TOKEN.test(style)) return
      semantic = true
      paint(a, b, style)
    })
  }
  const list: Piece[] = []
  for (let i = 0; i < text.length; i++) {
    const last = list[list.length - 1]
    if (last && last.style === styles[i]) last.text += text[i]
    else list.push({ text: text[i], style: styles[i] })
  }
  return { list, semantic }
}

/**
 * One header's elements. They are made once and then only change their text and classes: an
 * element added to or taken from the page has the browser match the UI kit's `:has()` rules
 * against everything again, which would cost several milliseconds each time a header changes.
 */
class Row {
  readonly dom = document.createElement('div')
  private readonly gutter = document.createElement('span')
  private readonly number = document.createTextNode('')
  private readonly clip = document.createElement('span')
  private readonly line = document.createElement('span')
  private readonly parts: { span: HTMLElement; text: Text }[] = []
  private text = ''
  private semantic = false
  private placed = ''
  from = -1

  constructor(place: number) {
    this.dom.className = 'cm-sticky-line'
    this.dom.style.zIndex = String(MAX_LINES - place) // a line pushed out slides under the one before it
    this.gutter.className = 'cm-sticky-number'
    this.gutter.append(this.number)
    this.clip.className = 'cm-sticky-clip'
    this.line.className = 'cm-line cm-sticky-text'
    this.clip.append(this.line)
    this.dom.append(this.gutter, this.clip)
  }

  private part() {
    const span = document.createElement('span')
    const text = document.createTextNode('')
    span.append(text)
    this.line.append(span)
    return { span, text }
  }

  hide() {
    this.placed = ''
    this.dom.style.display = 'none'
  }

  draw(state: EditorState, h: Header, m: Measured, place: number, recolor: boolean) {
    const same = h.text === this.text
    this.from = h.from
    if (!same || recolor) {
      const { list, semantic } = pieces(state, h.from, h.text)
      // The server's colors are known around the viewport only: a header keeps those it had.
      if (!same || semantic || !this.semantic) {
        for (let i = 0; i < Math.max(list.length, this.parts.length); i++) {
          const { span, text } = (this.parts[i] ??= this.part())
          const piece = list[i] ?? NOTHING
          if (span.className !== piece.style) span.className = piece.style
          if (text.data !== piece.text) text.data = piece.text
        }
        this.semantic = semantic
        this.text = h.text
        this.dom.title = h.text.trim()
      }
    }
    const number = String(h.number)
    if (this.number.data !== number) this.number.data = number
    const placed = [m.line, h.shift, m.numbers, m.textLeft, m.scrollLeft, state.tabSize].join()
    if (placed === this.placed) return // as in most frames of a scroll
    this.placed = placed
    const { style } = this.dom
    style.display = ''
    style.top = `${place * m.line}px`
    style.height = `${m.line}px`
    style.transform = h.shift ? `translateY(${h.shift}px)` : ''
    this.gutter.style.width = `${m.numbers}px`
    this.clip.style.left = `${m.textLeft}px`
    this.line.style.transform = m.scrollLeft ? `translateX(${-m.scrollLeft}px)` : ''
    this.line.style.tabSize = String(state.tabSize)
  }
}

/** The headers there are when the editor's top edge is at a height of the document. */
function headersAt(view: EditorView, top: number): StickyLine[] {
  const outline = outlineOf(view.state)
  const line = view.defaultLineHeight
  const max = Math.min(MAX_LINES, Math.floor((view.scrollDOM.clientHeight * MAX_PART) / line))
  if (!outline.size || max < 1 || top <= 0) return []
  return stickyLines(outline, { top, line, blockAtHeight: (h) => view.lineBlockAtHeight(h), blockAt: (pos) => view.lineBlockAt(pos) }, max)
}

/** Scrolls a line to the top of the text, right under the headers it will have there (Vim's zt). */
export function scrollToTop(view: EditorView, pos: number): void {
  const { top } = view.lineBlockAt(pos)
  let k = 0
  while (isOn() && k < headersAt(view, top - k * view.defaultLineHeight).length) k++
  view.dispatch({ effects: EditorView.scrollIntoView(pos, { y: 'start', yMargin: k * view.defaultLineHeight - (view.plugin(plugin)?.height ?? 0) }) })
}

const isOn = () => useSettings.getState().settings.editor.stickyHeaders

const plugin = ViewPlugin.fromClass(
  class {
    readonly dom = document.createElement('div')
    readonly lines = document.createElement('div')
    rows: Row[] = []
    /** How many of the rows are shown. */
    shown = 0
    /** The height the headers cover now. */
    height = 0
    on = isOn()
    recolor = false
    off: () => void
    measure = { key: this, read: () => this.read(), write: (m: Measured | null) => this.write(m) }
    onScroll = () => this.schedule()

    constructor(readonly view: EditorView) {
      this.dom.className = 'cm-sticky'
      this.lines.className = 'cm-sticky-lines'
      this.dom.setAttribute('aria-hidden', 'true') // a copy of text that is in the document
      this.dom.append(this.lines)
      this.lines.onmousedown = (e) => this.go(e)
      view.scrollDOM.prepend(this.dom)
      view.scrollDOM.addEventListener('scroll', this.onScroll, { passive: true })
      this.off = useSettings.subscribe((s, prev) => {
        if (s.settings.editor === prev.settings.editor) return
        this.on = isOn()
        view.requestMeasure(this.measure)
      })
      this.schedule()
    }

    update(u: ViewUpdate) {
      // A key pressed below the headers changes neither their text nor their place.
      const recolor = outlineReplaced(u) || syntaxTree(u.startState) !== syntaxTree(u.state) || u.transactions.some((tr) => tr.effects.length > 0)
      if (recolor && !u.docChanged) this.recolor = true
      if (u.docChanged || u.viewportChanged || u.geometryChanged || recolor) this.schedule()
    }

    schedule() {
      if (this.shown || (this.on && outlineOf(this.view.state).size)) this.view.requestMeasure(this.measure)
    }

    read(): Measured | null {
      const { view } = this
      const { state, scrollDOM } = view
      const line = view.defaultLineHeight
      const box = scrollDOM.getBoundingClientRect()
      const found = this.on ? headersAt(view, (box.top - view.documentTop) / view.scaleY) : []
      if (!found.length) return null
      const numbers = scrollDOM.querySelector('.cm-lineNumbers')?.getBoundingClientRect().right
      return {
        headers: found.map(({ from, shift }) => {
          const l = state.doc.lineAt(from)
          return { from: l.from, shift, number: l.number, text: l.text.slice(0, MAX_LENGTH) }
        }),
        line,
        width: scrollDOM.clientWidth,
        scrollLeft: scrollDOM.scrollLeft,
        numbers: numbers === undefined ? 0 : numbers - box.left,
        textLeft: scrollDOM.querySelector('.cm-gutters')?.getBoundingClientRect().width ?? 0,
      }
    }

    write(m: Measured | null) {
      const headers = m?.headers ?? []
      headers.forEach((h, k) => {
        if (!this.rows[k]) this.lines.append((this.rows[k] = new Row(k)).dom)
        this.rows[k].draw(this.view.state, h, m!, k, this.recolor)
        this.rows[k].dom.classList.toggle('cm-sticky-last', k === headers.length - 1)
      })
      this.rows.slice(headers.length, this.shown).forEach((row) => row.hide())
      this.shown = headers.length
      const width = m ? `${m.width}px` : ''
      if (m && this.lines.style.width !== width) this.lines.style.width = width
      this.height = m ? headers.length * m.line : 0
      this.recolor = false
    }

    /** A click goes to the line, which comes to stand where its header was. */
    go(e: MouseEvent) {
      if (e.button !== 0) return
      e.preventDefault()
      const k = this.rows.findIndex((r) => r.dom.contains(e.target as Node))
      if (k < 0) return
      const row = this.rows[k]
      const { view } = this
      const line = view.state.doc.lineAt(Math.min(row.from, view.state.doc.length))
      const pos = line.from + /^\s*/.exec(line.text)![0].length
      const yMargin = (k - this.shown) * view.defaultLineHeight // the headers now shown count as covered
      view.dispatch({ selection: EditorSelection.cursor(pos), effects: EditorView.scrollIntoView(pos, { y: 'start', yMargin }) })
      view.focus()
    }

    destroy() {
      this.off()
      this.view.scrollDOM.removeEventListener('scroll', this.onScroll)
      this.dom.remove()
    }
  },
  {
    // The cursor never goes under the headers: scrolling to it leaves room for them.
    provide: (p) =>
      EditorView.coveredMargins.of((view) => {
        const value = view.plugin(p)
        return value?.height ? { top: view.scrollDOM.getBoundingClientRect().top + value.height, elt: value.dom } : null
      }),
  },
)

export const stickyHeaders: Extension = plugin
