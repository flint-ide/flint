// The remote workspace tab's logic (docs/design/remote-workspaces.md, "Frontend"):
// a folder on a configured machine, whose workflow runs, agent tasks and chats
// run in the headless Flint daemon there. Pure, so it is testable with
// node:test; Go owns the connection and every decision (trust, approval).
import { addUserMessage, applyEvents, emptyChat, type AgentEvent, type ChatItem, type ChatState } from './agentReducer'

/** The tab kind (ContributedTab.view). */
export const REMOTE_WORKSPACE_VIEW = 'remote-workspace'

export type LinkState = 'idle' | 'connecting' | 'connected' | 'reconnecting' | 'failed' | 'closed'

/** How a failed attempt is told apart (Go: remote.Kind… of DaemonError). */
export type ErrorKind = '' | 'ssh' | 'no-daemon' | 'too-old' | 'refused' | 'protocol' | 'other'

/** The workspace link as Go reports it (machine:workspace). */
export interface WorkspaceStatus {
  id: string
  name: string
  state: LinkState
  kind: ErrorKind | string
  error: string
  stderr: string
  attempt: number
  retryInSeconds: number
  version: string
}

/** A folder the machine's daemon serves. */
export interface RemoteFolder {
  path: string
  name: string
  trusted: boolean
}

/** What a remote workspace tab keeps in the session: where it is, never what it shows. */
export interface RemoteTabData {
  machine: string
  /** '' while the tab still picks a folder of the machine; '' machine: picking a machine. */
  folder: string
}

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)

/** The data of a saved or opened tab, or null when it is not one. */
export function coerceTabData(v: unknown): RemoteTabData | null {
  if (!isObject(v)) return null
  const machine = typeof v.machine === 'string' ? v.machine : ''
  const folder = typeof v.folder === 'string' ? v.folder : ''
  if (folder !== '' && machine === '') return null
  return { machine, folder }
}

/** The key that makes a second Open of the same workspace show the first tab. */
export const remoteTabKey = (machine: string, folder: string): string => `${machine}\u0000${folder}`

const baseName = (path: string): string => path.replace(/\/+$/, '').split('/').pop() || path

/** The tab's title: "<machine> ▸ <folder name>". */
export function workspaceTitle(machineName: string, folder: string): string {
  if (!machineName) return 'Open Remote Workspace'
  return folder ? `${machineName} ▸ ${baseName(folder)}` : `${machineName} ▸ folders`
}

// ---------- the connection ----------

export type Tone = 'busy' | 'error' | 'quiet'

export interface Banner {
  text: string
  tone: Tone
  /** The Retry button is offered. */
  retry: boolean
}

/**
 * The banner above the tab: null while connected. A dropped connection shows as
 * such, with ssh's message and the wait before the next try; a failed attempt
 * has a Retry; a restored tab says it is not connected until the user asks.
 */
export function workspaceBanner(status: WorkspaceStatus | undefined): Banner | null {
  const state = status?.state ?? 'idle'
  switch (state) {
    case 'connected':
      return null
    case 'connecting':
      return { text: 'connecting…', tone: 'busy', retry: false }
    case 'reconnecting': {
      const wait = (status?.retryInSeconds ?? 0) > 0 ? ` in ${status!.retryInSeconds} s` : ''
      return { text: `reconnecting${wait}…${status?.error ? ` (${status.error})` : ''}`, tone: 'busy', retry: false }
    }
    case 'failed':
      return { text: `connection failed: ${status?.error || 'unknown error'}`, tone: 'error', retry: true }
    default:
      return { text: 'Not connected', tone: 'quiet', retry: false }
  }
}

/** Whether buttons that act are enabled: only while connected, and nothing is queued for later. */
export const actionsEnabled = (status: WorkspaceStatus | undefined): boolean => status?.state === 'connected'

