// AI in the file editor: Edit with Agent (⌘I, the default agent rewrites the
// selection), inline suggestions from a code model (settings: completions) and
// next-edit predictions (settings: predictions). Wires lib/inlineEditWidget.ts,
// lib/inlineCompletion.ts and lib/nextEditWidget.ts to Go and keeps the status
// the status bar shows.
import { Prec, type Extension } from '@codemirror/state'
import { keymap, type EditorView } from '@codemirror/view'
import * as Agent from '../../bindings/flint/agentapi'
import * as Completions from '../../bindings/flint/completionsapi'
import { EditRequest } from '../../bindings/flint/internal/agent/models'
import { PredictRequest, Request as CompletionRequest } from '../../bindings/flint/internal/completions/models'
import { errorMessage } from '../api/backend'
import { createStore } from '../lib/store'
import { closeInlineEdit, inlineEdit, openInlineEdit } from '../lib/inlineEditWidget'
import { dismissSuggestion, hasSuggestion, inlineCompletion } from '../lib/inlineCompletion'
import { dismissNextEdit, hasNextEdit, nextEdit } from '../lib/nextEditWidget'
import { EditHistory } from '../lib/editHistory'
import { escapeKey } from '../lib/editorAiKeys'
import { useEditor, viewFor } from './editor'
import { useSettings } from './settings'
import { useVimStatus } from './vimStatus'
import { useWorkspace } from './workspace'

/** The last request's error of each ('' after a success): shown in the status bar, never as a toast. */
interface EditorAiStatus {
  completions: string
  predictions: string
}

export const useEditorAiStatus = createStore<EditorAiStatus>(() => ({ completions: '', predictions: '' }))

const setError = (what: keyof EditorAiStatus, error: string) => {
  if (useEditorAiStatus.getState()[what] !== error) useEditorAiStatus.setState({ [what]: error })
}

/** What a request of `what` reports back; an error after it was turned off is not worth showing. */
const reportTo = (what: keyof EditorAiStatus) => ({
  onSuccess: () => setError(what, ''),
  onError: (err: unknown) => {
    if (useSettings.getState().settings[what].enabled) setError(what, firstLine(err))
  },
})

// The recent edits predictions are made from: in memory only, of this workspace only.
const recentEdits = new EditHistory()

const vimOn = () => useSettings.getState().settings.editor.vimMode

// Errors keep their first line: Go's messages are short already.
const firstLine = (err: unknown) => errorMessage(err).split('\n')[0]

/** The AI extensions of the editor of the file at path. */
export function editorAi(path: string): Extension {
  return [
    inlineEdit({
      path,
      contextLines: () => useSettings.getState().settings.inlineEdit.contextLines,
      run: (req) => Agent.InlineEdit(EditRequest.createFrom(req)),
      errorText: firstLine,
    }),
    inlineCompletion({
      options: () => useSettings.getState().settings.completions,
      complete: (editor, prefix, suffix) => Completions.Complete(editor, CompletionRequest.createFrom({ path, prefix, suffix })),
      busy: hasNextEdit,
      ...reportTo('completions'),
    }),
    nextEdit({
      path,
      options: () => useSettings.getState().settings.predictions,
      history: recentEdits,
      predict: (editor, { before, head, tail, after }, edits) =>
        Completions.Predict(editor, PredictRequest.createFrom({ path, before, head, tail, after, edits })),
      // In Vim's other modes Tab and typing are commands.
      busy: (view) => hasSuggestion(view) || (vimOn() && useVimStatus.getState().mode !== 'INSERT'),
      ...reportTo('predictions'),
    }),
    Prec.highest(keymap.of([{ key: 'Escape', run: escapeKey(dismissSuggestion, dismissPrediction, closeInlineEdit) }])),
  ]
}

// Vim gets the Esc as well: leaving insert mode takes one, not two.
const dismissPrediction = (view: EditorView) => dismissNextEdit(view) && !vimOn()

/** ⌘I: opens the inline edit prompt in the active file editor. */
export function openInlineEditInActiveEditor(): void {
  const id = useEditor.getState().activeId
  const view = id ? viewFor(id) : undefined
  if (view) openInlineEdit(view)
}

// Turning one off (or changing it) clears its stale error; predictions start without old edits.
useSettings.subscribe((s, prev) => {
  if (s.settings.completions !== prev.settings.completions) setError('completions', '')
  if (s.settings.predictions !== prev.settings.predictions) {
    setError('predictions', '')
    if (!s.settings.predictions.enabled) recentEdits.clear()
  }
})
useWorkspace.subscribe((s, prev) => {
  if (s.root !== prev.root) recentEdits.clear()
})
