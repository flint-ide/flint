// What is used of the plan behind an engine, in words (Go: internal/usage/plan.go,
// which also writes them for the command line). Flint shows what the engine last
// reported during a turn, with the time of the report, and never a figure of its own.

/** Mirrors Go's usage.PlanWindow. */
export interface PlanWindow {
  engine: string
  /** "5-hour", "weekly", "weekly (Opus)". */
  name: string
  /** Whole percent at reportedAt; null when the engine did not say. */
  used: number | null
  /** Unix seconds; 0 when not reported. */
  resetsAt: number
  reportedAt: number
  reached: boolean
  low: boolean
  /** It started again since the report: nothing is known of the new one. */
  over: boolean
}

export interface PlanStatus {
  windows: PlanWindow[]
  /** Installed engines that reported no window. */
  silent: string[]
}

export const NO_PLAN: PlanStatus = { windows: [], silent: [] }

export const engineTitle = (engine: string): string => (engine === 'claude' ? 'Claude Code' : engine === 'codex' ? 'Codex' : engine)

/** "82% used", "used up", "nearly used up", or that nothing is known since it started again. */
export function planUsed(w: PlanWindow): string {
  if (w.over) return 'not reported since it started again'
  if (w.reached) return 'used up'
  return w.used === null ? 'nearly used up' : `${w.used}% used`
}

/** "14:05", with the day when it is not today. */
export function clock(unix: number, now: Date): string {
  const at = new Date(unix * 1000)
  const time = at.toLocaleTimeString(undefined, { hour: '2-digit', minute: '2-digit' })
  return at.toDateString() === now.toDateString() ? time : `${at.toLocaleDateString(undefined, { weekday: 'short', month: 'short', day: 'numeric' })} ${time}`
}

/** "resets 14:05", "" when the engine did not say or it is past. */
export const planResets = (w: PlanWindow, now: Date): string => (w.over || !w.resetsAt ? '' : `resets ${clock(w.resetsAt, now)}`)

/** "just now", "3 min ago", "5 h ago", "2 days ago". */
export function planAge(w: PlanWindow, now: Date): string {
  const min = Math.floor((now.getTime() / 1000 - w.reportedAt) / 60)
  if (min < 1) return 'just now'
  if (min < 60) return `${min} min ago`
  if (min < 48 * 60) return `${Math.floor(min / 60)} h ago`
  return `${Math.floor(min / (24 * 60))} days ago`
}

/** "5-hour window: 82% used, resets 14:05". */
export const planState = (w: PlanWindow, now: Date): string => [`${w.name} window: ${planUsed(w)}`, planResets(w, now)].filter(Boolean).join(', ')

/**
 * The state with its age, one line for a tooltip. It names the time of the report instead of its age: the text may
 * stay on screen while time passes.
 */
export function planLine(w: PlanWindow, now: Date): string {
  return w.over ? planState(w, now) : `${planState(w, now)} (reported ${clock(w.reportedAt, now)})`
}

/** The windows of an engine; none for an agent that is no engine Flint knows. */
export const planOf = (windows: readonly PlanWindow[], engine: string): PlanWindow[] => windows.filter((w) => w.engine === engine)

/** The low window to name where there is room for one: a used-up one, else the fullest. */
export function tightest(windows: readonly PlanWindow[]): PlanWindow | undefined {
  const full = (w: PlanWindow) => (w.reached ? 1000 : (w.used ?? 0))
  return windows.filter((w) => w.low).sort((a, b) => full(b) - full(a))[0]
}
