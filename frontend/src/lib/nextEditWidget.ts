// Next-edit predictions in CodeMirror. After an edit and a pause the lines
// around the cursor and the recent edits go to Go, which asks the model; its
// answer becomes a few small edits, shown one at a time as an inline diff.
// Tab goes to the edit when it is away from the cursor or out of view, then
// takes it; Esc, moving the cursor or typing something else dismisses it.
import { completionStatus, hasNextSnippetField, hasPrevSnippetField } from '@codemirror/autocomplete'
import { isolateHistory } from '@codemirror/commands'
import { Annotation, EditorSelection, Prec, StateEffect, StateField, Transaction, type EditorState, type Extension, type Range } from '@codemirror/state'
import { Decoration, EditorView, ViewPlugin, WidgetType, keymap, type DecorationSet, type ViewUpdate } from '@codemirror/view'
import { formatKeys } from './commands'
import type { EditHistory, RecentEdit } from './editHistory'
import type { Cancellable } from './inlineEditWidget'
import { advanceEdit, distance, nearestEdit, predictedEdits, predictionWindow, shouldPredict, type NextEdit, type PredictionWindow } from './nextEdit'

export interface NextEditConfig {
  path: string
  /** Read on every edit, so a settings change applies right away. */
  options: () => { enabled: boolean; debounceMs: number }
  /** The recent edits, shared by all editors: the next edit is often in another file. */
  history: EditHistory
  predict: (editor: string, w: PredictionWindow, edits: RecentEdit[]) => Cancellable<string>
  /** Whether something else has the keys: a ghost-text suggestion, a Vim mode without typing. */
  busy: (view: EditorView) => boolean
  onSuccess: () => void
  onError: (err: unknown) => void
}

interface Shown {
  edits: NextEdit[]
  /** The edit that is shown. */
  current: number
  /** Kept, but not shown while the completion list or a snippet has the keys. */
  hidden: boolean
}

/** Shows these edits, the nearest one first (null: none). */
export const setShown = StateEffect.define<NextEdit[] | null>()
/** The cursor went to the edit, so moving it does not dismiss it. */
const jumped = Annotation.define<boolean>()

const show = (state: EditorState, edits: NextEdit[]): Shown | null =>
  edits.length ? { edits, current: nearestEdit(state.doc, edits, state.selection.main.head), hidden: keysTaken(state) } : null

const keysTaken = (state: EditorState) => completionStatus(state) === 'active' || hasNextSnippetField(state) || hasPrevSnippetField(state)

export const shownField = StateField.define<Shown | null>({
  create: () => null,
  update(s, tr) {
    for (const e of tr.effects) if (e.is(setShown)) return e.value && show(tr.state, e.value)
    if (!s) return null
    if (tr.docChanged) return typedAlong(s, tr)
    if (tr.selection && !tr.annotation(jumped)) return null
    const hidden = keysTaken(tr.state)
    return hidden === s.hidden ? s : { ...s, hidden }
  },
})

/** Typing what the shown edit inserts keeps the rest of it. */
function typedAlong(s: Shown, tr: Transaction): Shown | null {
  const typed: { pos: number; text: string }[] = []
  tr.changes.iterChanges((from, to, _fromB, _toB, inserted) => typed.push({ pos: from, text: from === to ? inserted.toString() : '' }))
  if (typed.length !== 1 || !tr.isUserEvent('input.type')) return null
  const rest = advanceEdit(s.edits[s.current], typed[0].pos, typed[0].text)
  if (!rest) return null
  const edits = s.edits.map((e, i) => (i === s.current ? rest : mapEdit(e, tr.changes)))
  return { edits, current: s.current, hidden: keysTaken(tr.state) }
}

const mapEdit = (e: NextEdit, changes: Transaction['changes']): NextEdit => ({
  ...e,
  changes: e.changes.map((c) => ({ ...c, from: changes.mapPos(c.from, 1), to: changes.mapPos(c.to, 1) })),
})

const removed = Decoration.mark({ class: 'cm-next-edit-removed' })

function decorationsFor(state: EditorState): DecorationSet {
  const s = state.field(shownField)
  if (!s || s.hidden) return Decoration.none
  const edit = s.edits[s.current]
  const ranges: Range<Decoration>[] = []
  for (const c of edit.changes) {
    if (c.to > c.from) ranges.push(removed.range(c.from, c.to))
    if (c.insert) ranges.push(Decoration.widget({ widget: new InsertedWidget(c.insert, edit.block), block: edit.block, side: 1 }).range(c.to))
  }
  const head = state.selection.main.head
  if (distance(state.doc, edit, head) > 1) {
    const hint = new HintWidget(`${formatKeys('Tab')} to line ${state.doc.lineAt(edit.changes[0].from).number}`)
    ranges.push(Decoration.widget({ widget: hint, side: 2 }).range(state.doc.lineAt(head).to))
  }
  return Decoration.set(ranges, true)
}

class InsertedWidget extends WidgetType {
  constructor(
    readonly text: string,
    readonly block: boolean,
  ) {
    super()
  }
  eq(other: InsertedWidget): boolean {
    return other.text === this.text && other.block === this.block
  }
  toDOM(): HTMLElement {
    const el = document.createElement(this.block ? 'div' : 'span')
    el.className = this.block ? 'cm-next-edit-block' : 'cm-next-edit-inserted'
    el.textContent = this.text
    el.setAttribute('aria-hidden', 'true') // read out once by announce
    return el
  }
}

/** Where Tab goes, after the cursor's line. */
class HintWidget extends WidgetType {
  constructor(readonly text: string) {
    super()
  }
  eq(other: HintWidget): boolean {
    return other.text === this.text
  }
  toDOM(): HTMLElement {
    const el = document.createElement('span')
    el.className = 'cm-next-edit-hint'
    el.textContent = this.text
    el.setAttribute('aria-hidden', 'true')
    return el
  }
}

