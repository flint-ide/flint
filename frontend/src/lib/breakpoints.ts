// Breakpoint bookkeeping, pure: lines are 1-based, kept sorted and unique per file.

/** What a breakpoint does besides stopping at its line (DAP SourceBreakpoint's fields, in the debuggee's language). */
export interface BreakpointOptions {
  /** Stops only when this expression is true. */
  condition?: string
  /** Stops only on these hits: "> 5", "% 10". */
  hitCondition?: string
  /** Prints this text ({expression} is evaluated) instead of stopping. */
  logMessage?: string
}

export interface Breakpoint extends BreakpointOptions {
  line: number
}

export type BreakpointMap = Record<string, Breakpoint[]>

/** A breakpoint as saved with the session: a plain one is its line, as in sessions from before conditions. */
export type SavedBreakpoints = Record<string, (number | Breakpoint)[]>

/** A breakpoint the running debugger didn't set, and why (dap.RejectedBreakpoint). */
export interface RejectedBreakpoint {
  id?: number
  line: number
  message: string
}

/** Bounds an expression read back from a session. */
export const MAX_EXPRESSION = 2_000

const FIELDS = ['condition', 'hitCondition', 'logMessage'] as const

/** The options that say something: trimmed, empty ones left out. */
export function cleanOptions(raw: BreakpointOptions): BreakpointOptions {
  const out: BreakpointOptions = {}
  for (const f of FIELDS) {
    const v = raw[f]
    if (typeof v === 'string' && v.trim()) out[f] = v.trim().slice(0, MAX_EXPRESSION)
  }
  return out
}

export type BreakpointKind = 'plain' | 'conditional' | 'log'

/** How the gutter shows it: a logpoint never stops, so it wins over its condition. */
export function breakpointKind(bp: BreakpointOptions): BreakpointKind {
  if (bp.logMessage) return 'log'
  return bp.condition || bp.hitCondition ? 'conditional' : 'plain'
}

/** One sentence for the tooltip: "Breakpoint: stops when i > 3, on hits % 10". */
export function describeBreakpoint(bp: BreakpointOptions): string {
  const when = [bp.condition && `when ${bp.condition}`, bp.hitCondition && `on hits ${bp.hitCondition}`].filter(Boolean).join(', ')
  if (bp.logMessage) return `Logpoint: prints “${bp.logMessage}”${when ? ` ${when}` : ''}`
  return when ? `Breakpoint: stops ${when}` : 'Breakpoint'
}

/** Adds or removes a breakpoint on line. Files left without any drop out. */
export function toggleLine(map: BreakpointMap, path: string, line: number): BreakpointMap {
  const list = map[path] ?? []
  return withBreakpoints(map, path, list.some((b) => b.line === line) ? list.filter((b) => b.line !== line) : [...list, { line }])
}

/** Sets what the breakpoint on line does, adding it when the line has none. */
export function withOptions(map: BreakpointMap, path: string, line: number, options: BreakpointOptions): BreakpointMap {
  const rest = (map[path] ?? []).filter((b) => b.line !== line)
  return withBreakpoints(map, path, [...rest, { line, ...cleanOptions(options) }])
}

/** Replaces a file's breakpoints (e.g. moved by edits); unchanged input keeps the same map. */
export function withBreakpoints(map: BreakpointMap, path: string, list: Breakpoint[]): BreakpointMap {
  const byLine = new Map<number, Breakpoint>()
  for (const bp of list) {
    if (!Number.isInteger(bp.line) || bp.line <= 0) continue
    // Two on one line (their lines were joined): the one that says more stays.
    const there = byLine.get(bp.line)
    if (!there || breakpointKind(there) === 'plain') byLine.set(bp.line, bp)
  }
  const next = [...byLine.values()].sort((a, b) => a.line - b.line)
  if (sameBreakpoints(map[path] ?? [], next)) return map
  if (next.length === 0) {
    const { [path]: _gone, ...rest } = map
    return rest
  }
  return { ...map, [path]: next }
}

export function sameOptions(a: BreakpointOptions, b: BreakpointOptions): boolean {
  return FIELDS.every((f) => (a[f] ?? '') === (b[f] ?? ''))
}

export function sameBreakpoints(a: readonly Breakpoint[], b: readonly Breakpoint[]): boolean {
  return a.length === b.length && a.every((x, i) => x.line === b[i].line && sameOptions(x, b[i]))
}

/** Validates breakpoints read back from a saved session, old (line numbers only) or new. */
export function parseBreakpoints(raw: unknown): BreakpointMap {
  if (!raw || typeof raw !== 'object' || Array.isArray(raw)) return {}
  let map: BreakpointMap = {}
  for (const [path, list] of Object.entries(raw)) {
    if (path.startsWith('/') && Array.isArray(list)) map = withBreakpoints(map, path, list.flatMap(parseOne))
  }
  return map
}

function parseOne(raw: unknown): Breakpoint[] {
  if (typeof raw === 'number') return [{ line: raw }]
  if (!raw || typeof raw !== 'object') return []
  const { line, ...options } = raw as Breakpoint
  return typeof line === 'number' ? [{ line, ...cleanOptions(options) }] : []
}

/**
 * Breakpoints of the files inside root, as saved (a session saves its own
 * project's only). A plain one is written as its line, so an older Flint
 * still reads it.
 */
export function savedBreakpoints(map: BreakpointMap, root: string): SavedBreakpoints {
  const prefix = root.endsWith('/') ? root : `${root}/`
  return Object.fromEntries(
    Object.entries(map)
      .filter(([path]) => path.startsWith(prefix))
      .map(([path, list]) => [path, list.map((bp) => (breakpointKind(bp) === 'plain' ? bp.line : bp))]),
  )
}
