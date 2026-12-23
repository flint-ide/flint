// A run Flint's backend started by itself, for an agent's run_tests or
// run_configuration tool, a feature or `flint task coverage` (Go: RunAdopt in
// api_mcp_actions.go). The event
// arrives before the run's first output, and the run tab shows it like a run
// started from the UI. The payload is checked here, so a malformed event
// opens nothing.

import type { TestRequest } from './runTree'

export interface AdoptedConfig {
  id: string
  name: string
  type: string
  cwd?: string
}

export type RunAdoption =
  | { kind: 'tests'; id: string; title: string; root: string; request: TestRequest; coverage?: true }
  | { kind: 'config'; id: string; title: string; root: string; config: AdoptedConfig }
  /** A feature's own program (Go: Host.RunTool), which only the feature starts again. */
  | { kind: 'tool'; id: string; title: string; root: string }

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const text = (v: unknown): v is string => typeof v === 'string' && v !== ''
const strings = (v: unknown): v is string[] => Array.isArray(v) && v.every((x) => typeof x === 'string')

/** The adoption an event describes, or null when it isn't one. */
export function parseRunAdoption(v: unknown): RunAdoption | null {
  if (!isObject(v) || !text(v.id) || !text(v.root) || typeof v.title !== 'string') return null
  const base = { id: v.id, title: v.title, root: v.root }
  if (v.kind === 'tests') {
    const r = v.request
    if (!isObject(r) || (r.lang !== 'go' && r.lang !== 'js' && r.lang !== 'py' && r.lang !== 'ext') || !strings(r.dirs) || r.dirs.length === 0) return null
    const request: TestRequest = { lang: r.lang, dirs: r.dirs }
    if (text(r.file)) request.file = r.file
    if (strings(r.files) && r.files.length > 0) request.files = r.files
    if (strings(r.tests) && r.tests.length > 0) request.tests = r.tests
    if (strings(r.related) && r.related.length > 0) request.related = r.related
    return { kind: 'tests', ...base, request, ...(v.coverage === true && { coverage: true }) }
  }
  if (v.kind === 'config') {
    const c = v.config
    if (!isObject(c) || !text(c.id) || !text(c.name) || !text(c.type)) return null
    return { kind: 'config', ...base, config: c as unknown as AdoptedConfig }
  }
  if (v.kind === 'tool' && v.title) return { kind: 'tool', ...base }
  return null
}
