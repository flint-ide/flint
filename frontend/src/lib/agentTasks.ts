// Agent tasks: an agent on its own branch in its own git worktree (TaskAPI in
// Go). Pure helpers for the Tasks panel and the settings, testable with node:test.
import type { CIRepairView } from './ciRepair'
import { isWithin } from './fileTree'
import { formatCost, formatTokens } from './usage'
import { globProblem } from './expectedPaths'
import { emptyChat } from './agentReducer'
import type { SavedChat } from './sessionSnapshot'
import { coerceAllowedHosts, coerceSandboxCaches, coerceSandboxMode, coerceSandboxNetwork, coerceWorkspaceChats, coerceWritableFolders } from './agentSandbox'
import { isAbsolute } from './paths'
import { isWindows } from './platform'

/** Mirrors Go's TaskView. */
export interface TaskView {
  id: string
  title: string
  prompt: string
  agent: string
  branch: string
  base: string
  worktree: string
  checkout: string
  createdAt: number
  pullRequest: string
  state: string
  error: string
  stale: boolean
  ahead: number
  merged: boolean
  /** Links the tasks started together from one description ('' for a task on its own). */
  group: string
  /**
   * Links the tasks, one per repository, that one agent works on in one chat ('' for a task
   * with a chat of its own). The lead's worktree holds that chat; the others have none.
   */
  joint: string
  lead: boolean
  /**
   * Go starts this task's chat itself, also on Start now (a joint group's, or a project item's, whose first
   * message Flint composes with the project's context): the window starts none for it.
   */
  flintStarts: boolean
  /**
   * The agent's id of the task's latest chat ('' before the first) and the program it ran on:
   * Open resumes that conversation when no chat of the task is open (after a restart).
   */
  session: string
  engine: string
  /** What the task's chats used so far. */
  tokens: number
  costUsd: number
  /** Why a queued task does not start by itself (repository not open, Restricted Mode, budget); '' when it waits for a slot. */
  blocked?: string
  /** The task's own ports, told to what runs in its worktree ("20010-20019"; '' for none). */
  ports: string
  /**
   * Where the task stands with the repository's command that prepares its worktree: 'asks' (not allowed by
   * the user), 'pending', 'running', 'done', 'failed', or '' when there is none.
   */
  preparation: string
  preparationError: string
  /** The end of a failed command's output (redacted by Go). */
  preparationOutput: string
  /** Keep CI green for the task's pull request; null when it was never on or was cleared. */
  ciRepair?: CIRepairView | null
}

/** The counts of Go's git.DiffStat the panel shows. */
export interface ChangeCounts {
  count: number
  added: number
  deleted: number
}

export type TaskState = 'queued' | 'idle' | 'working' | 'waiting' | 'finished' | 'failed' | 'interrupted'

const STATES: Record<TaskState, { label: string; hint: string }> = {
  queued: { label: 'queued', hint: 'Waits for a working task to settle: its chat has not started and nothing was sent' },
  idle: { label: 'idle', hint: 'No turn is running' },
  working: { label: 'working', hint: 'The agent is working' },
  waiting: { label: 'waiting for you', hint: 'The agent asks for your approval in its chat' },
  finished: { label: 'finished', hint: 'The agent finished its turn: review the changes' },
  failed: { label: 'failed', hint: 'The agent stopped with an error' },
  interrupted: {
    label: 'interrupted',
    hint: "The agent's turn was cut off before it ended (Flint quit or the chat closed): Open resumes the conversation",
  },
}

export function stateInfo(state: string): { state: TaskState; label: string; hint: string } {
  const s = (state in STATES ? state : 'idle') as TaskState
  return { state: s, ...STATES[s] }
}

/** "3 files +12 −4"; '' while unknown. */
export function formatChanges(c: ChangeCounts | undefined): string {
  if (!c) return ''
  if (c.count === 0) return 'no changes'
  return `${c.count} ${c.count === 1 ? 'file' : 'files'} +${c.added} −${c.deleted}`
}

