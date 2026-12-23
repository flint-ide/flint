// What the blame column's tooltip says about the agent behind a commit (pure;
// Go: internal/features/agentblame). Flint knows only the commits it saw being
// made while an agent's command ran, and the texts claim no more than that.
import type { Origin, Origins } from '../../../bindings/flint/internal/features/agentblame/models'
import { formatDateTime, type BlameCommit } from '../../lib/blame'

export type { Origin, Origins }

/** The prompt's length in a tooltip; Copy Prompt has all of it. */
const MAX_PROMPT = 300

/** The tooltip's part about a commit's agent, '' when there is nothing to say. */
export function originNote(c: Pick<BlameCommit, 'hash' | 'time' | 'uncommitted'>, origins: Origins | null): string {
  if (!origins || c.uncommitted) return ''
  const o = origins.commits?.[c.hash]
  if (!o) {
    // Only where an origin could be expected: other repositories need no note.
    return origins.since > 0 && c.time >= origins.since
      ? 'No agent recorded: Flint did not see this commit being made. A squash of an agent’s commits is not recognized.'
      : ''
  }
  const lines = [
    `✦ ${o.original ? `Same change as ${o.original.slice(0, 7)}, committed` : 'Committed'} while ${o.agent} ran a command${o.title ? ` for “${o.title}”` : ''}`,
  ]
  if (o.workflow) lines.push(`Workflow ${o.workflow}${o.step ? `, step ${o.step}` : ''}`)
  if (o.gate) lines.push(`Approved in Flint at “${o.gate}”, ${formatDateTime(o.approvedAt ?? 0)}`)
  if (o.prompt) {
    const text = o.prompt.replace(/\s+/g, ' ').trim()
    lines.push(`Prompt: ${text.length > MAX_PROMPT ? `${text.slice(0, MAX_PROMPT)}…` : text}`)
  }
  return lines.join('\n')
}
