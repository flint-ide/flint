// The room a peek takes in an editor: a block under the cursor's line keeps the
// text apart, and a frame lies over it, in the scroller but outside the text.
// So the peek scrolls with the code, its inputs are nothing the editor could
// take for its own, and it lives on while its line is scrolled out of sight
// (CodeMirror drops the elements of a widget there, with their focus and scroll
// position).
import { StateEffect, StateField, type EditorState } from '@codemirror/state'
import { foldedRanges } from '@codemirror/language'
import { Decoration, EditorView, ViewPlugin, WidgetType, keymap, type ViewUpdate } from '@codemirror/view'

interface Room {
  /** The end of the line the peek is under. */
  pos: number
  height: number
  close: () => void
}

const setRoom = StateEffect.define<Room | null>()

const room = StateField.define<Room | null>({
  create: () => null,
  update(value, tr) {
    for (const e of tr.effects) if (e.is(setRoom)) return e.value
    if (!value || !tr.docChanged) return value
    return { ...value, pos: tr.newDoc.lineAt(tr.changes.mapPos(value.pos, -1)).to }
  },
  provide: (f) =>
    EditorView.decorations.from(f, (r) =>
      // After everything else that hangs under or behind the line.
      r ? Decoration.set(Decoration.widget({ widget: new Spacer(r.height), block: true, side: 10_000 }).range(r.pos)) : Decoration.none,
    ),
})

class Spacer extends WidgetType {
  constructor(readonly height: number) {
    super()
  }
  eq(other: Spacer) {
    return other.height === this.height
  }
  toDOM() {
    const el = document.createElement('div')
    el.style.height = `${this.height}px`
    return el
  }
  get estimatedHeight() {
    return this.height
  }
}

/** Whether a fold hides the end of the line at pos: there is no place for a peek inside it. */
function folded(state: EditorState, pos: number): boolean {
  let hidden = false
  foldedRanges(state).between(pos, pos, (from, to) => void (hidden ||= from <= pos && pos < to))
  return hidden
}

const frame = ViewPlugin.fromClass(
  class {
    readonly dom = document.createElement('div')
    /** How opening the peek scrolled the editor, for closing it to undo. */
    scrolled = { from: 0, to: 0 }
    readonly follow = () => void (this.dom.style.left = `${this.view.scrollDOM.scrollLeft}px`)
    constructor(readonly view: EditorView) {
      this.dom.className = 'cm-code-peek'
      this.dom.hidden = true
      view.scrollDOM.append(this.dom)
      view.scrollDOM.addEventListener('scroll', this.follow, { passive: true })
      this.place()
    }
    update(u: ViewUpdate) {
      const now = u.state.field(room)
      if (now && folded(u.state, now.pos)) queueMicrotask(now.close)
      else if (u.geometryChanged || now !== u.startState.field(room, false)) this.place()
    }
    place() {
      this.view.requestMeasure({
        key: this,
        read: (view) => {
          const r = view.state.field(room)
          if (!r) return null
          const line = view.lineBlockAt(r.pos)
          const top = view.documentPadding.top + line.bottom - r.height
          return { top, height: r.height, width: view.scrollDOM.clientWidth }
        },
        write: (at) => {
          this.dom.hidden = !at
          if (!at) return
          Object.assign(this.dom.style, { top: `${at.top}px`, height: `${at.height}px`, width: `${at.width}px` })
          this.follow()
        },
      })
    }
    destroy() {
      this.view.scrollDOM.removeEventListener('scroll', this.follow)
      this.dom.remove()
      const now = this.view.state.field(room, false)
      if (now) queueMicrotask(now.close)
    }
  },
)

/** The share of the editor a peek takes, within limits. */
const heightIn = (shown: number): number => Math.round(Math.min(Math.max(shown * 0.45, 170), 420))

/**
 * Makes room under the line of pos and returns the frame to fill. close is called
 * when the peek should go: Esc in the editor, a fold over its line, the editor's end.
 */
export function openFrame(view: EditorView, pos: number, close: () => void): HTMLElement {
  // Added on first use, so an editor nobody peeks in has nothing of this.
  if (view.state.field(room, false) === undefined) {
    const esc = (v: EditorView) => {
      const now = v.state.field(room)
      now?.close()
      return !!now
    }
    view.dispatch({ effects: StateEffect.appendConfig.of([room, frame, keymap.of([{ key: 'Escape', run: esc }])]) })
  }
  // The end of the line as it is shown: a folded function ends at its last line.
  const end = view.lineBlockAt(Math.min(pos, view.state.doc.length)).to
  const box = view.scrollDOM
  // The snapshot: CodeMirror would keep an editor that shows its end there when it grows.
  view.dispatch({ effects: [setRoom.of({ pos: end, height: heightIn(box.clientHeight), close }), view.scrollSnapshot()] })
  // Down to the end of the peek, but no further than to the line it is about.
  view.lineBlockAtHeight(0) // reading by height lays the editor out now, with the scrolling above
  const { top, bottom } = view.lineBlockAt(end)
  const from = box.scrollTop
  box.scrollTop = Math.max(from, Math.min(view.documentPadding.top + bottom - box.clientHeight, top))
  const plugin = view.plugin(frame)!
  plugin.scrolled = { from, to: box.scrollTop }
  return plugin.dom
}

/** Gives the room back. The cursor never moved; the text goes back to where it was too, unless it was scrolled since. */
export function closeFrame(view: EditorView): void {
  if (!view.dom.isConnected || !view.state.field(room, false)) return
  const { from, to } = view.plugin(frame)!.scrolled
  const back = view.scrollDOM.scrollTop === to
  view.dispatch({ effects: [setRoom.of(null), back ? view.scrollSnapshot() : EditorView.scrollIntoView(view.state.selection.main, { y: 'nearest' })] })
  view.lineBlockAtHeight(0)
  if (back) view.scrollDOM.scrollTop = from
}
