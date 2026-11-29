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
  /** 'open' (or missing, from an older Flint) or 'allowlist' (agentTasks.sandboxNetwork). */
  network?: string
  /** With the allowlist: the effective hosts, the engine's first. */
  hosts?: string[] | null
  /** With the allowlist: what stays reachable on this computer ("Flint's MCP server"). */
  forwarded?: string[] | null
  /** A workspace chat: its .git is read-only, the agent edits files and you commit. */
  gitReadOnly?: boolean
  /** Where its build tools keep their caches: 'separate' (folders only confined agents use) or 'yours'. */
  caches?: string
  /** Commits it makes on a task's branch are not signed. */
  unsignedCommits?: boolean
}

/** Mirrors Go's AgentSandboxSupport (SettingsAPI.AgentSandboxSupport). */
export interface AgentSandboxSupport {
  available: boolean
  mechanism: string
  reason: string
  gaps: string[] | null
  localSocketsAlwaysOpen: boolean
  /** "Only listed hosts" can be enforced here; allowlistReason says why not. */
  allowlist?: boolean
  allowlistReason?: string
  /** Agent tasks are confined now (the setting, this installation's default and the system together). */
  tasksOn?: boolean
  /** What the unset setting means here; defaultReason says why it is off on a new installation. */
  defaultOn?: boolean
  defaultReason?: string
  /** What "auto" gives here, and why it is off. */
  autoOn?: boolean
  autoReason?: string
  /** Chats in workspace folders can be confined here; workspaceReason says why not. */
  workspace?: boolean
  workspaceReason?: string
}

/** Mirrors Go's CacheView (SettingsAPI.AgentSandboxCaches): one folder of "Your own caches". */
export interface CacheView {
  tool: string
  path: string
  state: 'granted' | 'missing' | 'refused' | string
  reason: string
}

/** The label of the chip; no chip means the agent is not confined. */
export const SANDBOX_CHIP = 'Sandboxed'

/** The tooltip of the chip, one line each. */
export function sandboxLines(v: SandboxView): string[] {
  const writes = v.writes?.length ? v.writes.join(', ') : 'nothing'
  return [
    `The agent runs in the operating system's sandbox (${v.mechanism || 'sandbox'}).`,
    `Writes only to: ${writes}.`,
    ...(v.gitReadOnly ? ["Git: .git is read-only here. The agent edits files and you commit (Flint's Git panel or your terminal)."] : []),
    ...(v.caches === 'yours' ? ['Build caches: your own (Go, npm, pnpm, yarn, pip, cargo caches). It can change what your own builds load from them.'] : []),
    ...(v.caches === 'separate' ? ["Build caches: separate folders that only confined agents use, so the first build is cold and none of your own builds load from them."] : []),
    ...(v.unsignedCommits ? ["Commits it makes on the task's branch are not signed (signing needs keys the sandbox closes). Sign when you merge."] : []),
    "Cannot read: keys, credentials, shell history, keychains, browser profiles, Flint's folder.",
    'Can still read: your environment variables (a token exported in your shell profile), its own login (~/.claude/.credentials.json, ~/.codex/auth.json) and your other files.',
    ...networkLines(v),
    `Local sockets: ${v.localSockets ? 'open' : 'closed'}.`,
    "Flint's tools that run things for the agent (tests, run configurations, HTTP and SQL requests) are refused: they would run outside the sandbox.",
    'Every action is still asked or approved by your approval policy.',
    ...(v.gaps ?? []).map((g) => `Not closed on this system: ${g}`),
    ...(v.notes ?? []).map((n) => `Not granted: ${n}`),
  ]
}

/** The tooltip's network line(s) for the sandbox's network mode. */
export function networkLines(v: SandboxView): string[] {
  if (v.network !== 'allowlist') return ['Network: on (needed for the model provider). It can send anything it can read to any host.']
  const hosts = v.hosts?.length ? v.hosts.join(', ') : 'no host'
  const kept = v.forwarded?.length ? `; ${v.forwarded.join(' and ')} stays reachable` : ''
  return [
    `Network: only through Flint's proxy, to ${hosts} (agentTasks.sandboxAllowedHosts adds more)${kept}. Each of them can receive what the agent reads, even with another account's key: this narrows egress, it is not data-loss prevention.`,
  ]
}

