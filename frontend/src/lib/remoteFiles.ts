// The pure parts of a remote workspace's files, search and changes
// (docs/design/remote-workspaces-files.md): the conflict decision, what a save's
// error means, the notices, the bounded tree and search state and the git
// groups. Go checks and bounds what the machine sends; this only decides what
// the views show. No React, no Wails.

/** Limits shared with Go (remoteproto). */
export const MAX_EDIT = 512 << 10
export const MAX_SEARCH_RESULTS = 2000
export const MAX_LOADED_DIRS = 500

export const formatSize = (bytes: number): string =>
  bytes < 1024 ? `${bytes} B` : bytes < 1024 * 1024 ? `${(bytes / 1024).toFixed(1)} KiB` : `${(bytes / 1024 / 1024).toFixed(1)} MiB`

// ---- conflicts ------------------------------------------------------------

export type Conflict = 'same' | 'reload' | 'ask' | 'gone' | 'unavailable'

/** What the machine says about the file now: gone, there but not editable here (too large, a directory), or its version. */
export type Reported = { state: 'missing' } | { state: 'unavailable' } | { state: 'version'; version: string }

/** Reads a stat reply. */
export const reportedFromStat = (st: { kind: string; version?: string }): Reported =>
  st.kind === 'file' && st.version ? { state: 'version', version: st.version } : { state: 'unavailable' }

/**
 * What a tab does when it learns the file's state on the machine. base is
 * the version the buffer is based on. 'same' clears any bar.
 */
export function conflictDecision(base: string, reported: Reported, dirty: boolean): Conflict {
  if (reported.state === 'missing') return 'gone'
  if (reported.state === 'unavailable') return 'unavailable'
  if (reported.version === base) return 'same'
  return dirty ? 'ask' : 'reload'
}

// ---- save outcomes --------------------------------------------------------

export type SaveOutcome =
  | { kind: 'conflict'; version: string }
  | { kind: 'not-connected'; text: string }
  | { kind: 'too-large'; text: string }
  | { kind: 'refused'; text: string }
  | { kind: 'too-old'; text: string }
  | { kind: 'other'; text: string }

const PREFIXES: [string, SaveOutcome['kind']][] = [
  ['remote-changed: ', 'conflict'],
  ['remote-not-connected: ', 'not-connected'],
  ['remote-too-large: ', 'too-large'],
  ['remote-refused: ', 'refused'],
  ['remote-too-old: ', 'too-old'],
]

/** Reads the error of a binding: Go prefixes the kinds the UI treats specially (api_remote_workspace_files.go). */
export function saveOutcome(message: string): SaveOutcome {
  for (const [prefix, kind] of PREFIXES) {
    const at = message.indexOf(prefix)
    if (at < 0) continue
    const rest = message.slice(at + prefix.length).trim()
    return kind === 'conflict' ? { kind, version: rest } : ({ kind, text: rest } as SaveOutcome)
  }
  return { kind: 'other', text: message }
}

/** The sentence for a failed save, naming the machine. */
export function saveFailure(o: SaveOutcome, machine: string): string {
  switch (o.kind) {
    case 'not-connected':
      return `Not connected to ${machine}: your edits are kept in this tab`
    case 'conflict':
      return `Changed on ${machine} since you opened it`
    case 'too-large':
      return o.text || `This file is more than a remote workspace can edit (${formatSize(MAX_EDIT)})`
    case 'refused':
      return `${machine} refused the save: ${o.text}`
    case 'too-old':
      return o.text
    default:
      return `Save failed: ${o.text}`
  }
}

/** A failed read or write that says the link is down (the tab keeps its buffer and stays editable). */
export const isNotConnected = (message: string): boolean => saveOutcome(message).kind === 'not-connected'

// ---- notices --------------------------------------------------------------