let editorSeq = 0

class Controller {
  private readonly id = `editor-${++editorSeq}`
  private timer: ReturnType<typeof setTimeout> | undefined
  private inflight: Cancellable<string> | null = null

  constructor(
    private readonly view: EditorView,
    private readonly config: NextEditConfig,
  ) {}

  update(u: ViewUpdate): void {
    if (!u.docChanged && !u.selectionSet) return
    this.stop()
    const opts = this.config.options()
    if (!opts.enabled || !u.docChanged) return
    let userEvent: string | undefined
    for (const tr of u.transactions) {
      if (!tr.docChanged) continue
      userEvent = tr.annotation(Transaction.userEvent)
      // What an agent or another program wrote is not the person's edit.
      if (userEvent !== 'external') this.config.history.record(this.config.path, tr.startState.doc, tr.newDoc, tr.changes)
    }
    if (u.state.field(shownField) || u.state.readOnly || !shouldPredict(u.state.selection.ranges, userEvent)) return
    this.timer = setTimeout(() => this.request(), opts.debounceMs)
  }

  private request(): void {
    this.timer = undefined
    const { view, config } = this
    const { doc, selection } = view.state
    if (!config.options().enabled || !view.hasFocus || config.busy(view)) return
    const w = predictionWindow(doc, selection.main.head)
    if (!w) return
    const call = config.predict(this.id, w, config.history.edits())
    this.inflight = call
    call.then(
      (answer) => {
        if (this.inflight !== call) return
        this.inflight = null
        config.onSuccess()
        const now = view.state
        if (now.doc !== doc || !now.selection.eq(selection) || config.busy(view)) return
        const edits = answer ? predictedEdits(doc, w, answer, config.history.before(config.path)) : []
        if (edits.length) view.dispatch({ effects: [setShown.of(edits), ...announce(show(now, edits))] })
      },
      (err) => {
        if (this.inflight !== call) return // superseded or cancelled
        this.inflight = null
        config.onError(err)
      },
    )

    function announce(s: Shown | null) {
      if (!s || s.hidden) return []
      const line = doc.lineAt(s.edits[s.current].changes[0].from).number
      return [EditorView.announce.of(`Predicted edit on line ${line}. Tab takes it, Escape dismisses it.`)]
    }
  }

  /** Drops the pending timer and the request in flight. */
  private stop(): void {
    clearTimeout(this.timer)
    this.timer = undefined
    const call = this.inflight
    this.inflight = null
    call?.cancel()
  }

  destroy(): void {
    this.stop()
  }
}

/** Tab: goes to the shown edit when it is away or out of view, otherwise takes it. */
export function goOrTake(view: EditorView): boolean {
  const s = view.state.field(shownField, false)
  if (!s || s.hidden) return false
  const edit = s.edits[s.current]
  const { from } = edit.changes[0]
  if (distance(view.state.doc, edit, view.state.selection.main.head) > 1 || !inView(view, from)) {
    view.dispatch({
      selection: EditorSelection.cursor(from),
      effects: EditorView.scrollIntoView(from, { y: 'nearest', yMargin: 60 }),
      annotations: jumped.of(true),
    })
    return true
  }
  const changes = view.state.changes(edit.changes.map((c) => ({ ...c, insert: c.insert.split('\n').join(view.state.lineBreak) })))
  const rest = s.edits.filter((e) => e !== edit).map((e) => mapEdit(e, changes))
  view.dispatch({
    changes,
    selection: EditorSelection.cursor(changes.mapPos(edit.changes[edit.changes.length - 1].to, 1)),
    effects: setShown.of(rest.length ? rest : null),
    annotations: isolateHistory.of('full'), // one undo takes back one edit
    userEvent: 'input.complete',
    scrollIntoView: true,
  })
  return true
}

function inView(view: EditorView, pos: number): boolean {
  const at = view.coordsAtPos(pos)
  const box = view.scrollDOM.getBoundingClientRect()
  return !!at && at.top >= box.top && at.bottom <= box.bottom
}

/** Hides the shown prediction (Esc, bound in store/editorAi.ts); false when none is shown. */
export function dismissNextEdit(view: EditorView): boolean {
  const s = view.state.field(shownField, false)
  if (!s || s.hidden) return false
  view.dispatch({ effects: setShown.of(null) })
  return true
}

/** Whether there is a prediction, shown or waiting for the completion list to close. */
export const hasNextEdit = (view: EditorView): boolean => !!view.state.field(shownField, false)

/** Next-edit predictions for one file editor. */
export function nextEdit(config: NextEditConfig): Extension {
  return [
    shownField,
    EditorView.decorations.compute([shownField, 'selection'], decorationsFor),
    ViewPlugin.define((view) => new Controller(view, config)),
    Prec.highest(keymap.of([{ key: 'Tab', run: goOrTake }])),
    EditorView.baseTheme({
      '.cm-next-edit-removed': { backgroundColor: 'var(--diff-del-bg)', textDecoration: 'line-through', textDecorationColor: 'var(--danger)' },
      '.cm-next-edit-inserted, .cm-next-edit-block': { backgroundColor: 'var(--diff-ins-bg)', whiteSpace: 'pre', pointerEvents: 'none' },
      '.cm-next-edit-block': { padding: '0 2px 0 6px' },
      '.cm-next-edit-hint': { color: 'var(--fg-faint)', paddingLeft: '2em', fontFamily: 'var(--font-ui)', fontSize: '11px', pointerEvents: 'none', userSelect: 'none' },
    }),
  ]
}
