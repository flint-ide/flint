// Pure helpers for session snapshots (see store/session.ts).
import { parseBreakpoints, type BreakpointMap } from './breakpoints'
import type { ChatItem, ChatState, ToolCall } from './agentReducer'
import type { TerminalResume } from './terminalResume'
import { remoteUri, toAddress } from './remoteUri'

export const SNAPSHOT_VERSION = 1
const CHAT_ITEMS = 200
const TEXT_LIMIT = 8_000
const DIFF_LIMIT = 40_000

/** How a saved transcript was shortened to fit (SavedChat.shortened). */
export type Shortened = 'messages' | 'details'

/** A chat as kept in a snapshot. */
export interface SavedChat {
  id: string
  agent: string
  /** The program behind the agent; absent in chats saved before agent definitions (resumes on the engine resolved now). */
  engine?: string
  cwd: string
  model?: string
  chat: ChatState
  draft: string
  /**
   * The transcript was shortened to keep the saved session under SESSION_LIMIT (the chat says so):
   * "messages" when older items were left out, "details" when only long text and diffs were cut.
   */
  shortened?: Shortened
}

export type SavedTab =
  | { kind: 'file'; path: string; line?: number; col?: number }
  /** A remote file: its address only. Nothing of the machine's file is ever saved. */
  | { kind: 'remote-file'; machine: string; folder: string; path: string }
  | { kind: 'scratch'; scratchId: string; scratchKind: 'sql' | 'markdown' | 'text'; title: string }
  | {
      kind: 'diff'
      path: string
      basePath: string
      repoRoot: string
      title: string
      baseRev?: string
      rev?: string
      baseLabel?: string
      label?: string
    }
  | { kind: 'history'; path: string }
  | {
      kind: 'terminal'
      /** The terminal's id: a background host may still run it (absent in older snapshots). */
      id?: string
      title: string
      cwd: string
      output: string
      project?: string
      pinned?: boolean
      env?: Record<string, string>
      tag?: string
      /** The agent CLI (claude, codex) that ran in it, started again when the terminal reopens. */
      resume?: TerminalResume
    }
  /** settled: the tab is hidden until the agent needs the user (absent: drawn). An optional field, so older snapshots stay valid. */
  | { kind: 'chat'; title: string; chat: SavedChat; settled?: boolean }
  /** A tab of a kind that restores (an extension's tab view): reopened from its key and data. */
  | { kind: 'contrib'; view: string; key: string; title: string; data?: unknown }

export interface Snapshot {
  version: number
  /** Index of the active tab in tabs (-1: none). */
  active: number
  tabs: SavedTab[]
  /** Folders attached to the project (multi-root workspace); absent for one folder. */
  roots?: string[]
  /** Selected run configuration id per workspace folder (running processes are never saved). */
  runConfigs?: Record<string, string>
  /** Selected run configuration of the project, as saved before workspaces (read only). */
  runConfig?: string
  /** Debugger breakpoints of every workspace folder: 1-based lines by absolute file path. */
  breakpoints?: BreakpointMap
  /** What fitSnapshot removed to stay under the limit; absent when nothing was (read by Go for its log). */
  fitted?: Fitted
}

/** Whether path is root or lies under it. */
export function inside(path: string, root: string): boolean {
  return path === root || path.startsWith(root.endsWith('/') ? root : `${root}/`)
}

/** Keep files under attached folders and files first opened in this session. */
export function fileInSession(path: string, openedIn: string | undefined, roots: string[]): boolean {
  return openedIn === (roots[0] ?? '') || roots.some((root) => inside(path, root))
}

/** Parses a saved snapshot; null for anything Flint did not write (or an older format). */
export function parseSnapshot(raw: string): Snapshot | null {
  if (!raw) return null
  try {
    const snap = JSON.parse(raw) as Snapshot
    if (snap?.version !== SNAPSHOT_VERSION || !Array.isArray(snap.tabs)) return null
    const roots = Array.isArray(snap.roots) ? snap.roots.filter((r): r is string => typeof r === 'string' && r.startsWith('/')) : []
    const runConfigs = parseRunConfigs(snap.runConfigs)
    return {
      version: snap.version,
      active: Number.isInteger(snap.active) ? snap.active : -1,
      tabs: snap.tabs.map(migrateRenamedView).filter(isTab),
      ...(roots.length ? { roots } : {}),
      ...(Object.keys(runConfigs).length ? { runConfigs } : {}),
      ...(typeof snap.runConfig === 'string' && snap.runConfig ? { runConfig: snap.runConfig } : {}),
      ...(snap.breakpoints ? { breakpoints: parseBreakpoints(snap.breakpoints) } : {}),
    }
  } catch {
    return null
  }
}

