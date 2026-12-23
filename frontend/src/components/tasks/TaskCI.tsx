import type { TaskView } from '../../lib/agentTasks'
import { checkName } from '../../lib/ci'
import { canKeepGreen, repairIsOn, repairLine, type CIRepairView } from '../../lib/ciRepair'
import { checksSummary } from '../../lib/prReview'
import { ciKey, useCI } from '../../store/ci'
import { pushCIRepair, startCIRepair, stopCIRepair, useTasks } from '../../store/agentTasks'
import { FixWithAgentButton } from '../github/CIStatus'
import { AddressReviewButton } from '../github/ReviewAgent'
import { RefreshCw } from '@flint-ide/ui/icons'
import { Button, type TaskCardCI } from '@flint-ide/ui'

function useTaskCI(t: TaskView) {
  return useCI((s) => (t.pullRequest && !t.merged ? (s.entries[ciKey(t.worktree, t.branch)] ?? null) : null))
}

/** The CI state of a task's pull request, for its card's processing badge; null without a pull request or checks. */
export function useTaskCIBadge(t: TaskView): TaskCardCI | null {
  const entry = useTaskCI(t)
  if (!entry?.data?.pr || entry.state === 'none') return null
  const failed = entry.data.checks.filter((c) => c.state === 'failure').map(checkName)
  return { state: entry.state, title: [checksSummary(entry.data.counts), ...failed.map((n) => `✗ ${n}`)].join('\n') }
}

/**
 * What to do about a task's pull request that is not green: hand this failure to the task's chat as a draft, or let
 * Flint repair CI until it is. Neither while Flint does.
 */
export function TaskCIFix({ t, busy }: { t: TaskView; busy: boolean }) {
  const entry = useTaskCI(t)
  const pr = entry?.data?.pr
  if (!entry || !pr || repairIsOn(t.ciRepair)) return null
  return (
    <>
      {entry.state === 'failure' && <FixWithAgentButton target={{ root: t.worktree, pr, checks: entry.data!.checks, task: t }} label="✦ Fix CI" />}
      {canKeepGreen(t.ciRepair, pr.state, entry.state) && (
        <Button
          variant="ghost"
          size="sm"
          disabled={busy}
          onClick={() => void startCIRepair(t)}
          title="Let the task's agent repair failing checks a few times; Flint asks how first, and stops when CI is green or something needs you"
        >
          Keep CI green…
        </Button>
      )}
    </>
  )
}

/** The task's CI repair in one line, with the button that ends it. */
export function TaskCIRepair({ t, repair }: { t: TaskView; repair: CIRepairView }) {
  const busy = useTasks((s) => !!s.busy[t.id])
  const line = repairLine(repair)
  return (
    <span className="task-repair" title={line.title}>
      <RefreshCw size={12} aria-hidden="true" />
      <span className="task-repair-text">{line.text}</span>
      {line.push && (
        <Button className="task-repair-push" variant="ghost" size="sm" disabled={busy} onClick={() => void pushCIRepair(t)} title="Push the agent's commit to the pull request (asks first)">
          Push…
        </Button>
      )}
      <Button variant="ghost" size="sm" onClick={() => void stopCIRepair(t)} title={line.end === 'Stop' ? "Stop repairing CI, with the agent's turn Flint started" : 'Clear this line'}>
        {line.end}
      </Button>
    </span>
  )
}

/** Address review comments for a task with an open pull request: the draft goes to the task's chat. */
export function TaskReviewComments({ t }: { t: TaskView }) {
  const pr = useTaskCI(t)?.data?.pr
  if (!pr || pr.state !== 'OPEN') return null
  return <AddressReviewButton target={{ root: t.worktree, number: pr.number, task: t }} label="✦ Review comments" />
}