export interface TaskActions {
  open: boolean
  diff: boolean
  merge: boolean
  pr: boolean
  remove: boolean
  /** Hand the failure to the agent. */
  askAgent: boolean
  /** Start a queued task although no slot is free. */
  startNow: boolean
  /** Run the command that prepares the worktree: the button's text, '' for none. */
  prepare: string
}

/** Which row actions make sense now (Go checks again when one runs). */
export function taskActions(t: TaskView): TaskActions {
  const live = !t.stale
  const busy = t.state === 'working' || t.state === 'waiting'
  const queued = t.state === 'queued'
  const hasWork = live && t.ahead > 0 && !busy
  return {
    // Opening a queued task would start a chat by hand; Start now does it properly.
    open: live && !queued,
    diff: live && !queued,
    merge: hasWork,
    pr: hasWork && !t.pullRequest,
    remove: true,
    askAgent: live && !queued && (t.state === 'failed' || t.state === 'interrupted' || t.preparation === 'failed'),
    startNow: live && queued,
    prepare: !live || busy ? '' : t.preparation === 'asks' ? 'Prepare…' : t.preparation === 'failed' ? 'Prepare again' : '',
  }
}

/** What the row says about the worktree's preparation; null when there is nothing to say (none, waiting, done). */
export function preparationNote(t: TaskView): { text: string; failed: boolean } | null {
  switch (t.preparation) {
    case 'running':
      return { text: 'Preparing the worktree (see the run panel)…', failed: false }
    case 'asks':
      return { text: 'Worktree not prepared: the command needs your yes', failed: false }
    case 'failed':
      return { text: `Worktree not prepared: ${t.preparationError}`, failed: true }
  }
  return null
}

/** "12k tokens · $0.42" of a task's chats; '' when it used nothing yet. */
export function formatTaskUsage(t: Pick<TaskView, 'tokens' | 'costUsd'>): string {
  if (t.tokens <= 0 && t.costUsd <= 0) return ''
  const parts = [`${formatTokens(t.tokens)} tokens`]
  if (t.costUsd > 0) parts.push(formatCost(t.costUsd))
  return parts.join(' · ')
}

/** The most tasks one description starts (Go's agenttask.MaxGroup). */
export const MAX_GROUP = 6

/**
 * The agents a new task goes to: every chosen agent, `attempts` times each
 * (agent by agent, so the first attempts of all come first in the queue).
 * Go creates one task per entry.
 */
export function planAgents(chosen: string[], attempts: number): string[] {
  const agents = [...new Set(chosen.filter(Boolean))]
  const n = Math.max(1, Math.floor(attempts) || 1)
  const out: string[] = []
  for (let i = 0; i < n; i++) out.push(...agents)
  return out
}

/** Why a plan cannot start; null when it can. */
export function planProblem(plan: string[]): string | null {
  if (plan.length === 0) return 'Choose an agent.'
  if (plan.length > MAX_GROUP) return `One task starts at most ${MAX_GROUP} agents: choose fewer agents or attempts.`
  return null
}

/** What Start will do, under the form: '' for one task that starts at once. */
export function planNote(plan: string[], maxParallel: number): string {
  if (plan.length <= 1) return ''
  const queued = maxParallel > 0 && plan.length > maxParallel ? ` At most ${maxParallel} work at the same time; the rest wait in the queue.` : ''
  return `Starts ${plan.length} tasks from the same commit, each on its own branch and worktree, to compare.${queued}`
}

/** A row of the panel: a task on its own, or the tasks of one group together. */
export interface TaskGroupRow {
  /** The group id; '' for a task on its own. */
  group: string
  /** Set (and group is '') for the tasks of one joint group: one agent, one chat, lead first. */
  joint?: string
  tasks: TaskView[]
}

