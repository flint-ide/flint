// Records the trail (lib/trail.ts) and goes back along it. A visit is a jump (both the
// function left and the one arrived in: a definition, a usage, a search result, a
// breadcrumb) or an edit that was left standing for a moment. Moving the cursor,
// scrolling and stepping through functions are not visits.
import type { Extension } from '@codemirror/state'
import { EditorView, ViewPlugin, type ViewUpdate } from '@codemirror/view'
import { createStore } from '../lib/store'
import { outlineNow, outlineOf, outlineReplaced } from '../lib/outlineField'
import { JUMP, findPlace, placeAt, type Place } from '../lib/trail'
import { fileTabId, useEditor, viewFor, type FileTab, type Tab } from './editor'

/** How long after the last key an edit counts as a visit. */
const EDITED_MS = 1000

/** The popup (components/editor/TrailModal.tsx). */
export const useTrailPopup = createStore<{ open: boolean }>(() => ({ open: false }))

/** Where the active file's cursor is; null outside a function or in another kind of tab. */
export function currentPlace(): Place | null {
  const { tabs, activeId } = useEditor.getState()
  return placeOf(tabs.find((t) => t.id === activeId))
}

function placeOf(tab: Tab | undefined): Place | null {
  const view = tab?.kind === 'file' ? viewFor(tab.id) : undefined
  return view ? placeAt(view.state, outlineOf(view.state), (tab as FileTab).path, view.state.selection.main.head) : null
}

function visit(place: Place | null): void {
  if (place) useEditor.getState().visit(place)
}

/** The place a file is being opened for, until its outline says where that is by now. */
let wanted: Place | null = null

/** Goes back to a place; in a file that isn't open first by its line, then by the function's name. */
export function goToPlace(place: Place): void {
  const view = viewFor(fileTabId(place.path))
  const pos = view ? findPlace(view.state, outlineNow(view), place) : -1
  const line = view && pos >= 0 ? view.state.doc.lineAt(pos) : null
  const column = line ? pos - line.from : place.column
  useEditor.getState().openFile(place.path, { line: line?.number ?? place.line, from: column, to: column })
  if (!view) wanted = place
}

/** Moves the cursor of the active editor to another place of its file, as a jump. */
export function jumpTo(view: EditorView, pos: number): void {
  visit(currentPlace())
  const at = Math.min(pos, view.state.doc.length)
  view.dispatch({ selection: { anchor: at }, effects: EditorView.scrollIntoView(at, { y: 'center' }), userEvent: JUMP })
  view.focus()
}

/** Follows the jumps between files and inside them; returns the unsubscribe function. */
export function subscribeTrail(): () => void {
  // openFile has just been asked to show a place: the cursor of the tab before is still where the user left it.
  return useEditor.subscribe((s, prev) => {
    if (s.tabs === prev.tabs) return
    const before = new Map(prev.tabs.map((t) => [t.id, t]))
    const jumped = s.tabs.some((t) => {
      if (t.kind !== 'file' || !t.reveal || t.reveal.quiet) return false
      const old = before.get(t.id)
      return old !== t && (old?.kind !== 'file' || old.reveal !== t.reveal)
    })
    if (!jumped) return
    wanted = null // a file that never opened must not redirect a later jump
    visit(placeOf(prev.tabs.find((t) => t.id === prev.activeId)))
  })
}

/** In a file's editor: records where jumps arrive and where the user edits. */
export const trailRecorder = (path: string): Extension => ViewPlugin.define((view) => new Recorder(view, path))

export class Recorder {
  /** Where a jump arrived, until the outline knows what is there. */
  private arrived: number | null = null
  private timer: ReturnType<typeof setTimeout> | undefined

  constructor(
    private readonly view: Pick<EditorView, 'state' | 'dispatch'>,
    private readonly path: string,
  ) {}

  update(u: ViewUpdate) {
    let jumped = false
    for (const tr of u.transactions) {
      if (this.arrived !== null) this.arrived = tr.changes.mapPos(this.arrived)
      if (tr.isUserEvent(JUMP)) {
        jumped = true
        this.arrived = tr.newSelection.main.head
      }
      if (tr.docChanged && (tr.isUserEvent('input') || tr.isUserEvent('delete'))) {
        clearTimeout(this.timer)
        this.timer = setTimeout(() => this.record(this.view.state.selection.main.head), EDITED_MS)
      }
    }
    // Not inside the update: recording, and going on to a wanted place, change other state.
    if (this.arrived !== null && (jumped || outlineReplaced(u))) queueMicrotask(() => this.arrive())
  }

  destroy() {
    clearTimeout(this.timer)
  }

  private arrive() {
    if (this.arrived === null) return
    const { state } = this.view
    const outline = outlineOf(state)
    const known = outline.source !== 'none' && outline.complete
    if (wanted?.path === this.path) {
      const pos = findPlace(state, outline, wanted)
      if (pos < 0 && !known) return
      wanted = null
      // Unless the user has moved on, or it is there already.
      if (pos >= 0 && pos !== this.arrived && state.selection.main.head === this.arrived) {
        this.view.dispatch({ selection: { anchor: pos }, effects: EditorView.scrollIntoView(pos, { y: 'center' }), userEvent: JUMP })
        return
      }
    }
    if (this.record(this.arrived) || known) this.arrived = null
  }

  private record(pos: number): boolean {
    const place = placeAt(this.view.state, outlineOf(this.view.state), this.path, pos)
    visit(place)
    return !!place
  }
}
