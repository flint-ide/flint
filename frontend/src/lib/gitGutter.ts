import { Prec, RangeSet, StateEffect, StateField, type Extension, type Text } from '@codemirror/state'
import { EditorView, GutterMarker, ViewPlugin, gutter, keymap, showTooltip, type ViewUpdate } from '@codemirror/view'
import { Diff, type LineMark } from '../api/backend'
import { isMac } from './platform'
import { blockAtLine, revertChange, splitBaseLines, type ChangeBlock } from './gitRevert'

export type LineChange = 'added' | 'modified' | 'deleted'

/** Sets the HEAD version the gutter compares against (null = no baseline, no markers). */
export const setGitBaseline = StateEffect.define<string | null>()

const baselineField = StateField.define<string | null>({
  create: () => null,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setGitBaseline)) return e.value
    return value
  },
})

const setMarkers = StateEffect.define<RangeSet<GutterMarker>>()

const markersField = StateField.define<RangeSet<GutterMarker>>({
  create: () => RangeSet.empty,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setMarkers)) return e.value
    return tr.docChanged ? value.map(tr.changes) : value
  },
})

class ChangeMarker extends GutterMarker {
  readonly elementClass: string
  constructor(readonly kind: LineChange) {
    super()
    this.elementClass = `cm-git-${kind}`
  }
  eq(other: ChangeMarker) {
    return other.kind === this.kind
  }
}

const MARKERS: Record<LineChange, ChangeMarker> = {
  added: new ChangeMarker('added'),
  modified: new ChangeMarker('modified'),
  deleted: new ChangeMarker('deleted'),
}

/** Turns line marks (computed in Go, sorted by line) into gutter markers for `doc`. */
export function markerSet(doc: Text, marks: LineMark[]): RangeSet<GutterMarker> {
  const ranges = marks
    .filter((m) => m.line >= 1 && m.line <= doc.lines && m.kind in MARKERS)
    .map((m) => MARKERS[m.kind as LineChange].range(doc.line(m.line).from))
  return RangeSet.of(ranges)
}

const DEBOUNCE_MS = 250

/** Recomputes markers off the typing path: on baseline change and shortly after edits. */
const differ = ViewPlugin.fromClass(
  class {
    timer: ReturnType<typeof setTimeout> | undefined
    destroyed = false
    constructor(readonly view: EditorView) {
      this.schedule(0)
    }
    update(u: ViewUpdate) {
      const baselineChanged = u.transactions.some((tr) => tr.effects.some((e) => e.is(setGitBaseline)))
      if (baselineChanged) this.schedule(0)
      else if (u.docChanged) this.schedule(DEBOUNCE_MS)
    }
    schedule(delay: number) {
      clearTimeout(this.timer)
      this.timer = setTimeout(() => void this.compute(), delay)
    }
    async compute() {
      const { state } = this.view
      const base = state.field(baselineField)
      let set = RangeSet.empty as RangeSet<GutterMarker>
      if (base !== null) {
        let marks: LineMark[]
        try {
          marks = await Diff.Marks(base, state.doc.toString())
        } catch {
          return // gutter is best-effort
        }
        // A newer edit or baseline already scheduled another run.
        if (this.destroyed || this.view.state.doc !== state.doc || this.view.state.field(baselineField) !== base) return
        set = markerSet(state.doc, marks ?? [])
      }
      this.view.dispatch({ effects: setMarkers.of(set) })
    }
    destroy() {
      this.destroyed = true
      clearTimeout(this.timer)
    }
  },
)

interface OpenChange {
  /** Start of the marked line the popup hangs from. */
  pos: number
  block: ChangeBlock
  base: string
}

const openChange = StateEffect.define<OpenChange | null>()

// Any edit or new baseline closes the popup, so the block it holds is never stale.
const changeField = StateField.define<OpenChange | null>({
  create: () => null,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(openChange)) return e.value
    return tr.docChanged || tr.effects.some((e) => e.is(setGitBaseline)) ? null : value
  },
  provide: (f) =>
    showTooltip.from(f, (open) =>
      open && {
        pos: open.pos,
        above: false,
        create: (view) => changeTooltip(view, open),
      },
    ),
})

function changeTooltip(view: EditorView, open: OpenChange) {
  const dom = document.createElement('div')
  dom.className = 'cm-git-change'
  const { block } = open
  const old = splitBaseLines(open.base).slice(block.fromA, block.toA)
  const body = dom.appendChild(document.createElement(old.length ? 'pre' : 'div'))
  body.className = 'cm-git-change-old'
  body.textContent = old.length ? old.join('\n') : 'These lines were not in HEAD.'
  let button: HTMLButtonElement | undefined
  if (!view.state.readOnly) {
    button = dom.appendChild(document.createElement('button'))
    button.type = 'button'
    button.textContent = 'Revert Change'
    button.addEventListener('click', () => {
      view.dispatch({ changes: revertChange(view.state.doc, open.base, block, view.state.lineBreak), userEvent: 'revert' })
      view.focus()
    })
  }
  const close = () => view.dispatch({ effects: openChange.of(null) })
  dom.addEventListener('keydown', (e) => {
    if (e.key !== 'Escape') return
    e.preventDefault()
    e.stopPropagation()
    close()
    view.focus()
  })
  // The gutter toggles its own popup, so a click on the bars is left to it.
  const outside = (e: MouseEvent) => {
    const t = e.target as Element | null
    if (!dom.contains(t) && !t?.closest?.('.cm-git-gutter')) close()
  }
  document.addEventListener('mousedown', outside, true)
  return { dom, mount: () => button?.focus({ preventScroll: true }), destroy: () => document.removeEventListener('mousedown', outside, true) }
}

async function toggleChange(view: EditorView, lineFrom: number): Promise<void> {
  const doc = view.state.doc
  const base = view.state.field(baselineField)
  const current = view.state.field(changeField)
  if (current) {
    view.dispatch({ effects: openChange.of(null) })
    if (current.pos === lineFrom) return
  }
  if (base === null) return
  let blocks: ChangeBlock[]
  try {
    blocks = await Diff.Hunks(base, doc.toString())
  } catch {
    return // gutter is best-effort
  }
  // Edited or rebased while Go was working: the blocks no longer fit.
  if (view.state.doc !== doc || view.state.field(baselineField) !== base) return
  const block = blockAtLine(blocks ?? [], doc.lineAt(lineFrom).number - 1, doc.lines)
  if (block) view.dispatch({ effects: openChange.of({ pos: lineFrom, block, base }) })
}

/** Git change markers in a narrow gutter next to the line numbers. */
export function gitGutter(): Extension {
  return [
    baselineField,
    markersField,
    differ,
    changeField,
    Prec.high(keymap.of([{ key: 'Escape', run: (view) => (view.state.field(changeField) ? (view.dispatch({ effects: openChange.of(null) }), true) : false) }])),
    gutter({
      class: 'cm-git-gutter',
      markers: (view) => view.state.field(markersField),
      domEventHandlers: {
        mousedown(view, line, event) {
          // Right click (and Ctrl+click on macOS) is the blame menu's.
          const e = event as MouseEvent
          if (e.button !== 0 || (isMac() && e.ctrlKey)) return false
          // Only a bar opens the popup, not the empty gutter beside unchanged lines.
          if (!view.state.field(markersField).iter(line.from).value) return false
          void toggleChange(view, line.from)
          return true
        },
      },
    }),
  ]
}
