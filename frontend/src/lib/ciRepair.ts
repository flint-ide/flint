// What a task's row says about Keep CI green (tasks_ci_repair.go): one quiet
// line, with the details on hover.

/** Go's main.CIRepairView. */
export interface CIRepairView {
  state: string
  reason: string
  green: boolean
  tries: number
  limit: number
  autoPush: boolean
}

export interface RepairLine {
  text: string
  title: string
  /** The loop waits for the user's push. */
  push: boolean
  /** The button that ends it: a loop that has stopped is only dismissed. */
  end: 'Stop' | 'Dismiss'
}

/** Whether the loop runs or waits for the user's push. */
export const repairIsOn = (r: CIRepairView | null | undefined): boolean => !!r && r.state !== 'stopped'

/** Whether to offer the loop: an open pull request whose checks failed or still run, and no loop on. */
export const canKeepGreen = (r: CIRepairView | null | undefined, prState: string | undefined, ci: string | undefined): boolean =>
  !repairIsOn(r) && prState === 'OPEN' && (ci === 'failure' || ci === 'pending')

export function repairLine(r: CIRepairView): RepairLine {
  const attempt = `try ${r.tries} of ${r.limit}`
  const pushes = r.autoPush ? 'Flint pushes its commits without asking you.' : 'Flint asks you before each push.'
  switch (r.state) {
    case 'watching':
      return {
        text: 'Keeping CI green',
        title: `When a check fails, Flint asks this task's agent to fix it: ${r.tries} of ${r.limit} tries used. ${pushes}`,
        push: false,
        end: 'Stop',
      }
    case 'working':
      return { text: `Repairing CI · ${attempt}`, title: `The agent has the failure in this task's chat. ${pushes}`, push: false, end: 'Stop' }
    case 'push':
      return {
        text: r.reason ? `CI fix ready · ${r.reason}` : 'CI fix ready',
        title: `The agent committed a fix (${attempt}). Review it, then push it: CI runs it, and Flint goes on watching.`,
        push: true,
        end: 'Stop',
      }
  }
  if (r.green) return { text: 'CI repair done', title: `Flint stopped watching after ${r.tries} of ${r.limit} tries`, push: false, end: 'Dismiss' }
  return {
    text: `CI repair stopped: ${r.reason}`,
    title: r.tries ? `Stopped after ${attempt}: ${r.reason}` : `Stopped before the first try: ${r.reason}`,
    push: false,
    end: 'Dismiss',
  }
}
