// "Since you last looked": tells Go when the user leaves a chat or a run that
// may work on, and when they look at it again, and keeps what Go says
// happened meanwhile (away_state.go, internal/features/workflows/away.go).
import * as Chat from '../../bindings/flint/agentchatapi'
import { createLooks, type Since } from '../lib/since'
import { createStore } from '../lib/store'
import { chatRemoteId, chatTabId, useAgentChat } from './agentChat'
import { useAlerts } from './alerts'
import { useEditor } from './editor'

/** What happened in a tab since the user last looked at it, by tab id. */
export const useSince = createStore<{ since: Record<string, Since> }>(() => ({ since: {} }))

/** The line goes: the user closed it, left the tab or started something new there. */
export const dropSince = (tab: string): void =>
  useSince.setState((s) => {
    if (!(tab in s.since)) return {}
    const { [tab]: _, ...since } = s.since
    return { since }
  })

/** A kind of tab the user can leave while it works. */
export interface Leavable {
  /** Go's id of what the tab shows, '' for a tab of another kind or one Go does not work on. */
  idOf: (tab: string) => string
  left: (id: string) => Promise<unknown>
  back: (id: string) => Promise<Since | null>
}

const kinds: Leavable[] = []

/** Adds a kind of tab (a feature's); returns the undo. */
export function addLeavable(kind: Leavable): () => void {
  kinds.push(kind)
  return () => void kinds.splice(kinds.indexOf(kind), 1)
}

const lookedAt = (): string => (useAlerts.getState().attention.front ? (useEditor.getState().activeId ?? '') : '')

function find(tab: string): { id: string; kind: Leavable } | null {
  for (const kind of kinds) {
    const id = kind.idOf(tab)
    if (id) return { id, kind }
  }
  return null
}

const looks = createLooks(
  {
    left: (tab) => {
      const t = find(tab)
      dropSince(tab)
      if (t) void t.kind.left(t.id).catch(() => undefined) // a convenience: nothing is said then
    },
    back: (tab) => {
      const t = find(tab)
      if (!t) return
      void t.kind.back(t.id).then(
        (s) => s && lookedAt() === tab && useSince.setState((st) => ({ since: { ...st.since, [tab]: s } })),
        () => undefined,
      )
    },
  },
  { set: (fn, ms) => setTimeout(fn, ms), clear: (t) => clearTimeout(t as ReturnType<typeof setTimeout>) },
)

let subscribed = false
export function subscribeSince(): void {
  if (subscribed) return
  subscribed = true
  addLeavable({
    idOf: (tab) => {
      const s = Object.values(useAgentChat.getState().sessions).find((c) => chatTabId(c.id) === tab)
      return s && !s.dormant ? chatRemoteId(s.id) : ''
    },
    left: Chat.Left,
    back: Chat.Back,
  })
  const look = () => looks.look(lookedAt())
  useEditor.subscribe((s, prev) => s.activeId !== prev.activeId && look())
  useAlerts.subscribe((s, prev) => s.attention.front !== prev.attention.front && look())
  look()
}
