// Follows the cursor of one editor for its breadcrumbs: a moment after it stops, and
// telling the component only when what it shows has changed.
import type { Extension } from '@codemirror/state'
import { ViewPlugin, type EditorView, type ViewUpdate } from '@codemirror/view'
import { crumbsAt, type Crumb } from './outline'
import { outlineOf, outlineReplaced } from './outlineField'

const SETTLE_MS = 80

export interface CrumbTracker {
  /** Goes into the editor's extensions, beside outlineExtension. */
  extension: Extension
  view: () => EditorView | null
  crumbs: () => readonly Crumb[]
  /** Follows the cursor as long as someone listens. */
  subscribe: (fn: () => void) => () => void
}

const NONE: readonly Crumb[] = []

export function crumbTracker(): CrumbTracker {
  let view: EditorView | null = null
  let crumbs = NONE
  let timer: ReturnType<typeof setTimeout> | undefined
  const listeners = new Set<() => void>()

  const look = () => {
    const next = view ? crumbsAt(outlineOf(view.state), view.state.selection.main.head) : NONE
    if (next.length === crumbs.length && next.every((c, i) => c.label === crumbs[i].label && c.index === crumbs[i].index)) return
    crumbs = next
    listeners.forEach((fn) => fn())
  }
  const soon = () => {
    if (!listeners.size) return
    clearTimeout(timer)
    timer = setTimeout(look, SETTLE_MS)
  }

  const extension = ViewPlugin.fromClass(
    class {
      constructor(v: EditorView) {
        view = v
        soon()
      }
      update(u: ViewUpdate) {
        if (u.selectionSet || u.docChanged || outlineReplaced(u)) soon()
      }
      destroy() {
        clearTimeout(timer)
        view = null
      }
    },
  )
  return {
    extension,
    view: () => view,
    crumbs: () => crumbs,
    subscribe: (fn) => {
      listeners.add(fn)
      soon()
      return () => listeners.delete(fn)
    },
  }
}