/** The status bar's line for a machine whose workspace needs attention; '' otherwise. */
export function workspaceLine(status: WorkspaceStatus | undefined): string {
  if (!status) return ''
  const name = status.name || status.id
  switch (status.state) {
    case 'connecting':
      return `${name}: connecting…`
    case 'reconnecting':
      return `${name}: reconnecting${status.retryInSeconds > 0 ? ` in ${status.retryInSeconds} s` : ''}…`
    case 'failed':
      return `${name}: connection failed: ${status.error}`
    default:
      return ''
  }
}

/** The headline of a failure by kind; Go's error text says the rest, with its hint. */
export function errorTitle(kind: string): string {
  switch (kind) {
    case 'ssh':
      return 'Cannot reach the machine'
    case 'no-daemon':
      return 'No Flint daemon runs on the machine'
    case 'too-old':
      return 'Flint on the machine cannot be used'
    case 'refused':
      return 'The machine refused this window'
    case 'protocol':
      return 'Flint on the machine and this Flint cannot talk'
    default:
      return 'The remote workspace could not be opened'
  }
}

/** Whether the install steps help with this kind of failure. */
export const showsInstallSteps = (kind: string): boolean => kind === 'too-old' || kind === 'no-daemon' || kind === 'refused'

// ---------- folders ----------

export interface FolderRow {
  path: string
  name: string
  /** "trusted" or "Restricted Mode on <machine>". */
  detail: string
  trusted: boolean
}

/** The folder picker's rows: each folder with the machine's own trust decision. */
export function folderRows(folders: readonly RemoteFolder[], machineName: string): FolderRow[] {
  return folders.map((f) => ({
    path: f.path,
    name: f.name || baseName(f.path),
    detail: f.trusted ? 'trusted' : `Restricted Mode on ${machineName}`,
    trusted: f.trusted,
  }))
}

// ---------- what to read again ----------

/** What a remote:changed says (Go: remoteproto.Changed). */
export interface Changed {
  runs?: boolean
  tasks?: boolean
  chats?: boolean
  questions?: boolean
  chatSeqs?: Record<string, number>
}

export interface Reads {
  runs: boolean
  tasks: boolean
  chats: boolean
  questions: boolean
  /** The open chat's transcript is read again. */
  transcript: boolean
}

/**
 * Which reads a change triggers. A chat's transcript is read again only when
 * the open chat has events past the number already shown; a chat the change
 * does not name does not touch it. The list of chats is read again for any
 * chat's new events, as their state shows there.
 */
export function readsFor(c: Changed, openChat: string, shown: number): Reads {
  const seq = openChat ? c.chatSeqs?.[openChat] : undefined
  return {
    runs: !!c.runs,
    tasks: !!c.tasks,
    // A chat's new events change its state in the list (working, waiting).
    chats: !!c.chats || (c.chatSeqs !== undefined && Object.keys(c.chatSeqs).length > 0),
    questions: !!c.questions,
    transcript: !!openChat && (seq !== undefined ? seq > shown : !!c.chats && c.chatSeqs === undefined),
  }
}

/** Every read, as after a reconnect: the tab reads everything again. */
export const readAll = (): Reads => ({ runs: true, tasks: true, chats: true, questions: true, transcript: true })

/** Two read sets as one: each read either wants. */
export const mergeReads = (a: Reads, b: Reads): Reads => ({
  runs: a.runs || b.runs,
  tasks: a.tasks || b.tasks,
  chats: a.chats || b.chats,
  questions: a.questions || b.questions,
  transcript: a.transcript || b.transcript,
})

const anyRead = (r: Reads): boolean => r.runs || r.tasks || r.chats || r.questions || r.transcript

/**
 * Runs a tab's read sets one at a time. A set asked for while one is in
 * flight waits, merged with every other set asked for meanwhile, and runs
 * once after it: however many remote:changed a machine sends, a tab has at
 * most one read set in flight and one waiting. The returned promise resolves
 * when a read set that covers the request has finished (run reports its own
 * errors; a failure does not stop the next set).
 */
