// Agent tasks' agents in the operating system's sandbox (Go: agents_sandbox.go,
// docs/design/agent-sandbox.md): the chip a confined chat shows in its header
// and on a workflow's step card, and the text of Settings ▸ Agents ▸ Agent tasks.

/** Mirrors Go's agentsession.SandboxView: what a confined chat may do. */
export interface SandboxView {
  mechanism: string
  writes: string[] | null
  localSockets: boolean
  gaps?: string[] | null
  notes?: string[] | null
}

/** Mirrors Go's AgentSandboxSupport (SettingsAPI.AgentSandboxSupport). */
export interface AgentSandboxSupport {
  available: boolean
  mechanism: string
  reason: string
  gaps: string[] | null
  localSocketsAlwaysOpen: boolean
}

/** The label of the chip; no chip means the agent is not confined. */
export const SANDBOX_CHIP = 'Sandboxed'

/** The tooltip of the chip, one line each. */
export function sandboxLines(v: SandboxView): string[] {
  const writes = v.writes?.length ? v.writes.join(', ') : 'nothing'
  return [
    `The agent runs in the operating system's sandbox (${v.mechanism || 'sandbox'}).`,
    `Writes only to: ${writes}.`,
    "Cannot read: keys, credentials, shell history, keychains, browser profiles, Flint's folder.",
    'Can still read: your environment variables (a token exported in your shell profile), its own login (~/.claude/.credentials.json, ~/.codex/auth.json) and your other files.',
    'Network: on (needed for the model provider). It can send anything it can read to any host.',
    `Local sockets: ${v.localSockets ? 'open' : 'closed'}.`,
    "Flint's tools that run things for the agent (tests, run configurations, HTTP and SQL requests) are refused: they would run outside the sandbox.",
    'Every action is still asked or approved by your approval policy.',
    ...(v.gaps ?? []).map((g) => `Not closed on this system: ${g}`),
    ...(v.notes ?? []).map((n) => `Not granted: ${n}`),
  ]
}

/** The tooltip as one string (the title attribute). */
export const sandboxTitle = (v: SandboxView): string => sandboxLines(v).join('\n')

/** Settings ▸ Agents ▸ Agent tasks. The way out matches Go's agentSandboxOff. */
export const AGENT_SANDBOX_TEXT = Object.freeze({
  label: 'Run agent tasks in a sandbox',
  hint:
    'Off by default. The agent of every chat in an agent task’s worktree (New Agent Task, Delegate, workflow agent and review steps) runs in the operating system’s sandbox: ' +
    'it writes only its worktree, git’s objects and its task’s branches, temp folders, its login file, a private copy of ~/.claude or ~/.codex for the task and the folders below, ' +
    'and cannot read keys, credentials, shell history, keychains, browser profiles or Flint’s folder. It can still read your environment variables and its own login, and the network ' +
    'stays on for the model provider, so it can send what it reads. Flint runs none of the worktree’s code outside the sandbox (language servers, terminals, run configurations). ' +
    'A chat that cannot be confined does not start. ' +
    'Applies to chats started or resumed after the change; confined chats end when you close the window.',
  writableLabel: 'Extra folders an agent may write',
  writableHint: (max: number) =>
    `One folder per line (an absolute folder, or one under ~/), at most ${max}: a build cache (~/.cache/go-build, ~/.npm) or a custom agent’s data folder. Only what the agent needs: programs later run from here run unconfined. Agents’ and tools’ configuration (~/.claude, ~/.codex, ~/.config, ~/.local/bin) is never granted.`,
  socketsLabel: 'Allow local sockets',
  socketsHint: 'Lets a confined agent open Unix sockets: the Docker socket, ssh-agent, gpg-agent. Off keeps them closed.',
  socketsMac: 'On macOS the sandbox cannot close local sockets while the network is open: the Docker socket and ssh-agent stay reachable.',
  unavailable: (reason: string) =>
    `Not available here: ${reason}. With the switch on, agent tasks’ chats do not start; switch it off to run agents without the sandbox.`,
})

/** The status line under the switch. */
export function supportLine(s: AgentSandboxSupport | null): string {
  if (!s) return ''
  if (!s.available) return AGENT_SANDBOX_TEXT.unavailable(s.reason || 'no sandbox on this system')
  const gaps = s.gaps?.length ? ` Not closed on this system: ${s.gaps.join(' ')}` : ''
  return `Available: ${s.mechanism}.${gaps}`
}

/** Go's settings.MaxSandboxWritable. */
export const MAX_AGENT_WRITABLE = 10

const cleanPath = (v: string): boolean => v.length < 4096 && !/[\u0000-\u001f\u007f]/.test(v)

/** Same form as Go's settings.WritableFolder: absolute, or ~/ and a path, clean. */
export function isWritableFolder(v: string): boolean {
  if (!cleanPath(v)) return false
  const abs = v.startsWith('~/') ? v.slice(1) : v
  if (!abs.startsWith('/') || (abs === '/' && v.startsWith('~/'))) return false
  const parts = abs.split('/').slice(1)
  return abs === '/' || parts.every((p) => p !== '' && p !== '.' && p !== '..')
}

/** At most MAX_AGENT_WRITABLE distinct well-formed folders (Go's NormalizeSandboxWritable). */
export function coerceWritableFolders(v: unknown): string[] {
  const out: string[] = []
  for (const item of Array.isArray(v) ? v : []) {
    if (typeof item === 'string' && isWritableFolder(item) && !out.includes(item) && out.length < MAX_AGENT_WRITABLE) out.push(item)
  }
  return out
}

/** Why folders typed one per line cannot be saved; '' when they can (Go checks that they exist). */
export function writableFoldersProblem(lines: readonly string[]): string {
  if (lines.length > MAX_AGENT_WRITABLE) return `At most ${MAX_AGENT_WRITABLE} folders.`
  const bad = lines.find((l) => !isWritableFolder(l))
  if (bad !== undefined) return `${bad} is not an absolute, clean folder, or one under ~/.`
  const dup = lines.find((l, i) => lines.indexOf(l) !== i)
  return dup !== undefined ? `${dup} is listed twice.` : ''
}

/** The folders of a text field: one per line, blanks dropped. */
export const parseFolderLines = (draft: string): string[] =>
  draft
    .split('\n')
    .map((l) => l.trim())
    .filter(Boolean)

/** agentTasks.sandbox as Go reads it: missing or '' is off, an unknown value (a newer Flint's) is on. */
export function coerceSandboxMode(v: unknown): 'on' | 'off' {
  return v === undefined || v === null || v === '' || v === 'off' ? 'off' : 'on'
}