/**
 * The panel's rows from the task list: tasks of a group are shown together, where
 * the first of them stands in the list, oldest first (the order they were
 * created in, so agents keep their place). A group with one task left is a
 * plain task.
 */
export function groupRows(tasks: TaskView[]): TaskGroupRow[] {
  const members = new Map<string, TaskView[]>()
  const joints = new Map<string, TaskView[]>()
  for (const t of tasks) {
    if (t.joint) joints.set(t.joint, [...(joints.get(t.joint) ?? []), t])
    else if (t.group) members.set(t.group, [...(members.get(t.group) ?? []), t])
  }
  const rows: TaskGroupRow[] = []
  const done = new Set<string>()
  for (const t of tasks) {
    // A joint group (one agent across repositories) wins over a comparison group.
    const joint = t.joint && (joints.get(t.joint)?.length ?? 0) > 1 ? t.joint : ''
    if (joint) {
      if (done.has(`j:${joint}`)) continue
      done.add(`j:${joint}`)
      const all = joints.get(joint)!
      rows.push({ group: '', joint, tasks: [...all.filter((m) => m.lead), ...all.filter((m) => !m.lead)] })
      continue
    }
    const group = !t.joint && t.group && (members.get(t.group)?.length ?? 0) > 1 ? t.group : ''
    if (!group) {
      rows.push({ group: '', tasks: [t] })
      continue
    }
    if (done.has(group)) continue
    done.add(group)
    // Stable: tasks created in the same second keep the order Go listed them in.
    rows.push({ group, tasks: [...members.get(group)!].sort((a, b) => a.createdAt - b.createdAt) })
  }
  return rows
}

/**
 * The task whose worktree holds the chat of t: the lead of t's joint group (t itself for a
 * task with a chat of its own, or when the lead is not in the list).
 */
export function jointLead<T extends { id: string; joint: string; lead: boolean }>(t: T, all: readonly T[]): T {
  if (!t.joint || t.lead) return t
  return all.find((o) => o.joint === t.joint && o.lead) ?? t
}

/** A member of a joint group whose lead is not known has no chat to open. */
export const lacksChat = (t: Pick<TaskView, 'joint' | 'lead'>): boolean => !!t.joint && !t.lead

/**
 * Whether the window starts a chat for a task Go just started from the queue: not for a task of
 * a joint group, whose one chat Go already started in the lead's worktree, nor for one Go starts
 * itself because its first message is Flint's (a project item's, with the project's context).
 */
export const startsOwnChat = (t: Pick<TaskView, 'joint' | 'flintStarts'>): boolean => !t.joint && !t.flintStarts

/** The sentence of the remove confirmation about a joint group; '' for a task with a chat of its own. */
export function removeJointNote(info: Pick<RemoveInfo, 'jointTasks' | 'stopsJointChat'>): string {
  const n = info.jointTasks
  if (n <= 0) return ''
  const others = n === 1 ? '1 other task' : `${n} other tasks`
  if (info.stopsJointChat) return `It shares one agent chat with ${others}: removing it stops that chat for all of them. The other tasks and their worktrees stay.`
  return `It is one of a group of tasks that one agent works on together: the ${n === 1 ? 'other task stays' : `other ${n} tasks stay`}.`
}

/** The other tasks of t's group. */
export function groupMates(t: TaskView, tasks: TaskView[]): TaskView[] {
  return t.group ? tasks.filter((o) => o.group === t.group && o.id !== t.id) : []
}

/** A short name for a task within its group: the agent, numbered when it has several attempts. */
export function attemptLabels(tasks: TaskView[]): Record<string, string> {
  const total = new Map<string, number>()
  for (const t of tasks) total.set(t.agent, (total.get(t.agent) ?? 0) + 1)
  const seen = new Map<string, number>()
  const out: Record<string, string> = {}
  for (const t of tasks) {
    const n = (seen.get(t.agent) ?? 0) + 1
    seen.set(t.agent, n)
    out[t.id] = (total.get(t.agent) ?? 0) > 1 ? `${t.agent} #${n}` : t.agent
  }
  return out
}