export const readOnlyNotice = (size: number, machine: string): string =>
  `Read-only: ${formatSize(size)} is more than a remote workspace can edit (${formatSize(MAX_EDIT)}). The first ${formatSize(MAX_EDIT)} are shown. (${machine})`

export const binaryNotice = (machine: string): string => `Binary or non-UTF-8 file on ${machine}: not shown`

export const changedNotice = (machine: string): string => `Changed on ${machine} since you opened it`
export const goneNotice = (machine: string): string => `Deleted on ${machine}`
export const unavailableNotice = (machine: string): string => `On ${machine} this is now too large to edit here, or no longer a file`

// ---- the tree -------------------------------------------------------------

export interface RemoteEntry {
  name: string
  kind: string // file, dir, outside, other
  size: number
}

export interface TreeState {
  /** Listed directories by relative path ('' is the folder). */
  dirs: Record<string, RemoteEntry[]>
  /** Directories in the order they were last opened, oldest first. */
  order: string[]
  expanded: Record<string, boolean>
}

export const emptyTree = (): TreeState => ({ dirs: {}, order: [], expanded: {} })

const join = (dir: string, name: string): string => (dir === '' ? name : `${dir}/${name}`)

/** Stores a directory's listing; beyond MAX_LOADED_DIRS the least recently opened is dropped (and collapsed). */
export function setListing(t: TreeState, dir: string, entries: RemoteEntry[], max = MAX_LOADED_DIRS): TreeState {
  const order = [...t.order.filter((d) => d !== dir), dir]
  const dirs = { ...t.dirs, [dir]: entries }
  const expanded = { ...t.expanded }
  while (order.length > max) {
    const drop = order[0] === '' ? order.splice(1, 1)[0] : order.shift()
    if (drop === undefined) break
    delete dirs[drop]
    delete expanded[drop]
  }
  return { dirs, order, expanded }
}

export interface TreeRow {
  path: string
  name: string
  depth: number
  kind: string
  size: number
  expanded: boolean
  /** Dimmed and not openable: a link out of the folder, a device, pipe or socket. */
  disabled: boolean
  reason: string
}

/** The rows of the expanded part of the tree: directories first, then files, by name. */
export function visibleRows(t: TreeState, dir = '', depth = 0): TreeRow[] {
  const entries = [...(t.dirs[dir] ?? [])].sort((a, b) => Number(b.kind === 'dir') - Number(a.kind === 'dir') || a.name.localeCompare(b.name))
  const rows: TreeRow[] = []
  for (const e of entries) {
    const path = join(dir, e.name)
    const expanded = e.kind === 'dir' && !!t.expanded[path]
    rows.push({
      path, name: e.name, depth, kind: e.kind, size: e.size, expanded,
      disabled: e.kind === 'outside' || e.kind === 'other',
      reason: e.kind === 'outside' ? 'outside the folder' : e.kind === 'other' ? 'not a regular file' : '',
    })
    if (expanded) rows.push(...visibleRows(t, path, depth + 1))
  }
  return rows
}

// ---- search ---------------------------------------------------------------

export interface Range { start: number; end: number }
export interface Match { path: string; line: number; text: string; ranges: Range[] }

export interface SearchState {
  id: string
  matches: Match[]
  /** The 2,000th match was reached: the rest are not shown. */
  capped: boolean
  done: boolean
  error: string
  summary: { matches: number; files: number; truncated: boolean; engine: string } | null
}

export const newSearch = (id: string): SearchState => ({ id, matches: [], capped: false, done: false, error: '', summary: null })

/** Adds a batch of the search with this id; batches of another search, or after the end, are dropped. */
export function mergeBatch(s: SearchState, id: string, matches: readonly Match[]): SearchState {
  if (id !== s.id || s.done) return s
  const room = MAX_SEARCH_RESULTS - s.matches.length
  if (room <= 0) return { ...s, capped: true }
  const take = matches.slice(0, room)
  return { ...s, matches: [...s.matches, ...take], capped: take.length < matches.length || s.matches.length + take.length >= MAX_SEARCH_RESULTS }
}

