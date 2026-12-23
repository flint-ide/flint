// Prompts handing a failure to the agent: a run that exited non-zero, a SQL
// error, a debugger stopped on a panic. Plain data in, plain Markdown out (like
// agentPrompt.ts); askAgent redacts the result before it reaches the draft.
// The bounds keep the draft readable: the agent can always rerun, read the file
// or use Flint's MCP tools for more. The HTTP report is built in Go
// (HTTPAPI.AgentReport), which parses .http files.

import { fenced, relativePath } from './agentPrompt'

/** Lines kept from the end of a run's output. */
export const RUN_OUTPUT_LINES = 80
/** One output line, cut beyond this. */
export const MAX_LINE_CHARS = 500
/** Table names listed for a SQL error. */
export const SQL_MAX_TABLES = 100
/** A statement or an error message, cut beyond this. */
export const SQL_MAX_CHARS = 8000
/** Lines of a response body (the Go side's bound, httpfile.agentResponseBodyLines). */
export const HTTP_BODY_LINES = 60
export const DEBUG_FRAMES = 10
export const DEBUG_VARIABLES = 40
export const DEBUG_VALUE_CHARS = 120
/** An exception's description (the Go side cuts it at 4 KiB already). */
export const DEBUG_TEXT_CHARS = 4000

/** s cut at max characters, with … when cut. */
export function cut(s: string, max: number): string {
  return s.length > max ? `${s.slice(0, max)}…` : s
}

// CSI (colours, cursor moves), OSC (titles, hyperlinks) and the other two-byte escapes.
const ANSI = /\x1b\[[0-?]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)?|\x1b[@-Z\\-_]/g

/**
 * Terminal output as plain lines: escape sequences stripped, a line rewritten
 * with \r (a progress bar) reduced to what it showed last, trailing blanks gone.
 */
export function outputLines(text: string): string[] {
  const lines = text
    .replace(ANSI, '')
    .replace(/\r+\n/g, '\n')
    .split('\n')
    .map((line) => {
      const parts = line.split('\r')
      const shown = [...parts].reverse().find((p) => p.trim() !== '') ?? ''
      return shown.replace(/[\s\x00-\x08\x0b-\x1f]+$/, '')
    })
  while (lines.length && lines[lines.length - 1] === '') lines.pop()
  while (lines.length && lines[0] === '') lines.shift()
  return lines
}

/** The last `lines` lines of output (see outputLines), each cut at MAX_LINE_CHARS. */
export function outputTail(text: string, lines: number): string {
  return outputLines(text).slice(-lines).map((l) => cut(l, MAX_LINE_CHARS)).join('\n')
}

// ---------- run configurations and test runs ----------

/** The fields of a run configuration the command line needs (runconfig.Config fits). */
export interface RunCommandConfig {
  type: string
  command?: string
  args?: string[]
  package?: string
  buildFlags?: string[]
  script?: string
  target?: string
  before?: string
}

