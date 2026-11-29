// Open permission questions kept by Go (agentsession.Manager.Questions, docs/design/unattended-runs.md): a page
// that connects after a question was asked, or reloads, shows it with its buttons. Pure, so the merge is tested.

import type { ChatState, PermissionRequest } from './agentReducer'

/** Mirrors Go's agentsession.Question (the binding class fits it structurally). */
export interface OpenQuestion {
  sessionId: string
  request: PermissionRequest
}

/** Mirrors Go's LiveChat: a chat open in Go, and whether a turn runs. */
export interface LiveChat {
  id: string
  busy: boolean
}

/**
 * The chat with the open questions of chat `remote` (its id in Go) as permission items that can be answered. A
 * request already in the transcript and still open stays as it is; one a restore marked as expired opens again
 * (Go says it is still asked); one the user answered here is left alone (Go hears the answer). Returns the same
 * state when nothing changes.
 */
export function mergeQuestions(chat: ChatState, remote: string, questions: readonly OpenQuestion[]): ChatState {
  let items = chat.items
  for (const q of questions) {
    if (q.sessionId !== remote || !q.request?.id) continue
    const i = items.findIndex((it) => it.type === 'permission' && it.request.id === q.request.id)
    if (i < 0) {
      items = [...items, { type: 'permission', request: q.request, answer: null, settled: false }]
      continue
    }
    const it = items[i]
    if (it.type === 'permission' && it.settled && it.answer === null) {
      items = items.map((x, j) => (j === i ? { ...it, settled: false } : x))
    }
  }
  return items === chat.items ? chat : { ...chat, items }
}

/**
 * A restored chat that Go still has open is live: it is not reconnected on the next message, and it is busy while
 * Go says a turn runs. Returns null for a chat Go does not have.
 */
export function liveState(chat: ChatState, live: readonly LiveChat[], remote: string): ChatState | null {
  const l = live.find((x) => x.id === remote)
  if (!l) return null
  return chat.busy === l.busy ? chat : { ...chat, busy: l.busy }
}
