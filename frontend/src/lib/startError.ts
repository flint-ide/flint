/** The most of an agent's start error a toast shows. */
export const START_ERROR_MAX = 300

/**
 * The toast for a chat whose agent did not start: its first line, bounded. An agent that exits at launch
 * puts its whole stderr (a stack trace) in the error; the first line says what failed, and the agent
 * task, if any, keeps the reason in its row (Go marks it failed). "…" marks what was left out.
 */
export function startErrorText(agent: string, message: string): string {
  const lines = message.trim().split(/\r?\n/)
  let first = lines[0].trim()
  let cut = lines.length > 1
  if (first.length > START_ERROR_MAX) {
    first = first.slice(0, START_ERROR_MAX)
    cut = true
  }
  return `Could not start ${agent}: ${first}${cut ? '…' : ''}`
}
