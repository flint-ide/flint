import { createStore } from '../lib/store'
import * as Chat from '../../bindings/flint/agentchatapi'
import { EventsOn } from '../wails/runtime'
import { agentsession } from '../wails/models'
import { errorMessage } from '../api/backend'
import {
  addUserMessage,
  answerPermission,
  applyEvent,
  applyEvents,
  emptyChat,
  imageIds,
  messageOfTurn,
  settleItems,
  showsImage,
  withImageCopies,
  type AgentEvent,
  type Attachment,
  type ChatItem,
  type ChatState,
} from '../lib/agentReducer'
import { showToast } from './dialog'
import { createDraftReporter, draftFlags } from '../lib/draftReport'
import { createEventHold } from '../lib/eventHold'
import { createReorderer, type Reorderer } from '../lib/reorder'
import type { SavedChat, Shortened } from '../lib/sessionSnapshot'
import { useEditor } from './editor'
import { loadAgentDefs } from './agentDefs'
import { savedEngine, type ProfileInfo } from '../lib/agentDefs'
import { chatSignalled, setChatNoter, tabClosed } from './alerts'
import { createChatAnnouncer } from '../lib/chatAnnouncer'
import { liveState, mergeQuestions, type OpenQuestion } from '../lib/agentQuestions'
import { startErrorText } from '../lib/startError'

export interface ChatSession {
  id: string
  /** The name the user picked (a native, custom or defined agent). */
  agent: string
  /** The program behind it ("claude", "codex", a custom agent's id); '' for a chat saved before definitions: resolved from the name. */
  engine: string
  cwd: string
  model?: string
  chat: ChatState
  draft: string
  attachments: Attachment[]
  /** About the pictures of the message being written: scaled down, or not taken by this agent. */
  imageNotes?: string[]
  /** Restored after a restart: the agent is reconnected on the next message. */
  dormant?: boolean
  /** How its saved transcript was shortened to fit the session file; the chat says so (lib/sessionSnapshot.ts, fitSnapshot). */
  shortened?: Shortened
  /** The chat whose agent started this one (start_agent); its turn ends are told to that parent, not to the user. */
  parent?: string
  /** What a defined agent's chat may do (SessionInfo.profile); absent for none, or not known yet for a restored chat. */
  profile?: ProfileInfo
  /** Set when its agent runs in the OS sandbox (agentTasks.sandbox); none means it is not confined. */
  sandbox?: agentsession.SandboxView
  /** Set when the chat runs without a sandbox because the user allowed that on Windows (SessionInfo.unconfined); the settings not enforced for it are in unconfinedNotes. */
  unconfined?: string
  unconfinedNotes?: string[]
}

interface AgentChatState {
  agents: string[]
  sessions: Record<string, ChatSession>
  order: string[]
  starting: string | null
  policy: agentsession.Policy | null

  load: () => Promise<void>
  start: (agent: string, cwd: string) => Promise<string | null>
  /**
   * Adds a chat Go opened (this window's own Start, or another agent's
   * start_agent) and its tab. Ids it already has are ignored. With
   * `background` the tab opens without taking focus.
   */
  adopt: (info: agentsession.SessionInfo, opts?: { background?: boolean; parent?: string }) => void
  /** Adds the chat Go opened as a copy of `from` up to the message of `turn`; the message is its draft. */
  adoptCopy: (info: agentsession.SessionInfo, from: string, turn: string) => Promise<void>
  send: (id: string) => Promise<void>
  cancel: (id: string) => void
  respond: (id: string, requestId: string, optionId: string, optionName: string) => Promise<void>
  stop: (id: string) => Promise<void>
  setDraft: (id: string, draft: string) => void
  attach: (id: string, a: Attachment) => void
  detach: (id: string, index: number) => void
  /** Says something about the pictures of the message being written; '' clears it, `keep` leaves what was said before. */
  setImageNote: (id: string, note: string, keep?: boolean) => void
  setPolicy: (p: agentsession.Policy) => Promise<void>
  /** Re-creates a chat from a snapshot without starting its agent. */
  restore: (saved: SavedChat) => void
}

/** Lines about pictures shown at once: more are old news. */
const MAX_NOTES = 3

/** Dock tab id of a chat session (terminals and chats share the right dock). */
export const chatTabId = (sessionId: string) => `chat:${sessionId}`