/** "2 working · 1 queued · 1 finished" for a group's header. */
export function groupSummary(tasks: TaskView[]): string {
  const order: string[] = ['working', 'waiting', 'queued', 'finished', 'failed', 'interrupted', 'idle', 'stale']
  const counts = new Map<string, number>()
  for (const t of tasks) {
    const key = t.stale ? 'stale' : stateInfo(t.state).state
    counts.set(key, (counts.get(key) ?? 0) + 1)
  }
  return order
    .filter((k) => counts.has(k))
    .map((k) => `${counts.get(k)} ${k === 'waiting' ? 'waiting for you' : k}`)
    .join(' · ')
}

/** Mirrors Go's agenttask.FileChange. */
export interface FileChange {
  origPath: string
  added: number
  deleted: number
  binary: boolean
  untracked: boolean
}

/** One cell of the comparison table: what a task did to a file. */
export function changeCell(c: FileChange | null | undefined): string {
  if (!c) return '—'
  if (c.binary) return 'bin'
  return `+${c.added} −${c.deleted}`
}

/** The message offering to remove the tasks that were not kept. */
export function removeOthersQuestion(kept: TaskView, others: TaskView[]): string {
  const n = others.length
  return `Kept "${kept.branch}". Remove the other ${n === 1 ? 'task' : `${n} tasks`} of this comparison (${others
    .map((o) => o.branch)
    .join(', ')})? Their chats are stopped and their worktrees deleted; Flint asks again before deleting uncommitted work or an unmerged branch.`
}

/** The message a failed task's chat gets (in the draft, for the user to review). */
export function failurePrompt(t: TaskView): string {
  if (t.state === 'interrupted') {
    return `You were working on this task: "${t.title}". Your last turn was cut off before it ended (Flint quit or the chat closed). Check what is already done in the worktree, then continue the task.`
  }
  if (t.state !== 'failed' && t.preparation === 'failed') {
    const output = t.preparationOutput ? `\n\nThe end of its output:\n\n${t.preparationOutput}` : ''
    return `You are working on this task: "${t.title}". The command that prepares this worktree (the run configuration with "preparesWorktree" in .flint/run.json) failed: ${t.preparationError}.${output}\n\nFind out why, and prepare the worktree yourself if you can. Do not copy secrets such as .env files into it.`
  }
  const why = t.error ? `It stopped with this error:\n\n${t.error}\n\n` : 'It stopped with an error. '
  return `You were working on this task: "${t.title}". ${why}Find out what went wrong, fix it if you can, and continue the task.`
}

/**
 * The task's remembered conversation as a chat to reopen (dormant: the agent resumes it with the
 * next message), or null before the task had a chat. Its messages are the agent's to remember.
 */
export function resumableChat(t: TaskView): SavedChat | null {
  if (!t.session) return null
  return { id: t.session, agent: t.agent, engine: t.engine || undefined, cwd: t.worktree, chat: emptyChat, draft: '' }
}

/** Ids of the tasks whose worktree contains one of the changed paths. */
export function tasksTouchedBy(paths: string[], tasks: TaskView[]): string[] {
  return tasks.filter((t) => paths.some((p) => isWithin(t.worktree, p))).map((t) => t.id)
}

/** One list from the lists of several workspace folders (one repository lists the same tasks), newest first. */
export function mergeTaskLists(lists: TaskView[][]): TaskView[] {
  const byId = new Map<string, TaskView>()
  for (const list of lists) for (const t of list) if (!byId.has(t.id)) byId.set(t.id, t)
  return [...byId.values()].sort((a, b) => b.createdAt - a.createdAt || a.title.localeCompare(b.title))
}