/** A word quoted for a POSIX shell when it needs it (runconfig.Quote). */
export function shellQuote(s: string): string {
  return s !== '' && /^[A-Za-z0-9\-_./=:,+@%]+$/.test(s) ? s : `'${s.replace(/'/g, `'\\''`)}'`
}

const words = (...parts: (string | string[] | undefined)[]) =>
  parts.flatMap((p) => (p === undefined ? [] : Array.isArray(p) ? p : [p])).filter((w) => w !== '').map(shellQuote).join(' ')

/** The command line a configuration runs, as a user would type it ("go run -race ./cmd/app --port 8080"). */
export function describeRunCommand(c: RunCommandConfig): string {
  let main: string
  switch (c.type) {
    case 'go':
      main = words('go', 'run', c.buildFlags, c.package || '.', c.args)
      break
    case 'npm':
      main = words('npm', 'run', c.script, ...(c.args?.length ? ['--', c.args] : []))
      break
    case 'make':
      main = words('make', c.target)
      break
    default:
      main = c.args?.length ? words(c.command, c.args) : (c.command ?? '')
  }
  return c.before ? `${c.before} && ${main}` : main
}

/** How a run ended (store/run's RunExit fits). */
export interface RunExitState {
  code: number
  signal?: string
  stopped: boolean
  error?: string
}

/** "exited with code 2", "killed by SIGSEGV", "failed to start: …". */
export function describeExit(e: RunExitState): string {
  if (e.error) return `failed to start: ${cut(e.error, MAX_LINE_CHARS)}`
  if (e.signal) return `was killed by ${e.signal}`
  return `exited with code ${e.code}`
}

/** Whether a run ended in a way worth fixing: not stopped by the user, and not with code 0. */
export function failedExit(e: RunExitState | null | undefined): e is RunExitState {
  return !!e && !e.stopped && (e.code !== 0 || !!e.signal || !!e.error)
}

export interface RunExitInfo {
  /** The configuration's name, or "Tests". */
  title: string
  kind: 'config' | 'tests'
  /** describeRunCommand, or the test request (describeTestRequest). */
  command: string
  /** Absolute working directory; shown relative to root. */
  cwd: string
  /** Names of the variables the configuration sets; their values are never read. */
  envNames: string[]
  exit: RunExitState
  output: string
}

/** The fields of a test request the prompt needs (runTree's TestRequest fits). */
export interface TestRequestInfo {
  lang: string
  dirs: string[]
  file?: string
  files?: string[]
  tests?: string[]
}

const LANG_NAMES: Record<string, string> = { go: 'Go', js: 'JavaScript', py: 'Python', ext: "an extension's runner" }

/** "Go tests in internal/db (TestOpen, TestClose)". */
export function describeTestRequest(r: TestRequestInfo, root: string): string {
  const where = r.file ? relativePath(r.file, root) : (r.files?.length ? r.files : r.dirs).map((d) => relativePath(d, root) || '.').join(', ')
  const names = r.tests?.length ? ` (${r.tests.slice(0, 10).join(', ')}${r.tests.length > 10 ? `, …${r.tests.length - 10} more` : ''})` : ''
  const lang = LANG_NAMES[r.lang] ?? r.lang
  return r.lang === 'ext' ? `tests of ${where} with ${lang}${names}` : `${lang} tests in ${where}${names}`
}

/** Prompt asking to find out why a run failed and fix it. */
export function runExitPrompt(r: RunExitInfo, root: string): string {
  const how = describeExit(r.exit)
  const head =
    r.kind === 'tests'
      ? `The test run (${r.command}) ${how} before any test reported a failure. Find out why and fix it:`
      : `\`${r.title}\` failed (it ${how}). Find out why and fix it:`
  const parts = [head]
  if (r.kind === 'config') {
    const strip = (p: string) => p.replace(/\/$/, '')
    const cwd = r.cwd && strip(r.cwd) !== strip(root) ? relativePath(r.cwd, root) : ''
    parts.push(`Command${cwd ? ` (in ${cwd})` : ''}:\n\n${fenced(r.command, 'sh')}`)
    if (r.envNames.length) parts.push(`The configuration sets these environment variables (values not shown): ${r.envNames.join(', ')}`)
  }
  const all = outputLines(r.output)
  if (all.length) {
    const note = all.length > RUN_OUTPUT_LINES ? ` (last ${RUN_OUTPUT_LINES} lines)` : ''
    parts.push(`Output${note}:\n\n${fenced(outputTail(r.output, RUN_OUTPUT_LINES))}`)
  } else {
    parts.push('It printed nothing.')
  }
  return parts.join('\n\n')
}

// ---------- SQL ----------

export interface SqlTable {
  schema?: string
  name: string
}

/**
 * A failed statement. There is no field for the host, port, user, password,
 * connection string or connection name: the prompt cannot leak them.
 */
export interface SqlErrorInfo {
  /** postgres, mysql, sqlite… */
  driver: string
  database: string
  readOnly: boolean
  sql: string
  error: string
  tables: SqlTable[]
}

/** The keys of SqlErrorInfo, pinned by a test: adding one is a deliberate change. */
export const SQL_ERROR_KEYS = ['driver', 'database', 'readOnly', 'sql', 'error', 'tables'] as const

const DRIVER_NAMES: Record<string, string> = {
  postgres: 'PostgreSQL', pgx: 'PostgreSQL', mysql: 'MySQL', mariadb: 'MariaDB', sqlite: 'SQLite', sqlite3: 'SQLite',
  sqlserver: 'SQL Server', mssql: 'SQL Server', clickhouse: 'ClickHouse', oracle: 'Oracle',
}

/** Identifiers a statement names, lower-cased ("public.users" gives public and users). */
export function sqlIdentifiers(sql: string): Set<string> {
  const out = new Set<string>()
  for (const m of sql.matchAll(/"((?:[^"]|"")+)"|`([^`]+)`|\[([^\]]+)\]|([A-Za-z_][\w$]*)/g)) {
    out.add((m[1]?.replace(/""/g, '"') ?? m[2] ?? m[3] ?? m[4]).toLowerCase())
  }
  return out
}

const tableName = (t: SqlTable) => (t.schema ? `${t.schema}.${t.name}` : t.name)

/** The tables the statement names first, then the rest in order; at most max. */
export function orderTables(tables: SqlTable[], sql: string, max = SQL_MAX_TABLES): { shown: SqlTable[]; more: number } {
  const ids = sqlIdentifiers(sql)
  const named = tables.filter((t) => ids.has(t.name.toLowerCase()))
  const rest = tables.filter((t) => !ids.has(t.name.toLowerCase()))
  const all = [...named, ...rest]
  return { shown: all.slice(0, max), more: Math.max(0, all.length - max) }
}

