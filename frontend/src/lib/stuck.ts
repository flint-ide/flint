/** A chat whose agent may be stuck, as Go lists it (StuckChat, AgentChatAPI.Stuck). */
export interface StuckChat {
  sessionId: string
  /** The agent tasks the chat works for. */
  tasks: string[]
  /** The fact, after the agent's name: "ran `make` 6 times with the same result". */
  text: string
  /** The episode it belongs to (unix ms): a new one is told again. */
  since: number
}

/** What the line does not say: where the fact comes from and that nothing happened because of it. */
export const STUCK_HINT =
  "Flint counts this turn's tool calls. It may be fine: nothing was stopped, and the line goes when the agent goes on. Settings ▸ Agents ▸ Notifications switches it off."

/** The episodes of next that prev did not have: each is told once, however its count goes on. */
export const newEpisodes = (prev: readonly StuckChat[], next: readonly StuckChat[]): StuckChat[] =>
  next.filter((n) => !prev.some((p) => p.sessionId === n.sessionId && p.since === n.since))

/** The fact about an agent task's chats ('' for none). */
export const stuckTask = (stuck: readonly StuckChat[], task: string): string => {
  const s = stuck.find((x) => x.tasks.includes(task))
  return s ? `The agent ${s.text}` : ''
}