/**
 * Migrates the pre-rename tab of the Projects feature (the Backlog preview on main, never released): a
 * "backlog.board" tab reopens as "projects.board" when its data names a folder as the board's does
 * (BoardData: an absolute path); otherwise it is dropped. It can be removed later. Other unknown kinds are
 * kept for the extension that may contribute them, and show "… is not available" until it does.
 */
export function migrateRenamedView(t: unknown): unknown {
  if (typeof t !== 'object' || t === null || (t as SavedTab).kind !== 'contrib' || (t as { view?: unknown }).view !== 'backlog.board') return t
  const tab = t as Record<string, unknown>
  const data = tab.data as { folder?: unknown } | null | undefined
  const folder = typeof data === 'object' && data !== null ? data.folder : undefined
  if (typeof folder !== 'string' || !folder.startsWith('/') || folder.length >= 4096) return null
  const title = typeof tab.title === 'string' ? tab.title.replace(/^Backlog: /, 'Project: ') : ''
  return { ...tab, view: 'projects.board', title, data: { folder } }
}

/** Folder → configuration id; entries that aren't an absolute path and an id are dropped. */
function parseRunConfigs(raw: unknown): Record<string, string> {
  if (typeof raw !== 'object' || raw === null || Array.isArray(raw)) return {}
  return Object.fromEntries(
    Object.entries(raw).filter((e): e is [string, string] => e[0].startsWith('/') && typeof e[1] === 'string' && e[1] !== ''),
  )
}

const KINDS = new Set(['file', 'remote-file', 'scratch', 'diff', 'history', 'terminal', 'chat', 'contrib'])
/** Saved data of a contributed tab is at most this much JSON. */
export const MAX_TAB_DATA = 64 << 10
const isContrib = (t: Record<string, unknown>) =>
  typeof t.view === 'string' && /^[a-z0-9][a-z0-9.-]*\.[a-zA-Z0-9._-]+$/.test(t.view) && typeof t.key === 'string' && t.key !== '' && t.key.length <= 256 && typeof t.title === 'string'
const isRemoteFile = (t: Record<string, unknown>) =>
  typeof t.machine === 'string' && typeof t.folder === 'string' && typeof t.path === 'string' && toAddress(remoteUri({ machine: t.machine, folder: t.folder, path: t.path }) ?? '') !== null
const isTab = (t: unknown): t is SavedTab =>
  typeof t === 'object' && t !== null && KINDS.has((t as SavedTab).kind) &&
  ((t as SavedTab).kind !== 'contrib' || isContrib(t as Record<string, unknown>)) &&
  ((t as SavedTab).kind !== 'remote-file' || isRemoteFile(t as Record<string, unknown>))

/** The parts of a chat session autosave looks at. */
export interface AutosavedChat {
  chat: ChatState
  draft: string
  dormant?: boolean
}

/**
 * Whether a change to the chat sessions is worth an autosave: a chat opened or closed,
 * a turn started or ended, an item added, the draft, dormancy or usage changed. Text
 * streaming into the last item is not; the turn's end saves it.
 */
export function chatsNeedSave(prev: Record<string, AutosavedChat>, next: Record<string, AutosavedChat>): boolean {
  if (prev === next) return false
  const ids = Object.keys(prev)
  if (ids.length !== Object.keys(next).length) return true
  return ids.some((id) => {
    const a = prev[id]
    const b = next[id]
    if (!b) return true
    if (a === b) return false
    return (
      a.chat.busy !== b.chat.busy ||
      a.chat.items.length !== b.chat.items.length ||
      a.chat.totals !== b.chat.totals ||
      a.draft !== b.draft ||
      a.dormant !== b.dormant
    )
  })
}

// Chat states are immutable, so a trimmed copy stays valid as long as its chat lives.
const trimmed = new WeakMap<ChatState, ChatState>()

/** Keeps a transcript small: recent items only, long outputs cut, big diffs dropped. */
export function trimChat(chat: ChatState): ChatState {
  const cached = trimmed.get(chat)
  if (cached) return cached
  const out = { ...chat, busy: false, items: chat.items.slice(-CHAT_ITEMS).map(trimItem) }
  trimmed.set(chat, out)
  return out
}

function trimItem(it: ChatItem): ChatItem {
  if (it.type === 'tool') return { ...it, call: trimCall(it.call) }
  if (it.type === 'permission') return { ...it, request: { ...it.request, toolCall: trimCall(it.request.toolCall) } }
  return it
}

function trimCall(call: ToolCall): ToolCall {
  const cut = (s?: string) => (s && s.length > TEXT_LIMIT ? `${s.slice(0, TEXT_LIMIT)}\n…` : s)
  return {
    ...call,
    input: cut(call.input),
    output: cut(call.output),
    diffs: call.diffs?.filter((d) => d.oldText.length + d.newText.length <= DIFF_LIMIT),
  }
}