// A resumed conversation keeps its id, but if the agent hands back a new one (or a
// fresh session replaces one that could not be resumed) the chat keeps its local id:
// calls go to remoteId(local), events are routed back through localId(remote).
const remoteIds = new Map<string, string>()
const localIds = new Map<string, string>()
const remoteId = (id: string) => remoteIds.get(id) ?? id
const localId = (id: string) => localIds.get(id) ?? id
/** The agent's session id of a chat, for Go calls about it (store/usage.ts). */
export const chatRemoteId = remoteId
/** The chat a Go event about an agent session belongs to. */
export const chatLocalId = localId

function link(local: string, remote: string): void {
  if (local === remote) return
  remoteIds.set(local, remote)
  localIds.set(remote, local)
}

export const useAgentChat = createStore<AgentChatState>((set, get) => ({
  agents: [],
  sessions: {},
  order: [],
  starting: null,
  policy: null,

  load: async () => {
    try {
      // The definitions for labels and Settings, the agents that can start (Go reads the
      // definition files once in each call).
      const [, agents, policy] = await Promise.all([loadAgentDefs(), Chat.Agents(), Chat.Policy()])
      set({ agents: agents ?? [], policy })
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  },

  start: async (agent, cwd) => {
    set({ starting: agent })
    try {
      const info = await Chat.Start(agent, cwd)
      // The "chat:opened" event Go emits for this chat may have been adopted
      // already; adopt ignores ids it has, so there is one tab either way.
      get().adopt(info)
      return info.id
    } catch (err) {
      showToast(startErrorText(agent, errorMessage(err)), 'error')
      return null
    } finally {
      set({ starting: null })
    }
  },

  adopt: (info, opts) => {
    if (get().sessions[chatLocalId(info.id)]) return
    const session: ChatSession = {
      id: info.id, agent: info.agent, engine: info.engine, cwd: info.cwd, model: info.model, chat: emptyChat, draft: '', attachments: [],
      ...(opts?.parent ? { parent: opts.parent } : {}),
      ...(info.profile ? { profile: info.profile } : {}),
      ...(info.sandbox ? { sandbox: info.sandbox } : {}),
      ...(info.unconfined ? { unconfined: info.unconfined, unconfinedNotes: info.unconfinedNotes ?? [] } : {}),
    }
    set((s) => ({ sessions: { ...s.sessions, [info.id]: session }, order: [...s.order, info.id] }))
    useEditor.getState().openChat(info.id, session.agent, opts?.background)
  },

  adoptCopy: async (info, from, turn) => {
    const source = get().sessions[from]
    const found = source && messageOfTurn(source.chat.items, turn)
    const before = found && (await ownImages(info.id, found))
    get().adopt(info)
    if (!before) return
    update(info.id, (cs) => ({
      ...cs, chat: { ...emptyChat, items: before.earlier }, draft: before.message.text, attachments: before.message.attachments,
      ...(source.shortened ? { shortened: source.shortened } : {}),
    }))
  },

  send: async (id) => {
    if (!canSend(get().sessions[id]) || !(await imagesTaken(id))) return
    const s = get().sessions[id]
    if (!canSend(s)) return // sent or closed while the agent was asked
    const text = s.draft.trim()
    const attachments = s.attachments
    update(id, (cs) => ({ ...cs, draft: '', attachments: [], imageNotes: undefined, chat: addUserMessage(cs.chat, text, attachments) }))
    try {
      if (s.dormant) await wake(s)
      await Chat.Prompt(remoteId(id), text, attachments.map((a) => agentsession.Attachment.createFrom(a)))
    } catch (err) {
      update(id, (cs) => ({
        ...cs,
        chat: applyEvent(applyEvent(cs.chat, { sessionId: id, kind: 'error', text: errorMessage(err) }), {
          sessionId: id, kind: 'turn_end', stopReason: 'error',
        }),
      }))
    }
  },

  cancel: (id) => void Chat.Cancel(remoteId(id)).catch((err) => showToast(errorMessage(err), 'error')),

  respond: async (id, requestId, optionId, optionName) => {
    update(id, (cs) => ({ ...cs, chat: answerPermission(cs.chat, requestId, optionName) }))
    try {
      await Chat.Respond(remoteId(id), requestId, optionId)
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  },

  stop: async (id) => {
    useEditor.getState().closeTab(chatTabId(id))
    if (!get().sessions[id]?.dormant) await Chat.Stop(remoteId(id)).catch(() => undefined)
    // Pictures the user attached are under the chat's own id, those of tools under its agent's.
    void Chat.ForgetImages([...new Set([id, remoteId(id)])]).catch(() => undefined)
    deliverAgent?.forget(remoteId(id))
    announcer.forget(id)
    tabClosed(chatTabId(id))
    localIds.delete(remoteId(id))
    remoteIds.delete(id)
    set((s) => {
      const { [id]: _gone, ...sessions } = s.sessions
      return { sessions, order: s.order.filter((x) => x !== id) }
    })
  },

  setDraft: (id, draft) => update(id, (cs) => ({ ...cs, draft })),

  attach: (id, a) =>
    update(id, (cs) =>
      cs.attachments.some((x) => (a.image || x.image ? x.image?.id === a.image?.id : x.path === a.path && x.startLine === a.startLine && x.endLine === a.endLine))
        ? cs
        : { ...cs, attachments: [...cs.attachments, a] },
    ),

  detach: (id, index) => {
    const s = get().sessions[id]
    const image = s?.attachments[index]?.image
    if (!s) return
    update(id, (cs) => ({ ...cs, attachments: cs.attachments.filter((_, i) => i !== index), ...(image ? { imageNotes: undefined } : {}) }))
    // The same picture sent earlier is one file with this one.
    if (image && !showsImage(s.chat, image.id)) void Chat.RemoveImage(image.id).catch(() => undefined)
  },

  setImageNote: (id, note, keep) =>
    update(id, (cs) => ({ ...cs, imageNotes: [...(keep ? (cs.imageNotes ?? []).filter((n) => n !== note) : []), ...(note ? [note] : [])].slice(-MAX_NOTES) })),

  restore: (saved) => {
    if (get().sessions[saved.id]) return
    // An unknown value (a file written by hand) reads as the stronger note.
    const shortened: Shortened | undefined = saved.shortened === 'details' ? 'details' : saved.shortened ? 'messages' : undefined
    const session: ChatSession = { ...saved, shortened, engine: savedEngine(saved), chat: settle(saved.chat), attachments: [], dormant: true }
    set((s) => ({ sessions: { ...s.sessions, [saved.id]: session }, order: [...s.order, saved.id] }))
    useEditor.getState().openChat(saved.id, saved.agent, true)
    scheduleSync() // it may still be open in Go, waiting for an answer
  },

  setPolicy: async (p) => {
    set({ policy: p })
    try {
      await Chat.SetPolicy(p)
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  },
}))

/** What another chat says, with copies of its pictures in chat id: each chat deletes its own when it is closed. */
export async function ownImages<T extends { message: ChatItem; earlier: ChatItem[] }>(id: string, said: T): Promise<T> {
  const ids = imageIds([said.message, ...said.earlier])
  if (ids.length === 0) return said
  // Without copies (a full disk) the chat still opens, and shows them as long as the first keeps them.
  const copies = await Chat.CopyImages(id, ids).catch(() => ({}))
  return { ...said, message: withImageCopies([said.message], copies)[0], earlier: withImageCopies(said.earlier, copies) }
}

/** A message can go: something was written or a picture is attached, and the agent is idle. */
export function canSend(s: ChatSession | undefined): s is ChatSession {
  return !!s && !s.chat.busy && (s.draft.trim() !== '' || s.attachments.some((a) => a.image))
}

/** Chats whose agent is being asked about pictures: a second Enter must not send twice. */
const asking = new Set<string>()

/**
 * Whether the message may go with its pictures. A restored chat is reconnected
 * first: only then its agent can say. A refusal is told in the message box, which
 * keeps the message.
 */
async function imagesTaken(id: string): Promise<boolean> {
  const s = useAgentChat.getState().sessions[id]
  if (!s?.attachments.some((a) => a.image)) return true
  if (asking.has(id)) return false
  asking.add(id)
  const note = useAgentChat.getState().setImageNote
  try {
    if (s.dormant) {
      note(id, `Reconnecting ${s.agent}…`)
      await wake(s)
    }
    const why = await Chat.RefusesImages(remoteId(id))
    note(id, why && `${why}. Remove the image to send the message.`)
    return !why
  } catch (err) {
    note(id, `Not sent: ${errorMessage(err)}`)
    return false
  } finally {
    asking.delete(id)
  }
}

/**
 * Reconnects a restored chat: resumes the agent's conversation, or starts a new
 * one (and says so) when the agent cannot find it any more.
 */
async function wake(s: ChatSession): Promise<void> {
  let info: agentsession.SessionInfo
  try {
    info = await Chat.Resume(s.agent, s.cwd, s.id, s.engine)
  } catch (err) {
    info = await Chat.Start(s.agent, s.cwd)
    update(s.id, (cs) => ({
      ...cs,
      chat: applyEvent(cs.chat, {
        sessionId: s.id,
        kind: 'error',
        text: `Could not resume the earlier conversation (${errorMessage(err)}); continuing in a new one that does not see the messages above.`,
      }),
    }))
  }
  link(s.id, info.id)
  // What the agent runs in now, not what it ran in before the restart.
  update(s.id, (cs) => ({ ...cs, dormant: false, engine: info.engine || cs.engine, model: info.model || cs.model, profile: info.profile ?? undefined, sandbox: info.sandbox ?? undefined, unconfined: info.unconfined || undefined, unconfinedNotes: info.unconfinedNotes ?? undefined }))
}

/**
 * Brings the chats in line with Go (lib/agentQuestions.ts): a restored chat Go still has open is live again (no
 * "Restored after restart", busy as Go says), and the open permission questions show with their buttons, also
 * those asked while no page listened.
 */
async function syncWithGo(): Promise<void> {
  let live: { id: string; busy: boolean }[]
  let questions: OpenQuestion[]
  try {
    ;[live, questions] = await Promise.all([Chat.Live(), Chat.Questions()])
  } catch {
    return // an older Go, or none: nothing to restore
  }
  flushEvents()
  useAgentChat.setState((st) => {
    let sessions = st.sessions
    for (const [id, cs] of Object.entries(st.sessions)) {
      const remote = remoteId(id)
      let next = cs
      if (cs.dormant) {
        const chat = liveState(cs.chat, live ?? [], remote)
        if (chat) next = { ...next, dormant: false, chat }
      }
      if (!next.dormant) {
        const chat = mergeQuestions(next.chat, remote, questions ?? [])
        if (chat !== next.chat) next = { ...next, chat }
      }
      if (next !== cs) sessions = { ...sessions, [id]: next }
    }
    return sessions === st.sessions ? {} : { sessions }
  })
}

let syncTimer: ReturnType<typeof setTimeout> | undefined
function scheduleSync(): void {
  clearTimeout(syncTimer)
  syncTimer = setTimeout(() => void syncWithGo(), 50)
}

/** A restored transcript is idle: nothing runs and unanswered questions expired. */
function settle(chat: ChatState): ChatState {
  return { ...chat, busy: false, items: settleItems(chat.items) }
}

function update(id: string, fn: (s: ChatSession) => ChatSession): void {
  // Local changes (the user's message, an answer, an error) go after the events
  // received before them.
  flushEvents()
  useAgentChat.setState((st) => {
    const cur = st.sessions[id]
    if (!cur) return {}
    const next = fn(cur)
    return next === cur ? {} : { sessions: { ...st.sessions, [id]: next } }
  })
}

// Agents stream a few events per token. Applying each in its own setState re-renders
// the chat and copies its transcript per token, so events wait in a per-session queue
// (in arrival order) and are applied together once per frame. The timer covers a
// hidden window, where animation frames stop.
const FLUSH_FALLBACK_MS = 100
const queued = new Map<string, AgentEvent[]>()
let pendingFlush: { frame: number; timer: ReturnType<typeof setTimeout> } | null = null

function enqueue(id: string, e: AgentEvent): void {
  if (adopting.offer(id, e)) return
  announce(id, e)
  const q = queued.get(id)
  if (q) q.push(e)
  else queued.set(id, [e])
  pendingFlush ??= { frame: requestAnimationFrame(flushEvents), timer: setTimeout(flushEvents, FLUSH_FALLBACK_MS) }
}

/** Which chats are in a turn, and what their events mean for the user. */
const announcer = createChatAnnouncer()

/** Tells the attention model what an event of a chat means for the user (lib/chatAnnouncer.ts). */
function announce(id: string, e: AgentEvent): void {
  const signals = announcer.event(id, e, () => {
    const session = useAgentChat.getState().sessions[id]
    if (!session) return null
    const tab = chatTabId(id)
    const title = useEditor.getState().tabs.find((t) => t.id === tab)?.title ?? session.agent
    return { agent: session.agent, cwd: session.cwd, title, parent: session.parent }
  })
  if (signals.length) chatSignalled(signals)
}

/** Shows a line of Flint's in a chat (a notice that did not arrive, a first message that failed): only in the window. */
function noteInChat(tab: string, text: string): void {
  if (!tab.startsWith('chat:')) return
  const id = chatLocalId(tab.slice('chat:'.length))
  update(id, (cs) => ({ ...cs, chat: applyEvent(cs.chat, { sessionId: id, kind: 'error', text }) }))
}

/** Applies every queued event in one store update. */
function flushEvents(): void {
  if (pendingFlush) {
    cancelAnimationFrame(pendingFlush.frame)
    clearTimeout(pendingFlush.timer)
    pendingFlush = null
  }
  if (queued.size === 0) return
  const batch = [...queued]
  queued.clear()
  useAgentChat.setState((st) => {
    let sessions = st.sessions
    for (const [id, events] of batch) {
      const cur = sessions[id]
      if (!cur) continue // closed meanwhile
      const chat = applyEvents(cur.chat, events)
      if (chat !== cur.chat) sessions = { ...sessions, [id]: { ...cur, chat } }
    }
    return sessions === st.sessions ? {} : { sessions }
  })
}

/** Set once subscribed; stop() releases a closed chat's ordering state. */
let deliverAgent: Reorderer<AgentEvent> | null = null

/** Mirrors Go's ChatOpened (an event payload, so not generated by Wails). */
interface ChatOpened {
  info: agentsession.SessionInfo
  parent: string
  taskId: string
  role: string
  background: boolean
}

/**
 * Shows a task's folder in the window (store/agentTasks.ts sets it; that store
 * imports this one, so it cannot be imported here).
 */
let showTaskFolder: ((path: string) => Promise<boolean>) | null = null
export function setTaskFolderOpener(fn: (path: string) => Promise<boolean>): void {
  showTaskFolder = fn
}

/** Events of chats whose folder is being opened before they are adopted; replayed after. */
const adopting = createEventHold<AgentEvent>(2000)

/**
 * A chat Go opened. When it belongs to a task, its folder is shown first (as the
 * Open action does), so the tab is not left without its project. Events that
 * arrive meanwhile wait and are applied after the chat is adopted.
 */
async function chatOpened(e: ChatOpened): Promise<void> {
  const open = showTaskFolder
  const opts = { background: e.background, parent: e.parent }
  if (!e.taskId || !open || useAgentChat.getState().sessions[chatLocalId(e.info.id)]) {
    useAgentChat.getState().adopt(e.info, opts)
    return
  }
  adopting.begin(e.info.id)
  try {
    await open(e.info.cwd).catch(() => false) // a folder that cannot be shown must not lose the chat
  } finally {
    useAgentChat.getState().adopt(e.info, opts)
    for (const ev of adopting.end(e.info.id)) enqueue(chatLocalId(e.info.id), ev)
  }
}

let subscribed = false
export function subscribeAgentChatEvents(): void {
  if (subscribed) return
  subscribed = true
  setChatNoter(noteInChat)
  // An event without a kind only fills its place in the order (Go: agentEvent).
  const deliver = createReorderer<AgentEvent>((id, e) => { if (e.kind) enqueue(localId(id), e) })
  deliverAgent = deliver
  EventsOn('agent:event', (e: AgentEvent) => deliver(e.sessionId, e))
  EventsOn('chat:opened', (e: ChatOpened) => void chatOpened(e))
  // An open permission question came or went (Go keeps them): a chat restored here shows it.
  EventsOn('chat:questions', scheduleSync)
  // Go refuses another agent's message to a chat while the user has a draft in it.
  const drafts = createDraftReporter((id, open) => {
    Chat.DraftChanged(remoteId(id), open).catch(() => undefined) // a chat Go does not know has nothing to guard
  })
  useAgentChat.subscribe((st, prev) => {
    if (st.sessions !== prev.sessions) drafts.update(draftFlags(st.sessions))
  })
  void useAgentChat.getState().load()
  scheduleSync()
}