/** Drops the changes of removed tasks; the same object when nothing went. */
export function pruneChanges<T>(changes: Record<string, T>, tasks: TaskView[]): Record<string, T> {
  const ids = new Set(tasks.map((t) => t.id))
  const keys = Object.keys(changes)
  if (keys.every((k) => ids.has(k))) return changes
  return Object.fromEntries(keys.filter((k) => ids.has(k)).map((k) => [k, changes[k]]))
}

/** Mirrors Go's RemoveInfo. */
export interface RemoveInfo {
  stale: boolean
  changes: number
  /** Ignored files and folders (.env, build output): deleted with the worktree too. */
  ignored: number
  unmerged: number
  /** The other tasks of the task's joint group (0 for a task with a chat of its own). */
  jointTasks: number
  /** A chat shared with the group is open: removing the task stops it for all of them. */
  stopsJointChat: boolean
}

/** The extra questions removing a task needs: null when nothing would be lost. */
export function removeQuestions(info: RemoveInfo): { discard: string | null; branch: string | null } {
  const lost = [
    info.changes > 0 ? `${info.changes} uncommitted change(s) or new file(s)` : '',
    info.ignored > 0 ? `${info.ignored} ignored file(s) or folder(s), such as .env or build output` : '',
  ].filter(Boolean)
  const discard = lost.length ? `Its worktree has ${lost.join(' and ')}. Delete them with it?` : null
  let branch: string | null = null
  if (info.unmerged > 0) branch = `The branch has ${info.unmerged} commit(s) that are not in its base. Delete the branch too?`
  if (info.unmerged < 0) branch = 'Flint could not tell whether the branch was merged (its base is gone). Delete the branch too?'
  return { discard, branch }
}

/** Mirrors Go's settings.AgentTasks. */
export interface AgentTaskSettings {
  /** Where task worktrees go ('' = "<repo>.worktrees" next to the main checkout). */
  worktreeDir: string
  /** Starts every task branch, e.g. 'agent/'. */
  branchPrefix: string
  /** How many tasks may work at the same time; more wait in the queue. 0 = no limit. */
  maxParallel: number
  /**
   * 'on' runs the agents of agent tasks' chats in the OS sandbox (lib/agentSandbox.ts), 'off' does not, 'auto' is on
   * where the system can do it properly and '' is this installation's default (on for a new one, where it can).
   */
  sandbox: '' | 'auto' | 'on' | 'off'
  /** More folders a confined agent may write. */
  sandboxWritable: string[]
  /** Where a confined agent's build tools keep their caches: folders of their own, or the user's. */
  sandboxCaches: 'separate' | 'yours'
  /** 'on' confines chats in workspace folders too: the folder writable, its .git read-only. */
  sandboxWorkspaceChats: 'on' | 'off'
  /** A confined agent may open Unix sockets (Linux). */
  sandboxLocalSockets: boolean
  /** What a confined agent may reach: any host, or only its engine's and sandboxAllowedHosts. */
  sandboxNetwork: 'open' | 'allowlist'
  /** Hosts a confined agent may reach besides its engine's, with 'allowlist'. */
  sandboxAllowedHosts: string[]
  /** Paths the review of a task puts first, besides the built-in ones: globs; '!' in front takes one out. */
  sensitivePaths: string[]
  /** Create PR adds what Flint recorded about the task to the description. */
  pullRequestEvidence: boolean
  /** How many minutes the command that prepares a task's worktree may take. */
  prepareMinutes: number
}

/** Go's settings.MaxSensitivePaths. */
export const MAX_SENSITIVE_PATHS = 50

/** Why Go would refuse globs typed one per line; '' when it would not (settings.checkSensitivePath). */
export function sensitivePathsProblem(globs: readonly string[]): string {
  if (globs.length > MAX_SENSITIVE_PATHS) return `At most ${MAX_SENSITIVE_PATHS} paths.`
  for (const g of globs) {
    const glob = g.replace(/^!/, '')
    const problem = glob ? globProblem(glob) : 'Name a path after the !'
    if (problem) return problem
  }
  return ''
}

