// The Local History tabs' actions. Restoring is an ordinary edit of the file's
// editor: one undo step, then a save.
import * as LocalHistory from '../../../bindings/flint/internal/features/localhistory/api'
import { errorMessage, type Hunk } from '../../api/backend'
import { minimalChange } from '../../lib/textDiff'
import { revertChange } from '../../lib/gitRevert'
import { dirname } from '../../lib/fileTree'
import { confirmAction, showToast } from '../../store/dialog'
import { activeFilePath } from '../../store/gitHistory'
import { activeRoot } from '../../store/activeRoot'
import { fileTabId, saveTab, useEditor, viewFor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { DELETED_VIEW, HISTORY_VIEW } from './versions'
import type { EditorView } from '@codemirror/view'

const baseName = (path: string) => path.split('/').pop() ?? path

/** Opens the local history of a file (default: the active one). */
export function showLocalHistory(path = activeFilePath()): void {
  if (!path) return showToast('Open a file to see its local history')
  useEditor.getState().openContributed(HISTORY_VIEW, path, `${baseName(path)} history`, { path })
}

/** Lists the deleted files of a folder (default: the project folder in use). */
export function showDeletedFiles(folder = activeRoot()): void {
  if (!folder) return showToast('Open a folder first')
  useEditor.getState().openContributed(DELETED_VIEW, folder, `Deleted in ${baseName(folder)}`, { path: folder })
}

/** The file tree's entry: a file's history, a folder's deleted files. */
export function showHistoryOf(path: string): void {
  const { roots, children } = useWorkspace.getState()
  const isDir = roots.includes(path) || children[dirname(path)]?.find((e) => e.path === path)?.isDir
  if (isDir) showDeletedFiles(path)
  else showLocalHistory(path)
}

/** How long opening a file for a restore may take. */
const OPEN_TIMEOUT_MS = 10_000

/** The file's editor, opened behind the active tab when it isn't open. */
async function editorOf(path: string): Promise<EditorView> {
  const id = fileTabId(path)
  if (!viewFor(id)) {
    useEditor.getState().addTab({ id, kind: 'file', path, openedIn: useWorkspace.getState().root ?? '', title: baseName(path), dirty: false })
  }
  for (const start = Date.now(); Date.now() - start < OPEN_TIMEOUT_MS; ) {
    const view = viewFor(id)
    if (view) return view
    await new Promise((done) => setTimeout(done, 30))
  }
  throw new Error(`${baseName(path)} did not open`)
}

const isDirty = (path: string) => !!useEditor.getState().tabs.find((t) => t.id === fileTabId(path))?.dirty

/** Changes the file in its editor and saves it. */
async function editAndSave(path: string, change: (view: EditorView) => boolean): Promise<boolean> {
  const view = await editorOf(path)
  if (!change(view)) return false
  await saveTab(fileTabId(path))
  return true
}

/** Puts a version of an existing file back, after asking when that replaces unsaved text. */
export async function restoreVersion(path: string, text: string, when: string): Promise<void> {
  try {
    if (isDirty(path) && !(await confirmAction(`${baseName(path)} has unsaved changes. Replace them with the version from ${when}?`, 'Replace'))) return
    await editAndSave(path, (view) => {
      const change = minimalChange(view.state.doc.toString(), text.replace(/\r\n?/g, '\n'))
      if (!change) return false
      view.dispatch({ changes: { ...change, insert: change.insert.replace(/\n/g, view.state.lineBreak) }, userEvent: 'input.restore' })
      return true
    })
    useEditor.getState().openFile(path)
  } catch (err) {
    showToast(`Restore failed: ${errorMessage(err)}`, 'error')
  }
}

/** Puts one changed block of a version back. current is the text the block was computed against. */
export async function restoreHunk(path: string, base: string, current: string, hunk: Hunk): Promise<void> {
  try {
    const done = await editAndSave(path, (view) => {
      if (view.state.doc.toString() !== current.replace(/\r\n?/g, '\n')) return false
      view.dispatch({ changes: revertChange(view.state.doc, base, hunk, view.state.lineBreak), userEvent: 'input.restore' })
      return true
    })
    if (!done) showToast(`${baseName(path)} changed meanwhile. Nothing was restored; look at the difference again.`, 'error')
  } catch (err) {
    showToast(`Restore failed: ${errorMessage(err)}`, 'error')
  }
}

/** Writes a deleted file back and opens it. */
export async function restoreDeleted(path: string, version: string): Promise<boolean> {
  try {
    await LocalHistory.RestoreDeleted(path, version)
    useEditor.getState().openFile(path)
    return true
  } catch (err) {
    showToast(`Restore failed: ${errorMessage(err)}`, 'error')
    return false
  }
}