/** Prompt asking why a statement failed. */
export function sqlErrorPrompt(q: SqlErrorInfo): string {
  const engine = DRIVER_NAMES[q.driver.toLowerCase()] ?? q.driver
  const db = q.database ? ` database "${q.database}"` : ' database'
  const ro = q.readOnly ? ' (read-only connection)' : ''
  const parts = [
    `This SQL failed on a ${engine}${db}${ro}. Find out why and give me a corrected statement. Investigate read-only first; do not run statements that change data or schema without asking me.`,
    fenced(cut(q.sql.trim(), SQL_MAX_CHARS), 'sql'),
    `Error:\n\n${fenced(cut(q.error.trim(), SQL_MAX_CHARS))}`,
  ]
  if (q.tables.length) {
    const { shown, more } = orderTables(q.tables, q.sql)
    const list = shown.map(tableName).join(', ') + (more ? `, …and ${more} more` : '')
    parts.push(`Tables in${q.database ? ` "${q.database}"` : ' the database'} (the ones the statement names first): ${list}`)
  }
  return parts.join('\n\n')
}

// ---------- HTTP client ----------

/** The message a cancelled send leaves (store/httpClient); not a failure to ask about. */
export const HTTP_CANCELLED = 'Request cancelled'

/**
 * Whether a response tab shows a failure worth asking about: a send that failed
 * (network, TLS, timeout, a request Flint could not prepare), or a status ≥ 400.
 */
export function httpFailed(v: { error: string | null; response: { status: number } | null }): boolean {
  if (v.error) return v.error !== HTTP_CANCELLED
  return !!v.response && v.response.status >= 400
}

/** Prompt around HTTPAPI.AgentReport's description of the exchange. */
export function httpFailurePrompt(report: string, status?: number): string {
  const what = status ? `This HTTP request got ${status >= 500 ? 'a server error' : 'an error response'}` : 'This HTTP request failed'
  return `${what}. Find out why and tell me how to fix the request or the code that serves it. Do not send requests that change data without asking me.\n\n${report}`
}

// ---------- debugger ----------

/** The parts of DAP types the prompt needs (dap.StackFrame and dap.Variable fit). */
export interface DebugFrame {
  name: string
  line: number
  source?: { path?: string; name?: string } | null
}
export interface DebugVariable {
  name: string
  value: string
  type?: string
}

export interface DebugStopInfo {
  /** DAP stop reason: exception, breakpoint, step, pause… */
  reason: string
  /** The adapter's note on the stop. */
  text?: string
  exception?: { id: string; description?: string }
  frames: DebugFrame[]
  /** The frame the variables belong to. */
  frame?: DebugFrame
  variables: DebugVariable[]
}

/** Whether the stop is an exception or panic: "Fix with agent" rather than "Ask agent". */
export const isExceptionStop = (reason: string | undefined) => reason === 'exception' || reason === 'panic'

/** "main.run (cmd/app/main.go:42)", or the name alone for a frame without source. */
export function frameLine(f: DebugFrame, root: string): string {
  return f.source?.path ? `${f.name} (${relativePath(f.source.path, root)}:${f.line})` : f.name
}

/**
 * "count = 3  (int)", the value cut at DEBUG_VALUE_CHARS. The name is followed
 * by " = " directly, as in an assignment, so redaction's name rules see it
 * (password = "…" is redacted; "password string = …" would not be).
 */
export function variableLine(v: DebugVariable): string {
  const value = cut(v.value.replace(/\s*\n\s*/g, ' '), DEBUG_VALUE_CHARS)
  return `${v.name} = ${value}${v.type ? `  (${v.type})` : ''}`
}

/** Prompt describing where a debugged program stopped. */
export function debugStopPrompt(d: DebugStopInfo, root: string): string {
  const exception = isExceptionStop(d.reason)
  const at = d.frame ? ` in ${frameLine(d.frame, root)}` : ''
  const head = exception
    ? `The program stopped on an exception${at} while debugging. Find the cause and fix it. The debugger is paused: read the code rather than change the program's state.`
    : `The program is paused in the debugger (${d.reason})${at}. Help me understand what is happening here and whether something is wrong.`
  const parts = [head]
  const note = [d.exception?.id && d.exception.id !== d.reason ? d.exception.id : '', d.exception?.description, d.text]
    .map((s) => s?.trim() ?? '')
    .filter((s, i, all) => s && all.indexOf(s) === i)
  if (note.length) parts.push(`${exception ? 'Exception' : 'Stop'}:\n\n${fenced(cut(note.join('\n'), DEBUG_TEXT_CHARS))}`)
  if (d.frames.length) {
    const shown = d.frames.slice(0, DEBUG_FRAMES)
    const more = d.frames.length > shown.length ? `\n- …${d.frames.length - shown.length} more frames` : ''
    parts.push(`Stack (innermost first):\n\n${shown.map((f) => `- ${frameLine(f, root)}`).join('\n')}${more}`)
  }
  if (d.variables.length) {
    const shown = d.variables.slice(0, DEBUG_VARIABLES)
    const more = d.variables.length > shown.length ? `\n…and ${d.variables.length - shown.length} more` : ''
    parts.push(`Variables${d.frame ? ` of ${d.frame.name}` : ''} (values cut at ${DEBUG_VALUE_CHARS} characters, not expanded):\n\n${fenced(shown.map(variableLine).join('\n'))}${more}`)
  }
  return parts.join('\n\n')
}
