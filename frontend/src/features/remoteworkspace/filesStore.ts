import { errorMessage } from '../../api/backend'
import { createStore } from '../../lib/store'
import { EventsOn } from '../../wails/runtime'
import { showToast } from '../../store/dialog'
import { useEditor, type Tab } from '../../store/editor'
import {
  commitPaths, emptyTree, finishSearch, mergeBatch, newSearch, setListing, stillChanged, MAX_LOADED_DIRS,
  type GitFile, type Match, type RemoteEntry, type SearchState, type TreeState,
} from '../../lib/remoteFiles'
import { coerceTabData, REMOTE_WORKSPACE_VIEW } from '../../lib/remoteWorkspace'
import { RemoteWorkspaceAPI, refreshStatus } from './store'

// What the Remote panel shows (docs/design/remote-workspaces-files.md): per workspace (machine and
// folder), the file tree, the search and the git changes. Go owns every connection and check;
// this keeps the lists. Nothing here is written to the disk or run: the names, lines and messages
// are React text.

export interface Target {
  machine: string
  folder: string
}

export const targetKey = (t: Target): string => `${t.machine}\u0000${t.folder}`
export const sameTarget = (a: Target | null, b: Target | null): boolean => !!a && !!b && a.machine === b.machine && a.folder === b.folder

export interface ChangesState {
  branch: string
  operation: string
  files: GitFile[]
  truncated: boolean
  error: string
  loading: boolean
  included: string[]
  message: string
  committing: boolean
  loaded: boolean
}

const noChanges = (): ChangesState => ({ branch: '', operation: '', files: [], truncated: false, error: '', loading: false, included: [], message: '', committing: false, loaded: false })

interface FilesState {
  /** The workspace the panel shows: that of the active tab, else the last one used. */
  current: Target | null
  /** Machines whose daemon serves files (Info.files); absent: not asked yet. */
  serves: Record<string, boolean>
  trees: Record<string, TreeState & { error: string }>
  searches: Record<string, SearchState>
  changes: Record<string, ChangesState>
}

export const useRemoteFiles = createStore<FilesState>(() => ({ current: null, serves: {}, trees: {}, searches: {}, changes: {} }))

// One of the three lists, replaced by f's result for key; the callers pass the list's own element type.
// eslint-disable-next-line @typescript-eslint/no-explicit-any
function patch(kind: 'trees' | 'searches' | 'changes', key: string, f: (old: any) => any): void {
  useRemoteFiles.setState((s) => ({ [kind]: { ...s[kind], [key]: f(s[kind][key]) } }) as Partial<FilesState>)
}

/** The workspace a tab belongs to, if it is a remote workspace tab or a remote file. */
export function targetOf(tab: Tab | undefined): Target | null {
  if (!tab) return null
  if (tab.kind === 'remote-file') return { machine: tab.machine, folder: tab.folder }
  if (tab.kind === 'contrib' && tab.view === REMOTE_WORKSPACE_VIEW) {
    const d = coerceTabData(tab.data)
    return d && d.machine && d.folder ? { machine: d.machine, folder: d.folder } : null
  }
  return null
}

/** Every workspace with a tab open, once. */
export function openTargets(tabs: readonly Tab[]): Target[] {
  const out: Target[] = []
  for (const t of tabs) {
    const x = targetOf(t)
    if (x && !out.some((o) => sameTarget(o, x))) out.push(x)
  }
  return out
}

export function selectTarget(t: Target): void {
  useRemoteFiles.setState({ current: t })
}

/** Asks whether the machine's daemon serves files (an older one says no). */
export async function refreshServes(machine: string): Promise<void> {
  try {
    const info = await RemoteWorkspaceAPI.Info(machine)
    useRemoteFiles.setState((s) => ({ serves: { ...s.serves, [machine]: info.files } }))
  } catch {
    // Unknown stays unknown: the panel then waits for the link.
  }
}

// ---- tree -----------------------------------------------------------------

const treeOf = (key: string): TreeState & { error: string } => useRemoteFiles.getState().trees[key] ?? { ...emptyTree(), error: '' }

export async function loadDir(t: Target, path: string): Promise<void> {
  const key = targetKey(t)
  try {
    const list = await RemoteWorkspaceAPI.ListDir(t.machine, t.folder, path)
    const entries: RemoteEntry[] = (list.entries ?? []).map((e) => ({ name: e.name, kind: e.kind, size: e.size }))
    patch('trees', key, () => ({ ...setListing(treeOf(key), path, entries, MAX_LOADED_DIRS), error: list.truncated ? 'Only the first 5,000 entries of a directory are shown.' : '' }))
  } catch (err) {
    patch('trees', key, () => ({ ...treeOf(key), error: errorMessage(err).replace(/^remote-[a-z-]+: /, '') }))
  }
}

export function toggleDir(t: Target, path: string): void {
  const key = targetKey(t)
  const tree = treeOf(key)
  const open = !tree.expanded[path]
  patch('trees', key, () => ({ ...tree, expanded: { ...tree.expanded, [path]: open } }))
  if (open && !tree.dirs[path]) void loadDir(t, path)
}