// ── Fitting a session under the size limit (docs/design/session-size.md) ──

/** The largest session Go stores (restore.MaxSize; a Go test checks they are equal). */
export const SESSION_LIMIT = 4 << 20
/** What the frontend fits to: the margin covers redaction, which can make a string a little longer. */
export const SESSION_BUDGET = SESSION_LIMIT - (256 << 10)

const TERMINAL_LINES = 100
const LEVELS = [
  { items: 50, text: 2_000 },
  { items: 10, text: 500 },
  { items: 0, text: 0 },
] as const

/** What fitting removed; absent when nothing was. */
export interface Fitted {
  chats: number
  terminals: number
}

/** The length of s encoded as UTF-8, without encoding it. */
export function utf8Length(s: string): number {
  let n = s.length
  for (let i = 0; i < s.length; i++) {
    const c = s.charCodeAt(i)
    if (c < 0x80) continue
    if (c < 0x800) n += 1
    else if (c >= 0xd800 && c <= 0xdbff && i + 1 < s.length && (s.charCodeAt(i + 1) & 0xfc00) === 0xdc00) {
      n += 2 // a surrogate pair: 2 units, 4 bytes
      i++
    } else n += 2
  }
  return n
}

const jsonSize = (v: unknown) => utf8Length(JSON.stringify(v))

// Chat states are immutable (trimChat and chatAtLevel cache theirs), so the size of a transcript is
// measured once per state: an autosave stringifies only the chats that changed since the last one.
const chatSizes = new WeakMap<ChatState, number>()
function chatSize(chat: ChatState): number {
  let n = chatSizes.get(chat)
  if (n === undefined) chatSizes.set(chat, (n = jsonSize(chat)))
  return n
}

/** The size of tab as JSON in bytes; a chat's transcript is measured from the cache. */
export function tabSize(tab: SavedTab): number {
  if (tab.kind !== 'chat') return jsonSize(tab)
  // The transcript stands in as 0 (one byte) and is added from the cache: key order and the rest are unchanged.
  return jsonSize({ ...tab, chat: { ...tab.chat, chat: 0 } }) - 1 + chatSize(tab.chat.chat)
}

/** What fitSnapshot gives: the snapshot to save, its size, and its JSON when that is at most the limit. */
export interface Fit {
  snap: Snapshot
  /** Bytes of JSON (UTF-8). */
  size: number
  /** JSON.stringify(snap), made once; absent when size is over the limit (it would not be sent). */
  json?: string
  fitted?: Fitted
}

/**
 * Returns snap shortened to at most budget bytes of JSON, or its shortest form when that is still over.
 * Only replay is shortened, in a fixed order that loses the least first: terminal scrollback to its last
 * lines, chats' older items and long text (two levels), terminal scrollback dropped, chats' items dropped.
 * Chats go from settled, to dormant (ids in `dormant`), to the others, the active tab's last. Tabs, drafts
 * and everything else are never changed. snap is not mutated; under the budget it is returned as it is.
 * The size is added up per tab (transcripts measured once per chat state); the whole snapshot is
 * stringified once, for `json`, and only when its size is at most limit (default: budget).
 */
