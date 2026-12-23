// The chats whose agent may be stuck. Go watches the turns (progress_state.go)
// and says "chat:stuck" when what it saw changed; this store asks for the list
// and tells the user once per episode when Flint is behind.
import * as Chat from '../../bindings/flint/agentchatapi'
import { createStore } from '../lib/store'
import { newEpisodes, type StuckChat } from '../lib/stuck'
import { EventsOn } from '../wails/runtime'
import { chatLocalId, chatTabId, useAgentChat } from './agentChat'
import { alertDone } from './alerts'
import { useSettings } from './settings'

interface StuckState {
  stuck: StuckChat[]
  /** Episodes whose line the user closed: chat → since. */
  dismissed: Record<string, number>
}

export const useStuck = createStore<StuckState>(() => ({ stuck: [], dismissed: {} }))

/** The user closed the line: this episode stays quiet. */
export const dismissStuck = (s: StuckChat): void =>
  useStuck.setState((st) => ({ dismissed: { ...st.dismissed, [s.sessionId]: s.since } }))

let asked = 0
async function refresh(tell: boolean): Promise<void> {
  const mine = ++asked
  const next = ((await Chat.Stuck().catch(() => null)) ?? []) as StuckChat[]
  if (mine !== asked) return // a later answer is on its way
  const { stuck, dismissed } = useStuck.getState()
  const live = Object.entries(dismissed).filter(([id, since]) => next.some((s) => s.sessionId === id && s.since === since))
  useStuck.setState({ stuck: next, dismissed: Object.fromEntries(live) })
  if (!tell) return
  for (const s of newEpisodes(stuck, next)) {
    const id = chatLocalId(s.sessionId)
    const agent = useAgentChat.getState().sessions[id]?.agent
    // A chat of another window has no tab here: that window tells.
    if (agent) alertDone(`${agent} may be stuck`, `It ${s.text}. Nothing was stopped.`, chatTabId(id))
  }
}

let subscribed = false
export function subscribeStuck(): void {
  if (subscribed) return
  subscribed = true
  EventsOn('chat:stuck', () => void refresh(true))
  useSettings.subscribe((s, prev) => {
    if (s.settings.noticeStuck !== prev.settings.noticeStuck) void refresh(false)
  })
  void refresh(false)
}