/** Reads the root and every expanded directory again. */
export async function refreshTree(t: Target): Promise<void> {
  const tree = treeOf(targetKey(t))
  await Promise.all(['', ...Object.keys(tree.expanded).filter((p) => tree.expanded[p])].map((p) => loadDir(t, p)))
}

// ---- search ---------------------------------------------------------------

let searchSeq = 0

export interface SearchOptions {
  query: string
  regex: boolean
  caseSensitive: boolean
  wholeWord: boolean
  include: string
  exclude: string
}

export async function runSearch(t: Target, opts: SearchOptions): Promise<void> {
  const key = targetKey(t)
  if (opts.query.trim() === '') return
  const id = `s${++searchSeq}`
  patch('searches', key, () => newSearch(id))
  try {
    await RemoteWorkspaceAPI.StartSearch(t.machine, t.folder, id, opts)
  } catch (err) {
    patch('searches', key, (s) => finishSearch(s ?? newSearch(id), id, null, errorMessage(err).replace(/^remote-[a-z-]+: /, '')))
  }
}

export function cancelSearch(t: Target): void {
  void RemoteWorkspaceAPI.CancelSearch(t.machine).catch(() => undefined)
}

// ---- changes --------------------------------------------------------------

const changesOf = (key: string): ChangesState => useRemoteFiles.getState().changes[key] ?? noChanges()

export async function readChanges(t: Target): Promise<void> {
  const key = targetKey(t)
  patch('changes', key, () => ({ ...changesOf(key), loading: true }))
  try {
    const st = await RemoteWorkspaceAPI.GitStatus(t.machine, t.folder)
    const files = (st.files ?? []) as GitFile[]
    const old = changesOf(key)
    patch('changes', key, () => ({
      ...old, branch: st.branch, operation: st.operation, files, truncated: st.truncated, error: '', loading: false, loaded: true,
      included: stillChanged(old.included, files),
    }))
  } catch (err) {
    patch('changes', key, () => ({ ...changesOf(key), files: [], error: errorMessage(err).replace(/^remote-[a-z-]+: /, ''), loading: false, loaded: true }))
  }
}

/** After a save: the changes are read again when the panel has them. */
export function refreshChangesIfShown(t: Target): void {
  if (useRemoteFiles.getState().changes[targetKey(t)]?.loaded) void readChanges(t)
}

export function setIncluded(t: Target, included: string[]): void {
  const key = targetKey(t)
  patch('changes', key, () => ({ ...changesOf(key), included }))
}

export function setMessage(t: Target, message: string): void {
  const key = targetKey(t)
  patch('changes', key, () => ({ ...changesOf(key), message }))
}

export async function commit(t: Target): Promise<void> {
  const key = targetKey(t)
  const c = changesOf(key)
  patch('changes', key, () => ({ ...c, committing: true }))
  try {
    const hash = await RemoteWorkspaceAPI.GitCommit(t.machine, t.folder, c.message, commitPaths(c.included, c.files))
    patch('changes', key, () => ({ ...changesOf(key), message: '', included: [], committing: false }))
    showToast(`Committed ${hash}`)
  } catch (err) {
    patch('changes', key, () => ({ ...changesOf(key), committing: false }))
    showToast(errorMessage(err).replace(/^remote-[a-z-]+: /, ''), 'error')
  }
  await readChanges(t)
}

// ---- events ---------------------------------------------------------------

/** Follows the active tab, and the search and connection events; returns the unsubscribe. */
export function subscribeFileEvents(): () => void {
  const follow = () => {
    const { tabs, activeId } = useEditor.getState()
    const t = targetOf(tabs.find((x) => x.id === activeId))
    if (t && !sameTarget(t, useRemoteFiles.getState().current)) useRemoteFiles.setState({ current: t })
  }
  const offTabs = useEditor.subscribe(follow)
  const offBatch = EventsOn('remote:search', (b: { machine: string; id: string; matches: Match[] }) => {
    const key = Object.keys(useRemoteFiles.getState().searches).find((k) => k.startsWith(`${b.machine}\u0000`) && useRemoteFiles.getState().searches[k].id === b.id)
    if (key) patch('searches', key, (s) => mergeBatch(s ?? newSearch(b.id), b.id, b.matches ?? []))
  })
  const offDone = EventsOn('remote:search-done', (d: { machine: string; id: string; summary: SearchState['summary']; error: string }) => {
    const key = Object.keys(useRemoteFiles.getState().searches).find((k) => k.startsWith(`${d.machine}\u0000`) && useRemoteFiles.getState().searches[k].id === d.id)
    if (key) patch('searches', key, (s) => finishSearch(s ?? newSearch(d.id), d.id, d.summary, d.error))
  })
  follow()
  return () => {
    offTabs()
    offBatch()
    offDone()
  }
}

/** Machines whose link came up (or a reconnect): their trees and changes are read again. */
export function refreshAll(t: Target): void {
  void refreshStatus(t.machine)
  void refreshServes(t.machine)
  void refreshTree(t)
  void readChanges(t)
}
