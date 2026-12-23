// Two editors of one document (a peek's and the file tab's): what is typed in
// one is applied to the other in the same step, so their texts never differ.
// Each keeps its own cursor, scrolling and folding.
import { Annotation, Transaction, type Extension } from '@codemirror/state'
import { EditorView, ViewPlugin, type ViewUpdate } from '@codemirror/view'

/** The view a change came from, which already has it. */
const from = Annotation.define<EditorView>()
const secondViews = new WeakMap<EditorView, Set<EditorView>>()

/**
 * Not filtered: the change went through the filters of its own editor. No user event: nobody typed in `to`, so it
 * suggests and completes nothing. record: whether undo in `to` takes it back.
 */
function pass(u: ViewUpdate, to: EditorView, record: boolean): void {
  if (!u.docChanged || u.transactions.some((tr) => tr.annotation(from) === to)) return
  to.dispatch({ changes: u.changes, filter: false, annotations: [from.of(u.view), Transaction.addToHistory.of(record)] })
}

/** Part of every file's editor: passes its changes on to its second views. */
export const sharedDocument: Extension = EditorView.updateListener.of((u) => secondViews.get(u.view)?.forEach((view) => pass(u, view, false)))

/** Makes a new view, created with `first`'s document, a second view of it. The first's history has every change, so undo works there after the second is gone. */
export function secondViewOf(first: EditorView): Extension {
  return [
    EditorView.updateListener.of((u) => pass(u, first, true)),
    ViewPlugin.define((view) => {
      const views = secondViews.get(first) ?? new Set()
      secondViews.set(first, views.add(view))
      return { destroy: () => void views.delete(view) }
    }),
  ]
}
