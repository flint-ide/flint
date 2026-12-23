// Settings of the debuggers' programs (Go: internal/settings/debug.go):
// Settings ▸ Debugger. Go validates on save; this mirrors it for the page.

import { isAbsolute } from './paths'
import { isWindows } from './platform'

/** The part of settings.json under "debug". */
export interface DebugSettings {
  /** Interpreter for python configurations and debugpy; '' finds one. */
  python: string
  /** js-debug's dapDebugServer.js, or a program that starts it; '' finds one. */
  jsDebug: string
  /** node for js-debug and the program; '' is node on PATH. */
  node: string
}

export const DEFAULT_DEBUG: DebugSettings = Object.freeze({ python: '', jsDebug: '', node: '' })

const MAX_TOOL_PATH = 1024

/** Mirrors Go's CheckToolPath: a name on PATH, an absolute path or ~/…, never relative or an option. */
export function validToolPath(p: string): boolean {
  if (p === '') return true
  if (p.length > MAX_TOOL_PATH || p !== p.trim() || /\p{Cc}/u.test(p) || p.startsWith('-')) return false
  if (p.startsWith('~/')) return true
  if (isWindows()) return !/[\\/:]/.test(p) || (isAbsolute(p) && !p.startsWith('/'))
  return !p.includes('/') || p.startsWith('/')
}

/** Reads untrusted settings JSON the way Go's normalizeDebug does. */
export function coerceDebug(v: unknown): DebugSettings {
  const o = typeof v === 'object' && v !== null ? (v as Record<string, unknown>) : {}
  const pick = (x: unknown) => (typeof x === 'string' && validToolPath(x) ? x : '')
  return { python: pick(o.python), jsDebug: pick(o.jsDebug), node: pick(o.node) }
}

/** The "Using …" line under a field: what Flint found, or why nothing. */
export function toolStatus(found: string | undefined, error: string | undefined): string {
  if (found) return `Using ${found}`
  return error ? `Not found: ${error}` : 'Not found'
}
