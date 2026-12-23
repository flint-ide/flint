// Breakpoints in the editor: a gutter of red marks (click toggles, right click
// edits) that follow edits, and the paused program's current line. The
// breakpoints live in store/debug; this only mirrors them into the view and
// reports edits back.
import { RangeSet, StateEffect, StateField, type EditorState, type Extension, type Text } from '@codemirror/state'
import { Decoration, EditorView, GutterMarker, ViewPlugin, gutter, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import { breakpointKind, describeBreakpoint, sameBreakpoints, sameOptions, type Breakpoint } from './breakpoints'

/** A breakpoint as drawn: with why the running debugger didn't set it, if it didn't. */
export interface ShownBreakpoint extends Breakpoint {
  problem?: string
}

export interface BreakpointHooks {
  breakpoints: (path: string) => ShownBreakpoint[]
  toggle: (path: string, line: number) => void
  /** Right click on a line's gutter. */
  menu: (path: string, line: number, x: number, y: number) => void
  /** Edits moved the file's breakpoints to these lines. */
  moved: (path: string, breakpoints: Breakpoint[]) => void
  /** Line the paused program is at in this file, or null. */
  pausedLine: (path: string) => number | null
  /** Calls back when breakpoints or the paused location change; returns the unsubscribe. */
  subscribe: (listener: () => void) => () => void
}

class BreakpointMarker extends GutterMarker {
  constructor(readonly shown: Omit<ShownBreakpoint, 'line'>) {
    super()
  }
  eq(other: BreakpointMarker) {
    return sameOptions(other.shown, this.shown) && other.shown.problem === this.shown.problem
  }
  toDOM() {
    const el = document.createElement('span')
    el.className = `cm-breakpoint ${breakpointKind(this.shown)}${this.shown.problem ? ' rejected' : ''}`
    el.title = this.shown.problem ? `${describeBreakpoint(this.shown)}\nNot set: ${this.shown.problem}` : describeBreakpoint(this.shown)
    return el
  }
}
const spacer = new BreakpointMarker({})

const setBreakpoints = StateEffect.define<RangeSet<GutterMarker>>()
const breakpointsField = StateField.define<RangeSet<GutterMarker>>({
  create: () => RangeSet.empty,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setBreakpoints)) return e.value
    return tr.docChanged ? value.map(tr.changes) : value
  },
})

const setPaused = StateEffect.define<number | null>()
const pausedLine = Decoration.line({ class: 'cm-debug-line' })
const pausedField = StateField.define<DecorationSet>({
  create: () => Decoration.none,
  update(value, tr) {
    for (const e of tr.effects) {
      if (!e.is(setPaused)) continue
      const n = e.value
      return n && n <= tr.state.doc.lines ? Decoration.set([pausedLine.range(tr.state.doc.line(n).from)]) : Decoration.none
    }
    return tr.docChanged ? value.map(tr.changes) : value
  },
  provide: (f) => EditorView.decorations.from(f),
})

function markersFor(doc: Text, shown: ShownBreakpoint[]): RangeSet<GutterMarker> {
  return RangeSet.of(
    shown.filter((b) => b.line >= 1 && b.line <= doc.lines).map(({ line, ...rest }) => new BreakpointMarker(rest).range(doc.line(line).from)),
    true,
  )
}

/** What the view shows, by its present lines (two marks may have collapsed onto one). */
function shownIn(state: EditorState): ShownBreakpoint[] {
  const shown: ShownBreakpoint[] = []
  state.field(breakpointsField).between(0, state.doc.length, (from, _to, marker) => {
    shown.push({ ...(marker as BreakpointMarker).shown, line: state.doc.lineAt(from).number })
  })
  return shown
}

const sameShown = (a: ShownBreakpoint[], b: ShownBreakpoint[]) => sameBreakpoints(a, b) && a.every((x, i) => x.problem === b[i].problem)

export function breakpointGutter(path: string, hooks: BreakpointHooks): Extension {
  const sync = ViewPlugin.fromClass(
    class {
      unsubscribe: () => void
      paused: number | null = null
      constructor(readonly view: EditorView) {
        this.unsubscribe = hooks.subscribe(() => this.pull())
        queueMicrotask(() => this.pull()) // dispatching from a constructor is not allowed
      }
      update(u: ViewUpdate) {
        if (!u.docChanged) return
        const before = shownIn(u.startState)
        if (before.length === 0) {
          // Nothing shown could have moved — but the file's text may have just
          // loaded into the empty editor, so place the stored breakpoints now.
          queueMicrotask(() => this.pull())
          return
        }
        const after = shownIn(u.state)
        if (!sameBreakpoints(after, before)) hooks.moved(path, after.map(({ problem: _, ...bp }) => bp))
      }
      /** Store → view, when they differ. */
      pull() {
        const want = hooks.breakpoints(path)
        const paused = hooks.pausedLine(path)
        const effects: StateEffect<unknown>[] = []
        if (!sameShown(want, shownIn(this.view.state))) effects.push(setBreakpoints.of(markersFor(this.view.state.doc, want)))
        if (paused !== this.paused) {
          this.paused = paused
          effects.push(setPaused.of(paused))
        }
        if (effects.length) this.view.dispatch({ effects })
      }
      destroy() {
        this.unsubscribe()
      }
    },
  )

  return [
    breakpointsField,
    pausedField,
    sync,
    gutter({
      class: 'cm-breakpoint-gutter',
      markers: (view) => view.state.field(breakpointsField),
      initialSpacer: () => spacer,
      domEventHandlers: {
        mousedown(view, line, event) {
          const e = event as MouseEvent
          if (e.button !== 0 || e.ctrlKey) return false // ⌃-click is a right click on macOS
          hooks.toggle(path, view.state.doc.lineAt(line.from).number)
          return true
        },
        contextmenu(view, line, event) {
          const e = event as MouseEvent
          e.preventDefault() // the editor's own gutter menu (blame) skips handled events
          hooks.menu(path, view.state.doc.lineAt(line.from).number, e.clientX, e.clientY)
          return true
        },
      },
    }),
  ]
}