export function readCoalescer(run: (r: Reads) => Promise<void>): (r: Reads) => Promise<void> {
  let busy = false
  let next: Reads | null = null
  let waiters: (() => void)[] = []
  const pump = async () => {
    busy = true
    while (next) {
      const r = next
      const done = waiters
      next = null
      waiters = []
      try {
        await run(r)
      } catch {
        // run shows its own errors
      }
      for (const w of done) w()
    }
    busy = false
  }
  return (r) => {
    if (!anyRead(r)) return Promise.resolve()
    return new Promise<void>((resolve) => {
      next = next ? mergeReads(next, r) : r
      waiters.push(resolve)
      if (!busy) void pump()
    })
  }
}

// ---------- a chat's transcript ----------

export interface Transcript {
  chat: ChatState
  /** The newest event number shown: the next read asks for the events after it. */
  last: number
  /** The machine has nothing from before its daemon started. */
  earlier: boolean
  /** Older entries were dropped here to keep the transcript within MAX_TRANSCRIPT_ITEMS / MAX_TRANSCRIPT_CHARS. */
  cut: boolean
}

export const emptyTranscript: Transcript = { chat: emptyChat, last: 0, earlier: false, cut: false }

/**
 * What a tab keeps of a remote chat's transcript: about what the daemon keeps
 * itself (2,000 events or 4 MiB), so a machine that keeps sending cannot grow
 * the tab without bound. Past it the oldest entries go and the tab says so.
 */
export const MAX_TRANSCRIPT_ITEMS = 2000
export const MAX_TRANSCRIPT_CHARS = 4 << 20

function itemSize(it: ChatItem): number {
  switch (it.type) {
    case 'user':
    case 'assistant':
    case 'thought':
    case 'error':
      return it.text.length + 16
    case 'tool': {
      const c = it.call
      let n = 16 + (c.title?.length ?? 0) + (c.input?.length ?? 0) + (c.output?.length ?? 0)
      for (const p of c.paths ?? []) n += p.length
      for (const d of c.diffs ?? []) n += d.path.length + d.oldText.length + d.newText.length
      return n
    }
    case 'permission':
      return 64 + JSON.stringify(it.request ?? '').length
    default:
      return 64
  }
}

/** Keeps the tail of the transcript within the bounds; cut says something was dropped. */
export function capTranscript(t: Transcript): Transcript {
  const items = t.chat.items
  let total = 0
  let from = items.length
  while (from > 0) {
    const size = itemSize(items[from - 1])
    if (items.length - from >= MAX_TRANSCRIPT_ITEMS || (from < items.length && total + size > MAX_TRANSCRIPT_CHARS)) break
    total += size
    from--
  }
  let kept = from === 0 ? items : items.slice(from)
  const last = kept.at(-1)
  // One entry larger than the bound (an answer streamed without end) keeps its end.
  if (kept.length === 1 && last && total > MAX_TRANSCRIPT_CHARS && 'text' in last && typeof last.text === 'string') {
    kept = [{ ...last, text: last.text.slice(-MAX_TRANSCRIPT_CHARS) } as ChatItem]
    from = Math.max(from, 1)
  }
  if (from === 0) return t
  return { ...t, chat: { ...t.chat, items: kept }, cut: true }
}

export const TRANSCRIPT_CUT_NOTE = 'older messages are not shown: this tab keeps only the latest part of the transcript'

/** What chat show answered (Go: remoteproto.ChatEvents). */
export interface ChatEventsReply {
  events: AgentEvent[]
  last: number
  reset: boolean
  more: boolean
  earlier: boolean
}

/**
 * Applies a remote chat's events. A local chat adds the user's own messages
 * itself, so its reducer shows only another chat's `user_message`; a remote
 * transcript has no other source for them: what was typed on the machine (or
 * sent from here) is a message of the transcript.
 */
export function applyRemoteEvents(chat: ChatState, events: readonly AgentEvent[]): ChatState {
  let state = chat
  let run: AgentEvent[] = []
  const flush = () => {
    if (run.length > 0) state = applyEvents(state, run)
    run = []
  }
  for (const e of events) {
    if (e.kind === 'user_message' && !e.origin) {
      flush()
      state = addUserMessage(state, e.text ?? '', [])
    } else {
      run.push(e)
    }
  }
  flush()
  return state
}

