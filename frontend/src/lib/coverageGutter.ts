// Coverage bars next to the line numbers: which lines the last test run
// with coverage ran. Go maps the lines to the text in the editor (CoverageAPI.Marks),
// so an edited line loses its bar until the tests run again.
import { RangeSet, StateEffect, StateField, type Extension, type Text } from '@codemirror/state'
import { EditorView, GutterMarker, ViewPlugin, gutter, type ViewUpdate } from '@codemirror/view'
import * as CoverageAPI from '../../bindings/flint/coverageapi'
import { useCoverage } from '../store/coverage'
import { coverageLang, type CoverageMark, type CoverageStatus } from './coverage'

const TITLES: Record<CoverageStatus, string> = {
  covered: 'Run by the tests',
  uncovered: 'Not run by the tests',
  partial: 'Only partly run by the tests',
}

class CoverageMarker extends GutterMarker {
  constructor(readonly status: CoverageStatus) {
    super()
  }
  eq(other: CoverageMarker) {
    return other.status === this.status
  }
  toDOM() {
    const el = document.createElement('span')
    el.className = `cm-coverage ${this.status}`
    el.title = TITLES[this.status]
    return el
  }
}

const MARKERS: Record<CoverageStatus, CoverageMarker> = {
  covered: new CoverageMarker('covered'),
  uncovered: new CoverageMarker('uncovered'),
  partial: new CoverageMarker('partial'),
}

const setMarkers = StateEffect.define<RangeSet<GutterMarker>>()

const markersField = StateField.define<RangeSet<GutterMarker>>({
  create: () => RangeSet.empty,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setMarkers)) return e.value
    return tr.docChanged ? value.map(tr.changes) : value
  },
})

/** Line marks (sorted by line) as gutter markers for doc. */
export function coverageMarkers(doc: Text, marks: readonly CoverageMark[]): RangeSet<GutterMarker> {
  return RangeSet.of(marks.filter((m) => m.line >= 1 && m.line <= doc.lines && m.status in MARKERS).map((m) => MARKERS[m.status].range(doc.line(m.line).from)))
}

const DEBOUNCE_MS = 300

/** Coverage bars for a file in a language with coverage; [] for others. onMarks hears the lines each time they are drawn. */
export function coverageGutter(path: string, onMarks?: (marks: CoverageMark[]) => void): Extension {
  if (!coverageLang(path)) return []
  const loader = ViewPlugin.fromClass(
    class {
      timer: ReturnType<typeof setTimeout> | undefined
      destroyed = false
      unsubscribe: () => void
      constructor(readonly view: EditorView) {
        this.unsubscribe = useCoverage.subscribe(() => this.schedule(0))
        if (useCoverage.getState().summary) this.schedule(0)
      }
      update(u: ViewUpdate) {
        if (u.docChanged && useCoverage.getState().summary) this.schedule(DEBOUNCE_MS)
      }
      schedule(delay: number) {
        clearTimeout(this.timer)
        this.timer = setTimeout(() => void this.load(), delay)
      }
      async load() {
        const doc = this.view.state.doc
        const summary = useCoverage.getState().summary
        let marks: CoverageMark[] = []
        try {
          if (summary) marks = ((await CoverageAPI.Marks(path, doc.toString())) ?? []) as CoverageMark[]
        } catch {
          return // gutter is best-effort
        }
        // A newer edit or run already scheduled another load.
        if (this.destroyed || this.view.state.doc !== doc || useCoverage.getState().summary !== summary) return
        this.view.dispatch({ effects: setMarkers.of(coverageMarkers(doc, marks)) })
        onMarks?.(marks)
      }
      destroy() {
        this.destroyed = true
        clearTimeout(this.timer)
        this.unsubscribe()
      }
    },
  )
  return [markersField, loader, gutter({ class: 'cm-coverage-gutter', markers: (view) => view.state.field(markersField) })]
}