export function fitSnapshot(snap: Snapshot, budget: number, dormant: ReadonlySet<string> = new Set(), limit = budget): Fit {
  const tabs = [...snap.tabs]
  const sizes = tabs.map(tabSize)
  // Everything but the tabs (and the commas between them), measured once.
  const rest = jsonSize({ ...snap, tabs: [], fitted: undefined }) + Math.max(0, tabs.length - 1)
  let total = rest + sizes.reduce((a, b) => a + b, 0)
  const done = (out: Snapshot, size: number, fitted?: Fitted): Fit => ({
    snap: out,
    size,
    ...(size <= limit ? { json: JSON.stringify(out) } : {}),
    ...(fitted ? { fitted } : {}),
  })
  if (total <= budget) return done(snap, total)

  const terms = new Set<number>()
  const chats = new Set<number>()
  const fittedSize = () => (terms.size || chats.size ? utf8Length(`,"fitted":${JSON.stringify({ chats: chats.size, terminals: terms.size })}`) : 0)
  const fits = () => total + fittedSize() <= budget
  const replace = (i: number, tab: SavedTab, changed: Set<number>) => {
    const size = tabSize(tab)
    total += size - sizes[i]
    sizes[i] = size
    tabs[i] = tab
    changed.add(i)
  }

  const terminalIdx = tabs.flatMap((t, i) => (t.kind === 'terminal' ? [i] : []))
  const chatIdx = chatOrder(snap, dormant)
  const cutTerminals = (cut: (output: string) => string): boolean => {
    for (const i of terminalIdx) {
      const t = tabs[i] as Extract<SavedTab, { kind: 'terminal' }>
      const output = cut(t.output)
      if (output !== t.output) replace(i, { ...t, output }, terms)
      if (fits()) return true
    }
    return false
  }
  const cutChats = (level: number): boolean => {
    for (const i of chatIdx) {
      const orig = snap.tabs[i] as Extract<SavedTab, { kind: 'chat' }>
      const t = tabs[i] as Extract<SavedTab, { kind: 'chat' }>
      const chat = chatAtLevel(orig.chat.chat, level)
      if (chat !== t.chat.chat) {
        // "messages" once items were left out (here or in an earlier save), "details" when only long text and diffs were cut.
        const dropped = orig.chat.shortened === 'messages' || chat.items.length < orig.chat.chat.items.length
        replace(i, { ...t, chat: { ...t.chat, chat, shortened: dropped ? 'messages' : 'details' } }, chats)
      }
      if (fits()) return true
    }
    return false
  }
  // Steps run in order until the session fits (each also checks before its first change).
  void (cutTerminals(lastLines) || cutChats(0) || cutChats(1) || cutTerminals(() => '') || cutChats(2))
  if (!terms.size && !chats.size) return done(snap, total)
  const fitted: Fitted = { chats: chats.size, terminals: terms.size }
  return done({ ...snap, tabs, fitted }, total + fittedSize(), fitted)
}

/** Indexes of the chat tabs, from the one whose replay matters least to the active one. */
function chatOrder(snap: Snapshot, dormant: ReadonlySet<string>): number[] {
  const rank = (t: SavedTab, i: number) => {
    if (t.kind !== 'chat') return -1
    if (i === snap.active) return 3
    if (t.settled) return 0
    return dormant.has(t.chat.id) ? 1 : 2
  }
  return snap.tabs
    .map((t, i) => ({ i, r: rank(t, i) }))
    .filter((x) => x.r >= 0)
    .sort((a, b) => a.r - b.r || a.i - b.i)
    .map((x) => x.i)
}

function lastLines(output: string): string {
  let at = output.length
  for (let n = 0; n < TERMINAL_LINES; n++) {
    at = output.lastIndexOf('\n', at - 1)
    if (at < 0) return output
  }
  return output.slice(at + 1)
}

// Like trimChat: chat states are immutable, so a shortened copy stays valid as long as its chat lives.
const levels = new WeakMap<ChatState, ChatState[]>()

/** chat with its transcript shortened to level (0–2 in LEVELS); the same object when nothing changed. */
export function chatAtLevel(chat: ChatState, level: number): ChatState {
  let cached = levels.get(chat)
  if (!cached) levels.set(chat, (cached = []))
  if (cached[level]) return cached[level]
  const { items: keep, text } = LEVELS[level]
  const cut = (s: string) => (s.length > text ? `${s.slice(0, text)}\n…` : s)
  const cutOpt = (s?: string) => (s === undefined ? s : cut(s))
  const call = (c: ToolCall): ToolCall => ({ ...c, input: cutOpt(c.input), output: cutOpt(c.output), diffs: undefined })
  const shorten = (it: ChatItem): ChatItem => {
    switch (it.type) {
      case 'user':
        return { ...it, text: cut(it.text), attachments: it.attachments.map((a) => (a.text === undefined ? a : { ...a, text: cut(a.text) })) }
      case 'assistant':
      case 'thought':
      case 'error':
        return { ...it, text: cut(it.text) }
      case 'tool':
        return { ...it, call: call(it.call) }
      case 'permission':
        return { ...it, request: { ...it.request, toolCall: call(it.request.toolCall) } }
      case 'end':
        return it
    }
  }
  const items = keep ? chat.items.slice(-keep).map((it) => (unchanged(it, text) ? it : shorten(it))) : []
  const same = items.length === chat.items.length && items.every((it, i) => it === chat.items[i])
  const out = same ? chat : { ...chat, items }
  cached[level] = out
  return out
}

/** Whether shortening it to text characters (and dropping diffs) would leave it as it is. */
function unchanged(it: ChatItem, text: number): boolean {
  const short = (s?: string) => s === undefined || s.length <= text
  const call = (c: ToolCall) => short(c.input) && short(c.output) && !c.diffs?.length
  switch (it.type) {
    case 'user':
      return short(it.text) && it.attachments.every((a) => short(a.text))
    case 'assistant':
    case 'thought':
    case 'error':
      return short(it.text)
    case 'tool':
      return call(it.call)
    case 'permission':
      return call(it.request.toolCall)
    case 'end':
      return true
  }
}