function coerceSensitivePaths(v: unknown): string[] {
  const globs = (Array.isArray(v) ? v : []).filter((g): g is string => typeof g === 'string' && !sensitivePathsProblem([g]))
  return [...new Set(globs)].slice(0, MAX_SENSITIVE_PATHS)
}

export const DEFAULT_AGENT_TASKS: AgentTaskSettings = Object.freeze({
  worktreeDir: '',
  branchPrefix: 'agent/',
  maxParallel: 3,
  sandbox: '',
  sandboxWritable: Object.freeze([]) as unknown as string[],
  sandboxCaches: 'separate',
  sandboxWorkspaceChats: 'off',
  sandboxLocalSockets: false,
  sandboxNetwork: 'open',
  sandboxAllowedHosts: Object.freeze([]) as unknown as string[],
  sensitivePaths: Object.freeze([]) as unknown as string[],
  pullRequestEvidence: true,
  prepareMinutes: 10,
})

/** Go's maxMaxParallel. */
export const MAX_PARALLEL_LIMIT = 32

/** Same rule as Go's checkMaxParallel. */
export function validMaxParallel(n: unknown): n is number {
  return typeof n === 'number' && Number.isInteger(n) && n >= 0 && n <= MAX_PARALLEL_LIMIT
}

/** Go's settings.maxPrepareMinutes. */
export const MAX_PREPARE_MINUTES = 120

/** Same rules as Go's checkBranchPrefix. */
export function validBranchPrefix(p: string): boolean {
  return (
    p.length <= 40 &&
    /^[A-Za-z0-9._/-]*$/.test(p) &&
    !/^[-/.]/.test(p) &&
    !/\.\.|\/\/|\/\./.test(p) &&
    !p.includes('.lock/') &&
    !p.endsWith('.')
  )
}

/** Same rules as Go's checkWorktreeDir. */
export function validWorktreeDir(d: string): boolean {
  if (d === '') return true
  return d.length <= 1024 && !/[\x00-\x1f\x7f]/.test(d) && (isAbsolute(d) || d === '~' || d.startsWith('~/') || (isWindows() && d.startsWith('~\\')))
}

export function coerceAgentTasks(v: unknown): AgentTaskSettings {
  if (typeof v !== 'object' || v === null) return DEFAULT_AGENT_TASKS
  const o = v as Record<string, unknown>
  const d = DEFAULT_AGENT_TASKS
  return {
    worktreeDir: typeof o.worktreeDir === 'string' && validWorktreeDir(o.worktreeDir) ? o.worktreeDir : d.worktreeDir,
    branchPrefix: typeof o.branchPrefix === 'string' && validBranchPrefix(o.branchPrefix) ? o.branchPrefix : d.branchPrefix,
    maxParallel: validMaxParallel(o.maxParallel) ? o.maxParallel : d.maxParallel,
    sandbox: coerceSandboxMode(o.sandbox),
    sandboxWritable: coerceWritableFolders(o.sandboxWritable),
    sandboxCaches: coerceSandboxCaches(o.sandboxCaches),
    sandboxWorkspaceChats: coerceWorkspaceChats(o.sandboxWorkspaceChats),
    sandboxLocalSockets: o.sandboxLocalSockets === true,
    sandboxNetwork: coerceSandboxNetwork(o.sandboxNetwork),
    sandboxAllowedHosts: coerceAllowedHosts(o.sandboxAllowedHosts),
    sensitivePaths: coerceSensitivePaths(o.sensitivePaths),
    pullRequestEvidence: o.pullRequestEvidence !== false,
    prepareMinutes:
      typeof o.prepareMinutes === 'number' && Number.isInteger(o.prepareMinutes) && o.prepareMinutes >= 1 && o.prepareMinutes <= MAX_PREPARE_MINUTES
        ? o.prepareMinutes
        : d.prepareMinutes,
  }
}
