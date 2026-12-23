// The peek: a definition or usages read and edited under the current line,
// without leaving the file (docs/design/code-navigation-peek.md). There is one
// at a time. The file it shows is an ordinary file tab that is not drawn, so
// its text, unsaved edits, saving and language server are the tab's, never a
// copy; components/editor/CodePeek.tsx shows a second view of that tab's editor.
import type { EditorView } from '@codemirror/view'
import { createStore } from '../lib/store'
import { placesOf, type Targets } from '../lib/declaration'
import { sourceOpener } from '../lib/debugTargets'
import type { ClientLocation } from '../lib/lspClient'
import { locationAddress } from '../lib/remoteCode'
import { remoteUri } from '../lib/remoteUri'
import { fileTab, remoteFileTab, useEditor, type FileTab, type RemoteFileTab } from './editor'

/** One place on the way: what was asked for and which of its places is shown. */
export interface PeekStep {
  targets: Targets
  /** The shown place, in placesOf(targets). */
  index: number
  /** Where the cursor was when the peek went on from here; unset: at the place. */
  head?: number
}

export interface CodePeek {
  /** Another peek, not another step of this one, has another id. */
  id: number
  /** The editor it is in, and that editor's tab. */
  host: EditorView
  tabId: string
  /** The cursor's offset in the host: the peek opens under its line. */
  pos: number
  /** The way here; the last one is shown. */
  steps: readonly PeekStep[]
}

const MAX_STEPS = 50
let nextId = 1

export const useCodePeek = createStore<{ peek: CodePeek | null }>(() => ({ peek: null }))

/** The targets that open from a tab: a file of this computer opens files of this computer, one on a machine those of its folder. */
function reachable(targets: Targets, tabId: string): Targets | null {
  const from = useEditor.getState().tabs.find((t) => t.id === tabId)
  const opens = (l: ClientLocation) => (from?.kind === 'remote-file' ? !!locationAddress(l.path, from.machine, from.folder) : sourceOpener(l.path)?.kind === 'local')
  const kept = { ...targets, locations: targets.locations.filter(opens), implementations: targets.implementations?.filter(opens) }
  return placesOf(kept).length ? kept : null
}

/** Opens a peek in an editor of the active tab, in place of the one that is open. */
export function openPeek(host: EditorView, pos: number, targets: Targets): void {
  const tabId = useEditor.getState().activeId
  const found = tabId && reachable(targets, tabId)
  if (found) useCodePeek.setState({ peek: { id: nextId++, host, tabId, pos, steps: [{ targets: found, index: 0 }] } })
}

function setSteps(change: (steps: readonly PeekStep[]) => readonly PeekStep[]): void {
  useCodePeek.setState((s) => (s.peek ? { peek: { ...s.peek, steps: change(s.peek.steps) } } : {}))
}

/** Goes on from the shown place, whose cursor is at head, to what was asked for there. */
export function pushPeek(targets: Targets, head: number): void {
  const { peek } = useCodePeek.getState()
  const found = peek && reachable(targets, peek.tabId)
  if (found) setSteps((steps) => [...steps.slice(0, -1), { ...steps[steps.length - 1], head }, { targets: found, index: 0 }].slice(-MAX_STEPS))
}

/** Back to a place on the way. */
export const backToStep = (i: number): void => setSteps((steps) => steps.slice(0, Math.max(0, i) + 1))

/** Shows another place of the same list. */
export const showPlace = (index: number): void => setSteps((steps) => [...steps.slice(0, -1), { targets: steps[steps.length - 1].targets, index }])

/** Closes the peek and gives the focus back to its editor, whose cursor was never moved. */
export function closePeek(): void {
  const { peek } = useCodePeek.getState()
  useCodePeek.setState({ peek: null })
  peek?.host.focus()
}

/** The tab of a place: a local file's or that of an address on a machine. */
export function tabOfPlace(path: string): FileTab | RemoteFileTab | null {
  const target = sourceOpener(path)
  if (target?.kind === 'local') return fileTab(target.path)
  const uri = target && remoteUri(target.address)
  return uri ? remoteFileTab(uri, target.address) : null
}

/** Opens a place in its tab: the way every jump goes, so Back and Forward know it. */
export function openPlace({ path, range: { start, end } }: ClientLocation): void {
  const target = sourceOpener(path)
  const editor = useEditor.getState()
  if (target?.kind === 'remote') editor.openRemoteFile(target.address, start.line + 1)
  else if (target?.kind === 'local') editor.openFile(target.path, { line: start.line + 1, from: start.character, to: end.line === start.line ? end.character : start.character })
}

/** Ends a peek's use of a tab: closed when it is only there for the peek. */
export function releaseTab(id: string): void {
  const { hidden, closeTab } = useEditor.getState()
  if (hidden.includes(id)) closeTab(id)
}