/** The tooltip as one string (the title attribute). */
export const sandboxTitle = (v: SandboxView): string => sandboxLines(v).join('\n')

/** Settings ▸ Agents ▸ Agent tasks. The way out matches Go's agentSandboxOff. */
export const AGENT_SANDBOX_TEXT = Object.freeze({
  label: 'Run agent tasks in a sandbox',
  hint:
    'The agent of every chat in an agent task’s worktree (New Agent Task, Delegate, workflow agent and review steps) runs in the operating system’s sandbox: ' +
    'it writes only its worktree, git’s objects and its task’s branches, temp folders, its login file, a private copy of ~/.claude or ~/.codex for the task and the folders below, ' +
    'and cannot read keys, credentials, shell history, keychains, browser profiles or Flint’s folder. It can still read your environment variables and its own login, and the network ' +
    'stays on for the model provider, so it can send what it reads. Flint runs none of the worktree’s code outside the sandbox (language servers, terminals, run configurations). ' +
    'A chat that cannot be confined does not start. ' +
    'Applies to chats started or resumed after the change; confined chats end when you close the window.',
  groupLabel: 'Sandbox',
  workspaceLabel: 'Confine chats in workspace folders',
  workspaceHint:
    'Also runs the agent of every chat in a workspace folder (not in an agent task’s worktree) in the sandbox. Its folder is writable and its .git is not: the agent reads git and edits files, and you commit from the Git panel or the terminal. ' +
    'It works only where the chat’s folder is the top of a git working tree (not a subfolder, not a folder without git). Flint’s own language servers, terminals and run configurations there still run what the agent wrote, with your rights, when you start them. ' +
    'A chat that cannot be confined does not start. Applies to chats started or resumed after the change.',
  workspaceUnavailable: (reason: string) => `Not available here: ${reason}. With the switch on, workspace chats do not start; switch it off to run them without the sandbox.`,
  cachesLabel: 'Build caches',
  cachesHint:
    'Go, npm, pnpm, yarn, pip and cargo keep downloaded and compiled code in caches that later builds load without checking it again. By default a confined agent gets cache folders of its own, which only confined agents use: builds work, the first one is cold and nothing you run unconfined reads them. ' +
    'Your own caches grants the folders below instead: faster, but less safe.',
  cachesSeparate: 'Separate for confined agents',
  cachesYours: 'Your own caches',
  cachesWarning:
    'A confined agent can then change what your own builds load from these caches (compiled Go packages, downloaded sources, built wheels): choose it only if you would run the agent’s builds anyway. Only cache folders are granted, never configuration or credentials.',
  commitsHint: 'Commits a confined agent makes on its task’s branch are not signed (signing needs ~/.gnupg, ~/.ssh or an agent’s socket, which the sandbox closes). Sign when you merge or squash.',
  writableLabel: 'Extra folders an agent may write',
  writableHint: (max: number) =>
    `One folder per line (an absolute folder, or one under ~/), at most ${max}: a custom agent’s data folder (build caches have their own “Build caches” option). Only what the agent needs: programs later run from here run unconfined. Agents’ and tools’ configuration (~/.claude, ~/.codex, ~/.config, ~/.local/bin) is never granted.`,
  socketsLabel: 'Allow local sockets',
  socketsHint:
    'Lets a confined agent open Unix sockets: the Docker socket, ssh-agent, gpg-agent. Off keeps them closed. Cannot be combined with Only listed hosts: a local socket (the session bus, the Docker socket) can start programs outside the sandbox.',
  socketsMac: 'On macOS the sandbox cannot close local sockets while the network is open: the Docker socket and ssh-agent stay reachable.',
  networkLabel: 'Network for confined agents',
  networkHint:
    'Open lets a confined agent reach any host, so it can send what it reads. Only listed hosts sends its traffic through a proxy that Flint runs and lets through only HTTPS to its engine’s model provider (Claude Code: api.anthropic.com and its login hosts; Codex: api.openai.com and its login hosts) and the hosts below. ' +
    'Linux only: the agent runs in a network namespace of its own with local sockets closed, so it cannot go around the proxy. Not available on macOS, whose sandbox lets the agent ask other programs to connect for it, nor with Allow local sockets. Flint’s MCP server stays reachable. Refused connections are shown in the chat with the host to add. ' +
    'It narrows where the agent can connect; it is not data-loss prevention: the agent can still send what it reads to the allowed hosts themselves, for example to the model provider with another API key.',
  networkOpen: 'Open (any host)',
  networkAllowlist: 'Only listed hosts',
  hostsLabel: 'Hosts a confined agent may reach',
  hostsHint: (max: number) =>
    `One per line, at most ${max}: a host name (registry.npmjs.org), *.suffix (every host below example.com, but not example.com itself) or either with :port (443 without). HTTPS only; IP addresses are refused, and so are names that resolve to a loopback, private, link-local (cloud metadata) or other special address; write an internationalized name in its xn-- form. Each host you add can receive what the agent reads.`,
  allowlistUnavailable: (reason: string) =>
    `Only listed hosts is not available here: ${reason}. A chat with it selected does not start; select Open to run agents on this system.`,
  allowlistWithSockets:
    'Only listed hosts cannot be combined with Allow local sockets: a local socket (the session bus, the Docker socket) lets the agent start programs outside the sandbox. A chat with both does not start; switch one of them off.',
  noticeTitle: 'Run agent tasks in a sandbox?',
  noticeBody:
    'Flint can run the agent of every agent task in the operating system’s sandbox: it writes only its worktree and cannot read your keys and credentials. It is off for you so nothing changes on its own; each agent gets build caches of its own, so builds keep working (Settings ▸ Agents ▸ Agent tasks ▸ Sandbox). See “The sandbox for agent tasks” in the AI agents guide.',
  noticeTurnOn: 'Turn on',
  noticeNotNow: 'Not now',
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

/**
 * The line under the network select: whether "Only listed hosts" can be enforced here (never on macOS, never without
 * the seccomp socket filter) and, with it selected, whether it clashes with agentTasks.sandboxLocalSockets.
 */
export function allowlistLine(s: AgentSandboxSupport | null, tasks?: { sandboxNetwork: string; sandboxLocalSockets: boolean }): string {
  if (!s || !s.available) return ''
  if (s.allowlist === false) return AGENT_SANDBOX_TEXT.allowlistUnavailable(s.allowlistReason || 'this system cannot isolate the network')
  if (tasks?.sandboxNetwork === 'allowlist' && tasks.sandboxLocalSockets) return AGENT_SANDBOX_TEXT.allowlistWithSockets
  return s.allowlist ? 'Only listed hosts: available.' : ''
}

/** The line under the network select is a warning (the allowlist would refuse to start a chat). */
export function allowlistWarns(s: AgentSandboxSupport | null, tasks: { sandboxNetwork: string; sandboxLocalSockets: boolean }): boolean {
  if (!s || !s.available) return false
  return s.allowlist === false || (tasks.sandboxNetwork === 'allowlist' && tasks.sandboxLocalSockets)
}

/** Go's egress.MaxRules. */
export const MAX_ALLOWED_HOSTS = 50

/**
 * Same rules as Go's egress.ParseRule: the entry as it is saved (lowercase, no trailing dot, no ":443"),
 * or null when Go refuses it. A host name, *.suffix, or either with :port.
 */
export function normalizeAllowedHost(entry: string): string | null {
  const e = entry.trim().toLowerCase()
  if (e === '' || e.length > 260 || e === '*' || /[^\x00-\x7f]/.test(e) || e.startsWith('[') || (e.match(/:/g) ?? []).length > 1) return null
  let host = e
  let port = 443
  const colon = e.indexOf(':')
  if (colon >= 0) {
    const p = e.slice(colon + 1)
    port = Number(p)
    if (!/^[1-9][0-9]*$/.test(p) || port > 65535) return null
    host = e.slice(0, colon)
  }
  const wild = host.startsWith('*.')
  if (wild) host = host.slice(2)
  if (host.endsWith('.')) host = host.slice(0, -1)
  if (host === '' || host.length > 253) return null
  const labels = host.split('.')
  if (!labels.every((l) => /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$/.test(l))) return null
  if (/^([0-9]+|0x[0-9a-f]*)$/.test(labels[labels.length - 1])) return null // an IP address, or one in disguise (2130706433, 0x7f000001)
  if (host === 'localhost' || host.endsWith('.localhost') || (wild && labels.length < 2)) return null
  return (wild ? '*.' : '') + host + (port === 443 ? '' : ':' + port)
}

/** At most MAX_ALLOWED_HOSTS distinct valid entries, as saved (Go's NormalizeAllowedHosts). */
export function coerceAllowedHosts(v: unknown): string[] {
  const out: string[] = []
  for (const item of Array.isArray(v) ? v : []) {
    const h = typeof item === 'string' ? normalizeAllowedHost(item) : null
    if (h !== null && !out.includes(h) && out.length < MAX_ALLOWED_HOSTS) out.push(h)
  }
  return out
}

/** Why hosts typed one per line cannot be saved; '' when they can. */
export function allowedHostsProblem(lines: readonly string[]): string {
  if (lines.length > MAX_ALLOWED_HOSTS) return `At most ${MAX_ALLOWED_HOSTS} hosts.`
  const bad = lines.find((l) => normalizeAllowedHost(l) === null)
  if (bad !== undefined) return `${bad} is not a host name, *.suffix or either with :port (IP addresses, localhost, *.com and non-ASCII names are refused).`
  const saved = lines.map((l) => normalizeAllowedHost(l))
  const dup = saved.find((l, i) => saved.indexOf(l) !== i)
  return dup !== undefined ? `${dup} is listed twice.` : ''
}

/** agentTasks.sandboxNetwork as Go reads it: missing or '' is open, an unknown value (a newer Flint's) is allowlist. */
export function coerceSandboxNetwork(v: unknown): 'open' | 'allowlist' {
  return v === undefined || v === null || v === '' || v === 'open' ? 'open' : 'allowlist'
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

/**
 * agentTasks.sandbox as Go reads it: missing or '' is this installation's default (the App decides it), 'auto' is on
 * where the system can do it properly, 'off' is off, an unknown value (a newer Flint's) is on.
 */
export function coerceSandboxMode(v: unknown): '' | 'auto' | 'on' | 'off' {
  if (v === undefined || v === null || v === '') return ''
  return v === 'off' || v === 'auto' ? v : 'on'
}

/** agentTasks.sandboxCaches as Go reads it: an unknown value is 'separate', which grants less. */
export function coerceSandboxCaches(v: unknown): 'separate' | 'yours' {
  return v === 'yours' ? 'yours' : 'separate'
}

/** agentTasks.sandboxWorkspaceChats as Go reads it: missing or '' is off, an unknown value is on. */
export function coerceWorkspaceChats(v: unknown): 'on' | 'off' {
  return v === undefined || v === null || v === '' || v === 'off' ? 'off' : 'on'
}

/** Whether agent tasks are confined with this saved value on this system (the switch shows it). */
export function tasksConfined(value: string, s: AgentSandboxSupport | null): boolean {
  switch (value) {
    case 'off':
      return false
    case '':
      return s?.defaultOn === true
    case 'auto':
      return s?.autoOn === true
    default:
      return true
  }
}

/** The line under the agent tasks switch: what it is by default here, or why it is off. */
export function defaultSandboxLine(value: string, s: AgentSandboxSupport | null): string {
  if (!s) return ''
  if (!s.available) return ''
  if (value === 'on' || value === 'off') return ''
  if (tasksConfined(value, s)) return 'On by default on this system.'
  const reason = value === 'auto' ? s.autoReason : s.defaultReason
  return reason ? `Off by default here: ${reason}.` : 'Off: this installation was set up before the sandbox was on by default. Turn it on to confine agent tasks.'
}

/** The line under the workspace switch: why it is unavailable here ('' when it is available). */
export function workspaceLine(s: AgentSandboxSupport | null): string {
  if (!s) return ''
  if (!s.available) return AGENT_SANDBOX_TEXT.workspaceUnavailable(s.reason || 'no sandbox on this system')
  if (s.workspace === false) return AGENT_SANDBOX_TEXT.workspaceUnavailable(s.workspaceReason || 'this system cannot keep .git read-only')
  return ''
}

/** One folder of the "Your own caches" list, as Settings shows it. */
export function cacheLine(c: CacheView): string {
  switch (c.state) {
    case 'granted':
      return `${c.path} (granted)`
    case 'missing':
      return `${c.path} (not there yet)`
    default:
      return `${c.path} (refused: ${c.reason})`
  }
}
