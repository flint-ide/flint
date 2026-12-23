// Checks the agents' instruction files: the ones open in an editor when they
// open and after they were saved (or changed on disk), and all of them on
// request. Never while typing.
import * as API from '../../../bindings/flint/internal/features/instructions/api'
import type { Report } from '../../../bindings/flint/internal/features/instructions/models'
import { errorMessage } from '../../api/backend'
import { askAgent } from '../../lib/askAgent'
import { openDocuments, publishDecorations, watchDocuments, type OpenDocument } from '../../lib/editorDecorations'
import { createStore } from '../../lib/store'
import { dirname } from '../../lib/paths'
import { rootFor } from '../../store/activeRoot'
import { showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { EventsOn } from '../../wails/runtime'
import { findingMarks, instructionPrompt, isInstructionFile, type CheckedFile } from './instructions'

export const MARKS = 'instructions'

async function mark(doc: OpenDocument): Promise<void> {
  const { version } = doc
  try {
    publishDecorations(MARKS, doc.path, version, findingMarks(doc.path, await API.Check(doc.path, doc.text())))
  } catch {
    // The marks are a help, not worth a message; the list in Settings says why a file can't be checked.
  }
}

const isSaved = (path: string) => useEditor.getState().tabs.some((t) => t.kind === 'file' && t.path === path && !t.dirty)

/** Marks open instruction files; returns the stop. */
export function watchInstructionFiles(): () => void {
  const offs = [
    watchDocuments({
      opened: (doc) => void (isInstructionFile(doc.path) && mark(doc)),
      // Not an edit but the file read again, after something else changed it.
      changed: (doc) => void (isInstructionFile(doc.path) && isSaved(doc.path) && mark(doc)),
    }),
    EventsOn('fs:changed', (paths: string[]) => {
      for (const doc of openDocuments()) if (isInstructionFile(doc.path) && paths?.includes(doc.path)) void mark(doc)
    }),
  ]
  return () => offs.forEach((off) => off())
}

interface InstructionsState {
  /** The last check of all files; null before the first. */
  report: Report | null
  checking: boolean
}

export const useInstructions = createStore<InstructionsState>(() => ({ report: null, checking: false }))

export async function checkAll(): Promise<void> {
  if (useInstructions.getState().checking) return
  useInstructions.setState({ checking: true })
  try {
    useInstructions.setState({ report: await API.CheckAll() })
  } catch (err) {
    showToast(errorMessage(err), 'error')
  } finally {
    useInstructions.setState({ checking: false })
  }
}

/** Checks all files and shows the list, in Settings ▸ Agent Context. */
export function showInstructionCheck(): void {
  useEditor.getState().openSettings('agentContext')
  void checkAll()
}

/** Puts a request to correct the files, all in one workspace folder, in the draft of its chat. */
export function askToCorrect(files: readonly CheckedFile[]): void {
  const root = rootFor(files[0].path) || dirname(files[0].path)
  const prompt = instructionPrompt(files, root)
  if (prompt) void askAgent({ prompt, root })
}

/** ✦ Ask agent at a mark: about all that is missing in that file now. */
export async function askAboutFile(path: string): Promise<void> {
  const doc = openDocuments().find((d) => d.path === path)
  if (!doc) return
  const findings = await API.Check(path, doc.text())
  if (findings.length) askToCorrect([{ path, findings }])
  else showToast('Nothing is missing any more.', 'info')
}