/**
 * Merges a read of the transcript. A reset replaces what is shown (the events
 * between the last number and the oldest kept were dropped, or the daemon
 * restarted); otherwise only events newer than what is shown are added, so a
 * read that overlaps (after a reconnect) never shows an event twice.
 */
export function mergeTranscript(prev: Transcript, reply: ChatEventsReply): Transcript {
  const events = [...reply.events].sort((a, b) => (a.seq ?? 0) - (b.seq ?? 0))
  if (reply.reset) {
    return capTranscript({ chat: applyRemoteEvents(emptyChat, events), last: events.at(-1)?.seq ?? 0, earlier: reply.earlier, cut: false })
  }
  const fresh = events.filter((e) => (e.seq ?? 0) > prev.last)
  if (fresh.length === 0) return prev
  return capTranscript({
    chat: applyRemoteEvents(prev.chat, fresh),
    last: Math.max(prev.last, fresh.at(-1)?.seq ?? 0),
    earlier: prev.earlier || reply.earlier,
    cut: prev.cut,
  })
}

/**
 * Reads a chat's transcript until the machine has nothing more: a read is cut
 * at a size bound (`more`), and the next one continues from the last event
 * received. `read` asks for the events after a number. Bounded, so a machine
 * that keeps answering `more` cannot hold the tab: 16 reads of at most 1 MiB
 * cover the 4 MiB a daemon keeps of a chat several times over.
 */
export async function readTranscript(
  prev: Transcript,
  read: (after: number) => Promise<ChatEventsReply>,
  maxReads = 16,
): Promise<Transcript> {
  let t = prev
  for (let i = 0; i < maxReads; i++) {
    const reply = await read(t.last)
    const next = mergeTranscript(t, reply)
    const progressed = next !== t
    t = next
    if (!reply.more || !progressed) break
  }
  return t
}

export const EARLIER_NOTE = (machineName: string): string => `earlier messages are not available on ${machineName}`

// ---------- runs, tasks, questions ----------

export interface RunActions {
  approve: boolean
  retry: boolean
  sendBack: boolean
  stop: boolean
}

/** The buttons a run offers, from the actions the machine says are possible now. */
export function runActions(actions: readonly string[]): RunActions {
  return {
    approve: actions.includes('approve'),
    retry: actions.includes('retry'),
    sendBack: actions.includes('sendBack'),
    stop: actions.includes('stop'),
  }
}

const RUN_STATE: Record<string, string> = {
  running: 'Running', waiting: 'Waiting for you', failed: 'Failed', paused: 'Paused', done: 'Done', stopped: 'Stopped',
}

/** A run's state in the words of the local Workflows panel. */
export const runStateLabel = (state: string): string => RUN_STATE[state] ?? state

/** Whether a task can be stopped: its chats work or wait. */
export const taskStoppable = (state: string): boolean => state === 'working' || state === 'waiting'

/** A chat takes messages while it is open and neither working nor waiting for approval. */
export const chatAcceptsMessages = (live: boolean, state: string): boolean => live && state !== 'working' && state !== 'waiting'

/**
 * The only two answers a remote permission question offers: Allow once and
 * Deny, whatever options the agent sent. "Always" is the machine's own decision.
 */
export const QUESTION_BUTTONS = ['Allow once…', 'Deny'] as const

/** The machines that have a remote workspace tab (a folder picker of a machine counts) among tabs. */
export function machinesWithTabs(tabs: readonly { kind: string; view?: string; data?: unknown }[]): Set<string> {
  const out = new Set<string>()
  for (const t of tabs) {
    if (t.kind !== 'contrib' || t.view !== REMOTE_WORKSPACE_VIEW) continue
    const d = coerceTabData(t.data)
    if (d && d.machine) out.add(d.machine)
  }
  return out
}

/** The machines that had a tab in before and have none in after: their links are no longer needed. */
export function machinesWithoutTabs(before: ReadonlySet<string>, after: ReadonlySet<string>): string[] {
  return [...before].filter((m) => !after.has(m))
}