export function finishSearch(s: SearchState, id: string, summary: SearchState['summary'], error: string): SearchState {
  return id === s.id ? { ...s, done: true, summary, error } : s
}

export interface FileMatches { path: string; matches: Match[] }

/** The matches grouped by file, in the order the files first appeared. */
export function groupByFile(matches: readonly Match[]): FileMatches[] {
  const by = new Map<string, FileMatches>()
  for (const m of matches) {
    let g = by.get(m.path)
    if (!g) by.set(m.path, (g = { path: m.path, matches: [] }))
    g.matches.push(m)
  }
  return [...by.values()]
}

/** The line under a result: a short text, the match marked by the caller. */
export function searchNote(s: SearchState): string {
  if (s.error) return s.error
  const n = s.summary?.matches ?? s.matches.length
  const cut = s.capped || s.summary?.truncated
  const files = new Set(s.matches.map((m) => m.path)).size
  if (!s.done) return `${s.matches.length} matches…`
  if (cut) return `First ${n.toLocaleString('en-US')} matches (more were not shown)`
  return n === 0 ? 'No results' : `${n.toLocaleString('en-US')} matches in ${files} files`
}

// ---- changes (git) --------------------------------------------------------

export interface GitFile { path: string; origPath: string; kind: string; index: string; worktree: string }

export interface ChangeGroup { id: string; title: string; files: GitFile[] }

/** The Commit panel's groups: conflicts first, then changes, then unversioned files. */
export function groupChanges(files: readonly GitFile[]): ChangeGroup[] {
  const groups: ChangeGroup[] = [
    { id: 'conflicts', title: 'Conflicts', files: files.filter((f) => f.kind === 'conflicted') },
    { id: 'changes', title: 'Changes', files: files.filter((f) => f.kind !== 'conflicted' && f.kind !== 'untracked') },
    { id: 'untracked', title: 'Unversioned files', files: files.filter((f) => f.kind === 'untracked') },
  ]
  return groups.filter((g) => g.files.length > 0)
}

/** Toggles one path in the set of included paths. */
export function toggleIncluded(included: readonly string[], path: string): string[] {
  return included.includes(path) ? included.filter((p) => p !== path) : [...included, path]
}

/** Includes or excludes a whole group. */
export function toggleGroup(included: readonly string[], g: ChangeGroup): string[] {
  const all = g.files.every((f) => included.includes(f.path))
  const rest = included.filter((p) => !g.files.some((f) => f.path === p))
  return all ? rest : [...rest, ...g.files.map((f) => f.path)]
}

/** Keeps the included paths that are still changed. */
export const stillChanged = (included: readonly string[], files: readonly GitFile[]): string[] => included.filter((p) => files.some((f) => f.path === p))

/** The paths a commit sends: a renamed or copied file also names its old path, as the local Commit panel does. */
export function commitPaths(included: readonly string[], files: readonly GitFile[]): string[] {
  const out = new Set<string>()
  for (const p of included) {
    out.add(p)
    const f = files.find((x) => x.path === p)
    if (f?.origPath) out.add(f.origPath)
  }
  return [...out]
}

export interface CommitState { enabled: boolean; reason: string }

/** Whether Commit can be pressed, and why not. */
export function commitState(trusted: boolean, machine: string, message: string, included: number): CommitState {
  if (!trusted) return { enabled: false, reason: `Restricted Mode on ${machine}: commit is off. A commit runs the repository's hooks; trust the folder on ${machine} to commit.` }
  if (included === 0) return { enabled: false, reason: 'Include at least one file' }
  if (message.trim() === '') return { enabled: false, reason: 'Write a commit message' }
  return { enabled: true, reason: '' }
}

export const trustLine = (trusted: boolean, machine: string): string => (trusted ? 'trusted' : `Restricted Mode on ${machine}: commit is off`)
