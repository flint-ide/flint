// Pure parts of following CI on your pull requests (store/ci.ts): the state of
// a branch's checks, when to look again, and what changed. Go reads GitHub's API
// and writes the agent's draft for a failed run (ci_prompt.go).

/** The part of settings.json under "ci" (Go: internal/settings/ci.go). */
export interface CISettings {
  /** Seconds between reads of a pull request's checks while some are running. */
  pollSeconds: number
  /** Lines from the end of a failed step that go into the agent's draft. */
  logTailLines: number
  /** Error lines picked from the rest of the failed step. */
  logErrorLines: number
  /** Notify when CI fails or passes while Flint is in the background. */
  notify: boolean
  /** How often a task's agent may try to repair its pull request's CI once that is switched on. */
  repairAttempts: number
}

/** Mirrors Go's defaultCI. */
export const DEFAULT_CI: CISettings = Object.freeze({ pollSeconds: 30, logTailLines: 60, logErrorLines: 40, notify: true, repairAttempts: 3 })

/** Same bounds as Go (Min/MaxCI*). */
export const CI_LIMITS = {
  pollSeconds: { min: 10, max: 3600 },
  logTailLines: { min: 5, max: 1000 },
  logErrorLines: { min: 0, max: 500 },
  repairAttempts: { min: 1, max: 5 },
} as const

type NumberKey = keyof typeof CI_LIMITS

function clampCI(key: NumberKey, v: unknown): number {
  if (typeof v !== 'number' || !Number.isFinite(v) || (v === 0 && key !== 'logErrorLines')) return DEFAULT_CI[key]
  const { min, max } = CI_LIMITS[key]
  return Math.min(max, Math.max(min, Math.round(v)))
}

export function coerceCI(v: unknown): CISettings {
  const o = typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : {}
  return {
    pollSeconds: clampCI('pollSeconds', o.pollSeconds),
    logTailLines: clampCI('logTailLines', o.logTailLines),
    logErrorLines: clampCI('logErrorLines', o.logErrorLines),
    notify: typeof o.notify === 'boolean' ? o.notify : DEFAULT_CI.notify,
    repairAttempts: clampCI('repairAttempts', o.repairAttempts),
  }
}

export type CIState = 'none' | 'pending' | 'failure' | 'success'

interface Counts {
  success: number
  failure: number
  pending: number
  skipped: number
  neutral: number
}

/** The state of a branch's pull request checks, like GitHub's commit status. */
export function ciState(b: { pr: unknown; counts: Counts } | null | undefined): CIState {
  if (!b?.pr) return 'none'
  const n = b.counts
  if (n.failure > 0) return 'failure'
  if (n.pending > 0) return 'pending'
  return n.success + n.skipped + n.neutral > 0 ? 'success' : 'none'
}

/** What a change of state is worth telling about (null: nothing). */
export function ciTransition(prev: CIState | undefined, next: CIState): 'failed' | 'passed' | null {
  if (prev === undefined || prev === next) return null
  if (next === 'failure') return 'failed'
  if (next === 'success' && (prev === 'pending' || prev === 'failure')) return 'passed'
  return null
}

const MAX_BACKOFF = 8
const MAX_POLL_MS = 30 * 60_000
/** Failed reads in a row after which polling stops until focus or a refresh. */
export const MAX_POLL_ERRORS = 3

/**
 * The wait before reading running checks again: the interval, growing by half
 * each time nothing changed or the read failed (up to 8×, at most 30 min),
 * doubled in the background.
 */
export function nextPollMs(pollSeconds: number, unchanged: number, focused: boolean): number {
  const factor = Math.min(MAX_BACKOFF, 1.5 ** Math.max(0, unchanged))
  const ms = pollSeconds * 1000 * factor * (focused ? 1 : 2)
  return Math.round(Math.min(MAX_POLL_MS, ms))
}

export interface PollState {
  pollSeconds: number
  /** Checks still running (the last good read). */
  pending: boolean
  /** Reads in a row that found the same checks. */
  unchanged: number
  /** Reads in a row that failed. */
  errors: number
  focused: boolean
  /** Background polling allowed (CI notifications on). */
  background: boolean
}

/** When to read again, or null to wait for focus or a refresh. */
export function pollDelay(p: PollState): number | null {
  if (!p.pending || p.errors >= MAX_POLL_ERRORS) return null
  if (!p.focused && !p.background) return null
  return nextPollMs(p.pollSeconds, p.unchanged + p.errors * 2, p.focused)
}

export interface CheckLike {
  name: string
  workflow: string
  state: string
  runId: number
  jobId: number
}

export interface FailedRun {
  runId: number
  /** Failed jobs of the run (empty: the check named no job). */
  jobIds: number[]
  /** "Workflow / check" names, for labels. */
  names: string[]
}

/** The GitHub Actions runs with failed checks, in check order. */
export function failedRuns(checks: readonly CheckLike[]): FailedRun[] {
  const runs = new Map<number, FailedRun>()
  for (const c of checks) {
    if (c.state !== 'failure' || !c.runId) continue
    const run = runs.get(c.runId) ?? { runId: c.runId, jobIds: [], names: [] }
    if (c.jobId && !run.jobIds.includes(c.jobId)) run.jobIds.push(c.jobId)
    run.names.push(checkName(c))
    runs.set(c.runId, run)
  }
  return [...runs.values()]
}

export const checkName = (c: { name: string; workflow: string }) => (c.workflow ? `${c.workflow} / ${c.name}` : c.name)

/** The background notification for a change of a pull request's CI. */
export function ciNotice(kind: 'failed' | 'passed', pr: { number: number; title: string }, failed: readonly string[]): { title: string; body: string } {
  const title = `CI ${kind}: #${pr.number} ${pr.title}`
  if (kind === 'passed') return { title, body: 'All checks passed' }
  const shown = failed.slice(0, 3).join(', ')
  return { title, body: failed.length > 3 ? `${shown} and ${failed.length - 3} more` : shown || 'A check failed' }
}
