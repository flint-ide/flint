// Workflows (Go: internal/features/workflows): the words and rules of the views, pure and
// testable with node:test. The shapes mirror the Go service's views (the generated binding
// classes fit them structurally). What the user may do with a run is decided in Go
// (RunView.actions); this file only words it and puts it in order.

import type { ScheduleView } from '../../../bindings/flint/internal/features/workflows/models'
import { RUN_VIEW, runStateText, runStateTone, type RunTone } from '../../lib/workflowRuns'
import { formatCost, formatTokens } from '../../lib/usage'

/** The run tab's view id (a TabKind). */
export { RUN_VIEW }

/** Bounds of Go (format.go, run.go, agenttask.MaxPrompt): the same limits, checked before the call for a short answer. The task is counted in bytes. */
export const MAX_TASK_BYTES = 8000
export const MAX_NOTE = 4000
export const MAX_NAME = 64

export interface HoldInfo {
  kind: string
  reason: string
  until?: number
  count?: number
}

export interface StepInfo {
  id: string
  title: string
  kind: string
  agent: string
  run: string
  onFail: string
  text: string
  state: string
  attempts: number
  chat: string
  runTab: string
  output: string
  skipped: boolean
  takenBy: string
  /** A script step in a listing: the command line its run configuration resolves to, or why it cannot be resolved. */
  command?: string
  commandProblem?: string
  /** The group of steps it runs at the same time with ('' alone), the files it must leave, when it runs ('' always). */
  parallel?: string
  artifacts?: string[]
  if?: string
  /** In a run: its condition did not hold (output says why); the files its latest attempt left. */
  notRun?: boolean
  kept?: ArtifactInfo[]
  /** A running step whose chat waits for the user's answer to a permission question (null or absent for none). */
  question?: QuestionInfo | null
  /** What may mean that a running step's agent is stuck ('' or absent for nothing). */
  stuck?: string
  /** A script step in a run: what Flint recognised as failing in its output ('' none); the attempts whose whole output is kept. */
  failures?: string
  outputs?: OutputInfo[]
  /** The step's model: key ('' none); in a run the model its latest attempt was asked to run on and the layer that chose it. */
  model?: string
  modelUsed?: string
  modelFrom?: string
  /** The repositories the step works in, by name (empty or absent: all of the run's, or its only one). */
  repos?: string[]
  /** What Flint checks itself at a gate, as the workflow file writes it, and the run configuration that serves its requests ('' none). */
  checks?: string[]
  server?: string
}

/** The permission question a running step's chat waits on (Go: QuestionView); answered through the chat (AgentChatAPI.Respond). */
export interface QuestionInfo {
  chat: string
  request: string
  title: string
  kind: string
  input: string
  since: number
  options: { id: string; name: string; kind: string }[]
}

/** The kept output of one attempt of a script step. */
export interface OutputInfo {
  attempt: number
  size: number
  /** Its middle was left out (longer than Flint keeps). */
  cut: boolean
  /** False when it did not fit the run's 32 MiB. */
  kept: boolean
}

/** The kept copy of a file a step left, as the run tab shows it: plain text, or an image as a data URL; the note says why there is neither, or only a part. */
export interface ArtifactShown {
  text: string
  note: string
  image?: string
}

/** A kept output as the run tab reads it (API.StepOutput). */
export interface OutputContent {
  step: string
  attempt: number
  size: number
  cut: boolean
  text: string
}

export interface ArtifactInfo {
  path: string
  size: number
  /** Flint keeps a copy (Show reads it); note says why not. */
  kept: boolean
  note: string
}

export interface LogInfo {
  at: number
  step?: string
  text: string
}

/** One repository of a run across several: its agent task's branch and state, and its pull request once there is one. */
export interface RepoInfo {
  name: string
  dir: string
  task: string
  branch: string
  base: string
  worktree: string
  taskState: string
  ahead: number
  pullRequest: string
  merged: boolean
}

/** What Go says about one repository's changes (API.RunChanges). */
export interface RepoChangeInfo {
  repo: string
  files: number
  ahead: number
  note: string
}

/** What Create pull requests… did for one repository (API.CreatePullRequests). */
export interface PullRequestInfo {
  repo: string
  url: string
  skipped: boolean
  error: string
}

export interface RunInfo {
  id: string
  workflow: string
  title: string
  description: string
  task: string
  dir: string
  agent: string
  /** Who started it: '' the user, 'agent', 'item', or 'schedule:<name>'. */
  origin: string
  state: string
  error: string
  current: number
  paused: boolean
  feedback: string
  taskState: string
  queued: boolean
  needsUser: boolean
  hold: HoldInfo | null
  actions: string[]
  /** The repositories of a run across several (absent or empty for a run in one), the lead first. */
  repos?: RepoInfo[]
  steps: StepInfo[]
  log: LogInfo[]
  created: number
  updated: number
}

export interface WorkflowInfo {
  name: string
  description: string
  source: string
  path: string
  steps: StepInfo[]
  /** Which steps a run here goes without, and why ('' or none: it has them all). */
  leftOut?: string
  problem: string
}

/** The kit Badge colors the views use (components/tasks/badges.tsx shares them). */
export type Tone = RunTone

// ---- runs

export const runStateLabel = (run: Pick<RunInfo, 'state' | 'queued'>): string => runStateText(run.state, run.queued)

export const runTone = (run: Pick<RunInfo, 'state' | 'queued'>): Tone => runStateTone(run.state, run.queued)

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']
const pad = (n: number) => String(n).padStart(2, '0')
const dayNumber = (d: Date) => Math.floor(new Date(d.getFullYear(), d.getMonth(), d.getDate()).getTime() / 86_400_000 + 0.5)

/**
 * A unix time (seconds) as local time: "15:40" today, "tomorrow 02:10", else "3 Feb 15:40".
 * now is the current time in milliseconds.
 */
export function formatWhen(unixSeconds: number, now: number = Date.now()): string {
  const d = new Date(unixSeconds * 1000)
  const clock = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  const days = dayNumber(d) - dayNumber(new Date(now))
  if (days === 0) return clock
  if (days === 1) return `tomorrow ${clock}`
  return `${d.getDate()} ${MONTHS[d.getMonth()]} ${clock}`
}

/** The step the run is at, or null when it is over. */
export function currentStep(run: Pick<RunInfo, 'steps' | 'current'>): StepInfo | null {
  return run.steps[run.current] ?? null
}

/** Who takes a step: the fallback agent, the step's own agent, else the run's. */
export function stepAgent(step: Pick<StepInfo, 'takenBy' | 'agent'>, runAgent: string): string {
  return step.takenBy || step.agent || runAgent
}

/** Hold reasons (Go's text) are shown in one line this long at most. */
const MAX_REASON_LINE = 160

const oneLine = (s: string): string => {
  const line = s.replace(/\s+/g, ' ').trim()
  return [...line].length > MAX_REASON_LINE ? `${[...line].slice(0, MAX_REASON_LINE - 1).join('')}…` : line
}

/** The pause of a run by a limit as a sentence: why and when it goes on by itself. */
export function holdText(run: Pick<RunInfo, 'hold' | 'steps' | 'current' | 'agent'>, now: number = Date.now()): string {
  const hold = run.hold
  if (!hold) return ''
  const step = currentStep(run)
  const who = (step && stepAgent(step, run.agent)) || 'the agent'
  const why = hold.kind === 'budget' ? oneLine(hold.reason) || 'the usage budget is spent' : `${who} reached its usage limit`
  const head = `Paused by a limit: ${why}`
  return hold.until && hold.until > 0 ? `${head} · resumes at ${formatWhen(hold.until, now)}` : head
}

/** What Go says about a limit that holdText does not already show (the budget's reason is in its first line). */
export function holdDetail(hold: HoldInfo | null): string {
  if (!hold) return ''
  return hold.kind === 'budget' && [...hold.reason.replace(/\s+/g, ' ').trim()].length <= MAX_REASON_LINE ? '' : capitalize(hold.reason)
}

/** Who started a run, as a sentence; '' for the user (nothing to say). */
export function originText(origin: string): string {
  if (origin === 'agent') return 'Started by an agent'
  if (origin === 'item') return 'Started from a project item'
  if (origin.startsWith('schedule:') && origin.length > 'schedule:'.length) return `Started by the schedule ${origin.slice('schedule:'.length)}`
  return ''
}

/** The one line a run shows under its title. */
export function runStatus(run: RunInfo, now: number = Date.now()): string {
  const line = statusLine(run, now)
  return run.paused && run.state === 'running' ? `${line} · pauses after this step` : line
}

function statusLine(run: RunInfo, now: number): string {
  const step = currentStep(run)
  const total = run.steps.length
  if (run.hold) return holdText(run, now)
  switch (run.state) {
    case 'done': return `All ${total} ${total === 1 ? 'step' : 'steps'} done`
    case 'stopped': return step ? `Stopped at step ${run.current + 1} of ${total} · ${step.title}` : 'Stopped'
    case 'failed': return step ? `Failed · ${step.title}` : 'Failed'
    case 'paused': return step ? `Paused · next: ${step.title}` : 'Paused'
    case 'waiting':
      if (!step) return 'Waiting for you'
      return step.kind === 'gate' ? `Waiting for your approval · ${step.title}` : `Waiting for you · ${step.title}`
    default:
      if (run.queued) return 'Waits for a free agent slot'
      return step ? `Step ${run.current + 1} of ${total} · ${step.title}` : 'Running'
  }
}

/** True for a run that is over. */
export const isFinished = (run: Pick<RunInfo, 'state'>): boolean => run.state === 'done' || run.state === 'stopped'

export interface RunGroup {
  id: 'needs' | 'running' | 'finished'
  title: string
  runs: RunInfo[]
}

/** Runs for the panel: the ones that need the user first, then the ones going on, then the finished; newest first in each. */
export function groupRuns(runs: readonly RunInfo[]): RunGroup[] {
  const newest = (a: RunInfo, b: RunInfo) => b.updated - a.updated
  const groups: RunGroup[] = [
    { id: 'needs', title: 'Needs you', runs: runs.filter(needsYou).sort(newest) },
    { id: 'running', title: 'Running', runs: runs.filter((r) => !needsYou(r) && !isFinished(r)).sort(newest) },
    { id: 'finished', title: 'Finished', runs: runs.filter((r) => !needsYou(r) && isFinished(r)).sort(newest) },
  ]
  return groups.filter((g) => g.runs.length > 0)
}

/** One run in a workflow's history strip (a kit StatusTracker item). */
export interface HistoryItem {
  id: string
  state: 'ok' | 'failed' | 'warn' | 'running' | 'skipped'
  title: string
}

function historyState(run: Pick<RunInfo, 'state' | 'needsUser'> & Partial<Pick<RunInfo, 'steps'>>): HistoryItem['state'] {
  if (run.state === 'done') return 'ok'
  if (run.state === 'failed') return 'failed'
  if (run.state === 'stopped') return 'skipped'
  return needsYou(run) || run.state === 'waiting' || run.state === 'paused' ? 'warn' : 'running'
}

/** How many runs a workflow's history strip shows. */
export const HISTORY_RUNS = 10

/** The newest `max` runs of one workflow in one folder, oldest first: what its row shows as a strip. */
export function workflowHistory(runs: readonly RunInfo[], dir: string, workflow: string, max: number = HISTORY_RUNS): HistoryItem[] {
  if (max <= 0) return []
  return runs
    .filter((r) => r.dir === dir && r.workflow === workflow)
    .sort((a, b) => a.created - b.created)
    .slice(-max)
    .map((r) => ({ id: r.id, state: historyState(r), title: `${r.title || r.workflow}: ${runStateLabel(r)}` }))
}

/**
 * Whether a run waits for the user: Go says so (a gate, a failure, a hold), or one of its steps' chats waits for
 * the answer to a permission question.
 */
export const needsYou = (run: Pick<RunInfo, 'needsUser'> & Partial<Pick<RunInfo, 'steps'>>): boolean =>
  run.needsUser || (run.steps ?? []).some((s) => !!s.question)

/** The question a run waits on, with its step, or null. */
export function waitingQuestion(run: Pick<RunInfo, 'steps'>): { step: StepInfo; question: QuestionInfo } | null {
  const step = run.steps.find((s) => !!s.question)
  return step?.question ? { step, question: step.question } : null
}

/**
 * The buttons of a step's question in the run tab: its options in Go's order, labelled by name (or kind), the
 * one-time allow as the primary one. "Always allow" is left to the chat itself.
 */
export function questionButtons(q: Pick<QuestionInfo, 'options'>): { id: string; name: string; primary: boolean }[] {
  return q.options
    .filter((o) => o.kind !== 'allow_always')
    .map((o) => ({ id: o.id, name: o.name || o.kind, primary: o.kind === 'allow_once' }))
}

/** How many runs wait for the user: the badge of the activity bar and the status bar item. */
export const needsYouCount = (runs: readonly (Pick<RunInfo, 'needsUser'> & Partial<Pick<RunInfo, 'steps'>>)[]): number => runs.filter(needsYou).length

/** "Workflows: 2 need you" (the status bar item). */
export const needsYouText = (n: number): string => `Workflows: ${n} ${n === 1 ? 'needs' : 'need'} you`

export const runTabTitle = (run: Pick<RunInfo, 'title' | 'workflow'>): string => run.title || run.workflow

/**
 * The tooltip of a run's row: its title, then the task when the task says more. A run started from the dialog takes
 * its title from the task, so the two are often the same text: it is shown once.
 */
export function runTooltip(run: Pick<RunInfo, 'title' | 'workflow' | 'description'>): string {
  const title = runTabTitle(run).trim()
  const task = run.description.trim()
  return task && task !== title ? `${title}\n\n${task}` : title
}

// ---- steps

export interface KindInfo {
  label: string
  /** A key of the icon map in StepParts.tsx (this file stays free of React). */
  icon: 'agent' | 'script' | 'review' | 'gate' | 'workflow'
}

const KINDS: Record<string, KindInfo> = {
  agent: { label: 'Agent', icon: 'agent' },
  script: { label: 'Script', icon: 'script' },
  review: { label: 'Review', icon: 'review' },
  gate: { label: 'Approval', icon: 'gate' },
  workflow: { label: 'Workflow', icon: 'workflow' },
}

export const stepKind = (kind: string): KindInfo => KINDS[kind] ?? { label: kind || 'Step', icon: 'agent' }

/** Who or what takes a step, for its card. defaultAgent: the run's agent, or '' in a preview before one is chosen. */
export function stepWho(step: Pick<StepInfo, 'kind' | 'takenBy' | 'agent' | 'run'>, defaultAgent: string): string {
  switch (step.kind) {
    case 'gate': return 'You'
    case 'script': return step.run ? `Runs “${step.run}”` : 'Runs a script'
    default: return stepAgent(step, defaultAgent) || 'The agent you choose'
  }
}

export interface StepBadge {
  label: string
  tone: Tone
}

/**
 * Stopping a run records the step that was running as failed (Go's state): in a stopped run that step was
 * stopped, not failed.
 */
export const stoppedStep = (run: Pick<RunInfo, 'state' | 'current'>, index: number, step: Pick<StepInfo, 'state'>): boolean =>
  run.state === 'stopped' && index === run.current && step.state === 'failed'

/** A step's state as a badge; null in a workflow's definition (no run, no state). stopped: see stoppedStep. */
export function stepBadge(step: Pick<StepInfo, 'state' | 'skipped' | 'notRun'>, stopped = false): StepBadge | null {
  if (step.skipped) return { label: 'Continued', tone: 'yellow' }
  if (step.notRun && step.state === 'done') return { label: 'Skipped', tone: 'grey' }
  if (stopped) return { label: 'Stopped', tone: 'grey' }
  switch (step.state) {
    case 'pending': return { label: 'Not started', tone: 'grey' }
    case 'running': return { label: 'Running', tone: 'blue' }
    case 'done': return { label: 'Done', tone: 'green' }
    case 'failed': return { label: 'Failed', tone: 'red' }
    default: return null
  }
}

/**
 * The label over a step's output: "" when there is nothing to show. A step that is waiting to be taken again
 * (after Send back… or Retry) still holds the last attempt's text, which is labelled as old.
 */
export function outputLabel(step: Pick<StepInfo, 'state' | 'attempts' | 'output'>): string {
  if (!step.output) return ''
  if (step.state !== 'pending') return 'The end of what it said'
  return step.attempts > 0 ? `What it said last time (attempt ${step.attempts})` : ''
}

/** The text with its first letter in upper case (Go's error texts start in lower case). */
export const capitalize = (text: string): string => (text ? text.charAt(0).toUpperCase() + text.slice(1) : text)

/** The step an on-fail key points at (an id or a title). */
export function findStep<T extends Pick<StepInfo, 'id' | 'title'>>(steps: readonly T[], key: string): T | undefined {
  return key ? steps.find((s) => s.id === key || s.title === key) : undefined
}

/** "fails → back to Implement"; '' when the step sends nothing back. */
export function onFailHint(step: Pick<StepInfo, 'onFail'>, steps: readonly Pick<StepInfo, 'id' | 'title'>[]): string {
  if (!step.onFail) return ''
  return `fails → back to ${findStep(steps, step.onFail)?.title ?? step.onFail}`
}

// ---- parallel groups, conditions, artifacts

/** A column of the diagram: one step, or the steps of a parallel group (Go: keys.go), from start to end (exclusive). */
export interface FlowColumn {
  start: number
  end: number
  /** The group's name; '' for a step alone. */
  group: string
}

/** The steps as columns: consecutive steps with the same parallel name stand in one column. */
export function flowColumns(steps: readonly Pick<StepInfo, 'parallel'>[]): FlowColumn[] {
  const out: FlowColumn[] = []
  steps.forEach((s, i) => {
    const group = s.parallel ?? ''
    const last = out[out.length - 1]
    if (group && last && last.group === group && last.end === i) last.end = i + 1
    else out.push({ start: i, end: i + 1, group })
  })
  return out
}

/** "if changed docs/**" on a card; '' for a step that always runs. */
export const conditionLabel = (step: Pick<StepInfo, 'if'>): string => (step.if ? `if ${step.if}` : '')

/** "leaves PLAN.md", "leaves PLAN.md +1" on a card; '' for a step that must leave nothing. */
export function artifactsLabel(step: Pick<StepInfo, 'artifacts'>): string {
  const list = step.artifacts ?? []
  if (list.length === 0) return ''
  return `leaves ${list[0]}${list.length > 1 ? ` +${list.length - 1}` : ''}`
}

/** A file size: "820 B", "12.4 KiB", "3.1 MiB". */
export function sizeText(bytes: number): string {
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KiB`
  return `${(bytes / (1024 * 1024)).toFixed(1)} MiB`
}

/** The files of a step for its detail: each declared path with what the latest attempt left of it. */
export function artifactRows(step: Pick<StepInfo, 'artifacts' | 'kept'>): { path: string; left: ArtifactInfo | null }[] {
  return (step.artifacts ?? []).map((path) => ({ path, left: step.kept?.find((k) => k.path === path) ?? null }))
}

/** The attempts of a step whose whole output can be shown, latest first. */
export function outputRows(step: Pick<StepInfo, 'outputs'>): OutputInfo[] {
  return (step.outputs ?? []).filter((o) => o.kept).reverse()
}

/** The note above a kept output: which attempt, and that its middle was left out when it was. */
export function outputNote(c: Pick<OutputContent, 'attempt' | 'size' | 'cut'>): string {
  const what = `The whole output of attempt ${c.attempt} (${sizeText(c.size)}).`
  return c.cut ? `${what} It was longer than Flint keeps: its middle was left out.` : what
}

/** The titles of the failed steps of the group the run is at (Continue anyway passes them all). */
export function failedInGroup(run: Pick<RunInfo, 'steps' | 'current'>): string[] {
  const at = run.steps[run.current]
  if (!at) return []
  const col = flowColumns(run.steps).find((c) => c.start <= run.current && run.current < c.end)
  if (!col) return []
  return run.steps.slice(col.start, col.end).filter((s) => s.state === 'failed').map((s) => s.title)
}

/** "Attempt 2" for a step taken more than once. */
export const attemptsText = (step: Pick<StepInfo, 'attempts'>): string => (step.attempts > 1 ? `Attempt ${step.attempts}` : '')

/** "2 steps". */
export const stepCount = (n: number): string => `${n} ${n === 1 ? 'step' : 'steps'}`

/** The step to show first in a run: the one it is at, else the last. */
export function initialStep(run: Pick<RunInfo, 'steps' | 'current'>): number {
  // A step whose chat waits for the user's answer is what the user came for.
  const asking = run.steps.findIndex((s) => !!s.question)
  if (asking >= 0) return asking
  return Math.max(0, Math.min(run.current, run.steps.length - 1))
}

export interface ChatButton {
  /** What Open chat opens: the step's own chat, the run's agent task and its chat, or nothing. */
  target: 'step' | 'task' | 'none'
  enabled: boolean
  /** The button's tooltip. */
  hint: string
}

/**
 * The Open chat button of a step. Go fills a step's chat only when the step ends, so while the task's own chat
 * still runs the first step, the button opens the run's agent task (as Open does in the Agent Tasks panel).
 */
export function chatButton(run: Pick<RunInfo, 'steps' | 'task' | 'queued'>, index: number): ChatButton {
  const step = run.steps[index]
  if (step?.chat) return { target: 'step', enabled: true, hint: 'Show the chat of this step' }
  if (index === 0 && run.task) {
    if (run.queued) return { target: 'none', enabled: false, hint: 'Waiting for a free slot: the agent has not started yet' }
    return { target: 'task', enabled: true, hint: "Show the agent task and the chat it is working in: this step's own chat is kept when the step ends" }
  }
  return { target: 'none', enabled: false, hint: 'This step has no chat yet' }
}

/** Check again is offered only to a run that failed at an agent or review step that has a chat: the agent may have finished there. */
export const canRecheck = (run: Pick<RunInfo, 'actions'>): boolean => run.actions.includes('recheck')

/** The line under the error of a run that can be checked again. */
export const AGENT_ANSWER_NOTE =
  "Answer the agent in the step's chat, then choose Check again. Retry takes the step again in a new chat; Continue anyway accepts it as it is."

/** The note at the top of a run that is done. */
export const DONE_NOTE = 'All steps are done. Next: look at the changes, then merge them or open a pull request.'

// ---- actions

export interface ActionInfo {
  name: string
  label: string
  tone: 'primary' | 'default' | 'danger'
  /** What it does, in a sentence: the button's tooltip. */
  hint: string
  /** The question asked first ('' = none). */
  confirm: string
  confirmLabel: string
}

const ACTIONS: Record<string, ActionInfo> = {
  approve: { name: 'approve', label: 'Approve', tone: 'primary', hint: 'Pass this step: the run goes on with the next one', confirm: '', confirmLabel: '' },
  resume: { name: 'resume', label: 'Resume', tone: 'primary', hint: 'Let the run go on', confirm: '', confirmLabel: '' },
  recheck: {
    name: 'recheck', label: 'Check again', tone: 'primary',
    hint: "Read the end of the step's chat again: if the agent has finished there, the run goes on", confirm: '', confirmLabel: '',
  },
  retry: { name: 'retry', label: 'Retry', tone: 'primary', hint: 'Take the failed step again', confirm: '', confirmLabel: '' },
  sendBack: { name: 'sendBack', label: 'Send back…', tone: 'default', hint: 'Take an earlier step again, with a note for its agent', confirm: '', confirmLabel: '' },
  skip: {
    name: 'skip', label: 'Continue anyway', tone: 'default', hint: 'Count the failed step as passed and go on',
    confirm: 'Continue although this step failed?\n\nThe step counts as passed and the run goes on with the next one.', confirmLabel: 'Continue Anyway',
  },
  pullRequests: {
    name: 'pullRequests', label: 'Create pull requests…', tone: 'default',
    hint: 'Open one pull request for each repository that has commits, each linking the others. Flint asks first.', confirm: '', confirmLabel: '',
  },
  pause: { name: 'pause', label: 'Pause', tone: 'default', hint: 'Pause the run before its next step; the running step ends first', confirm: '', confirmLabel: '' },
  stop: {
    name: 'stop', label: 'Stop', tone: 'danger', hint: 'End the run. The agent task and its files stay',
    confirm: 'Stop this run?\n\nThe step that is running is stopped and the run is over. The agent task and its files stay.', confirmLabel: 'Stop Run',
  },
  remove: {
    name: 'remove', label: 'Remove', tone: 'danger', hint: 'Forget this run. The agent task and its files stay',
    confirm: 'Remove this run from the list?\n\nThe agent task and its files stay.', confirmLabel: 'Remove Run',
  },
}

/** The tooltip of an action for this run: Approve on the last step finishes the run. */
export function actionHint(action: ActionInfo, run: Pick<RunInfo, 'steps' | 'current'>): string {
  if (action.name === 'approve' && run.current >= run.steps.length - 1) return 'Approve and finish the run'
  const failed = failedInGroup(run)
  if (failed.length > 1 && (action.name === 'skip' || action.name === 'retry')) {
    return action.name === 'skip' ? `Pass the failed steps ${failed.join(', ')} and go on` : `Take the failed steps ${failed.join(', ')} again`
  }
  return action.hint
}

/** The fixed order of the buttons: what moves the run first, what ends it last. */
const ACTION_ORDER = ['approve', 'resume', 'recheck', 'retry', 'sendBack', 'skip', 'pullRequests', 'pause', 'stop', 'remove']

/**
 * The actions Go offers, in the fixed order. Names Go may add later and this file does not know are left out.
 * Check again is the primary button when it is offered: Retry is then a plain one.
 */
export function orderedActions(actions: readonly string[]): ActionInfo[] {
  const recheck = actions.includes('recheck')
  return ACTION_ORDER.filter((n) => actions.includes(n)).map((n) => (recheck && n === 'retry' ? { ...ACTIONS[n], tone: 'default' as const } : ACTIONS[n]))
}

/** The action of a run that goes in the panel's row: the first primary one (Approve, Resume, Check again or Retry). */
export function primaryAction(actions: readonly string[]): ActionInfo | null {
  return orderedActions(actions).find((a) => a.tone === 'primary') ?? null
}

export interface SendBackChoice {
  id: string
  title: string
  kind: string
  index: number
}

/** The steps "Send back…" offers: every step from the first up to and including the current one (Go takes any of them). */
export function sendBackChoices(run: Pick<RunInfo, 'steps' | 'current'>): SendBackChoice[] {
  const last = Math.min(run.current, run.steps.length - 1)
  return run.steps.slice(0, last + 1).map((s, index) => ({ id: s.id, title: s.title, kind: s.kind, index }))
}

/** A choice as the dialog lists it: "2. Implement (Agent)". */
export const sendBackLabel = (c: SendBackChoice): string => `${c.index + 1}. ${c.title} (${stepKind(c.kind).label})`

/**
 * The step Send back… starts with: where the current step sends its failure, else the nearest agent step before it,
 * else the last agent step, else (no agent step at all) the nearest step before the current one.
 */
export function defaultSendBack(run: Pick<RunInfo, 'steps' | 'current'>): string {
  const choices = sendBackChoices(run)
  const agents = choices.filter((c) => c.kind === 'agent')
  const step = currentStep(run)
  const target = step && findStep(run.steps, step.onFail)
  if (target && agents.some((c) => c.id === target.id)) return target.id
  const pool = agents.length > 0 ? agents : choices
  const before = pool.filter((c) => c.index < run.current)
  return (before[before.length - 1] ?? pool[pool.length - 1])?.id ?? ''
}

export function noteProblem(note: string): string {
  return [...note].length > MAX_NOTE ? `At most ${MAX_NOTE} characters.` : ''
}

// ---- workflows

/** Where a workflow comes from, in the user's words. */
export function sourceLabel(source: string): string {
  switch (source) {
    case 'builtin': return 'built-in'
    case 'personal': return 'personal'
    case 'project': return 'this repository'
    default: return source
  }
}

/** A workflow can be started when it has no problem and some steps. */
export const usable = (w: Pick<WorkflowInfo, 'problem' | 'steps'>): boolean => !w.problem && w.steps.length > 0

/** The workflow Run Workflow… starts with: the asked one when usable, else the first usable one. */
export function pickWorkflow(list: readonly WorkflowInfo[], wanted: string): string {
  return (list.find((w) => w.name === wanted && usable(w)) ?? list.find(usable))?.name ?? ''
}

/** Why Run Workflow… cannot start yet; '' when it can. */
export function taskProblem(description: string): string {
  const text = description.trim()
  if (text === '') return 'Say what should be done.'
  if (new TextEncoder().encode(text).length > MAX_TASK_BYTES) return `The text is too long (at most ${MAX_TASK_BYTES} bytes).`
  return ''
}

/** Same rule as Go's file names for workflows: lowercase letters, digits and dashes, not starting with a dash. */
export function nameProblem(name: string): string {
  if (name === '') return 'Give the workflow a name.'
  if (name.length > MAX_NAME) return `At most ${MAX_NAME} characters.`
  if (!/^[a-z0-9][a-z0-9-]*$/.test(name)) return 'Use lowercase letters, digits and dashes, and start with a letter or a digit.'
  return ''
}

/** The sentence that says where a run happens. */
export const whereItRuns = (folderName: string): string => `A new branch and worktree of ${folderName}, like an agent task.`

/** Words for a workflow in a folder's list: description, else its steps. */
export function workflowMeta(w: Pick<WorkflowInfo, 'description' | 'source' | 'steps' | 'problem'>): string[] {
  return [w.description, sourceLabel(w.source), w.problem ? '' : stepCount(w.steps.length)].filter(Boolean)
}

/** Settings text of the restricted-mode note. */
export function restrictedNote(hidden: number): string {
  return hidden > 0
    ? `This folder is in Restricted Mode, so its ${hidden === 1 ? 'workflow is' : `${hidden} workflows are`} hidden. Trust the folder to use ${hidden === 1 ? 'it' : 'them'}.`
    : 'This folder is in Restricted Mode, so workflows from the repository are hidden. Trust the folder to use them.'
}

/** The log of a run as lines: time and text, oldest first. */
export function logLines(run: Pick<RunInfo, 'log'>, now: number = Date.now()): { time: string; text: string; key: string }[] {
  return run.log.map((e, i) => ({ time: formatWhen(e.at, now), text: e.text, key: `${e.at}:${i}` }))
}

/** The run id a run tab holds (its data is JSON a session kept); '' when it is not valid. */
export function runIdOf(data: unknown): string {
  const id = typeof data === 'object' && data !== null ? (data as { runId?: unknown }).runId : undefined
  return typeof id === 'string' ? id : ''
}

// ---- Coordinate with Agent…

/** Go's MaxGoal. */
export const MAX_GOAL = 2000

/** Why a goal cannot be sent; '' when it can. */
export function goalProblem(goal: string): string {
  if (goal.trim() === '') return 'Say what the goal is.'
  if ([...goal].length > MAX_GOAL) return `At most ${MAX_GOAL} characters.`
  return ''
}

/** Go refuses a folder in Restricted Mode: the dialog then offers Trust Folder…. */
export const isRestrictedError = (message: string): boolean => /Restricted Mode|not trusted/i.test(message)

/** The note when the workflow tools are off (CoordinatePrompt.toolOn false). The names are the Settings labels. */
export const COORDINATE_TOOL_OFF =
  'The prompt is in the chat draft, but the agent can only start and steer runs after you switch on "Run and steer workflows" in Settings ▸ Agent Context ▸ Actions (and "Share Flint\'s context with agents").'

/** What Coordinate with Agent… does, in one sentence. */
export const COORDINATE_EXPLAIN =
  'An agent starts and watches workflow runs for this goal. It asks you before each action and cannot approve for you. To let it hand out project items too, switch on "Delegate project items" in Settings ▸ Agent Context.'

// ---- schedules

const DAY_NAMES: Record<string, string> = { mon: 'Mon', tue: 'Tue', wed: 'Wed', thu: 'Thu', fri: 'Fri', sat: 'Sat', sun: 'Sun' }

/** "every day", "weekdays" or "Mon, Wed". */
export function daysText(days: readonly string[]): string {
  const known = Object.keys(DAY_NAMES).filter((d) => days.includes(d))
  if (known.length === 0 || known.length === 7) return 'every day'
  if (known.join() === 'mon,tue,wed,thu,fri') return 'weekdays'
  if (known.join() === 'sat,sun') return 'weekends'
  return known.map((d) => DAY_NAMES[d]).join(', ')
}

/** "02:30 every day": when a schedule starts a run. */
export const scheduleWhen = (s: Pick<ScheduleView, 'at' | 'days'>): string => `${s.at} ${daysText(s.days)}`

/** A unix time as "today 02:30", "tomorrow 02:30" or "3 Feb 02:30". */
export function formatDayTime(unixSeconds: number, now: number = Date.now()): string {
  const clock = formatWhen(unixSeconds, now)
  return /^\d\d:\d\d$/.test(clock) ? `today ${clock}` : clock
}

/** "Next: today 02:30", or why there is none. */
export function nextText(s: Pick<ScheduleView, 'next'>, now: number = Date.now()): string {
  return s.next > 0 ? `Next: ${formatDayTime(s.next, now)}` : 'Cannot run now: its folder is not open and trusted in Flint'
}

/** "Did not start last time: the folder is not open in Flint"; '' when the last time started. */
export function skippedText(s: Pick<ScheduleView, 'lastSkipped'>): string {
  const reason = s.lastSkipped.trim().replace(/\.$/, '')
  return reason ? `Did not start last time: ${reason}` : ''
}

/** "Last run: yesterday…" as time; '' when it never started a run. */
export function lastRunText(s: Pick<ScheduleView, 'lastRun' | 'lastAt'>, now: number = Date.now()): string {
  return s.lastRun ? `Last run: ${s.lastAt > 0 ? formatDayTime(s.lastAt, now) : s.lastRun}` : ''
}

/** The lines under a schedule: when it runs next, why it did not start, its last run. */
export function scheduleLines(s: ScheduleView, now: number = Date.now()): string[] {
  return [nextText(s, now), skippedText(s), lastRunText(s, now)].filter(Boolean)
}

/** The warning of a schedule whose workflow or run configuration changed since it was saved. */
export const SCHEDULE_CHANGED_NOTE = 'The workflow or a command it runs changed since you saved this schedule. It will not run until you accept the change.'

// ---- script steps

/** How script steps run (Listing.sandbox). */
export type SandboxState = 'on' | 'off' | 'unavailable' | 'unconfined'

export interface ScriptLine {
  key: string
  /** The sentence in parts, so the command is drawn as text inside <code>: before, command, after. */
  before: string
  command: string
  after: string
}

export interface ScriptNotice {
  lines: ScriptLine[]
  /** What the sandbox does for these steps. */
  sandbox: string
  /** True when the sandbox is not on: the notice is a warning with a way to the settings. */
  warn: boolean
}

const SANDBOX_TEXT: Record<SandboxState, string> = {
  on: "Script steps run in a sandbox: they can write only in the run's folder and temp folders, and reach only their own loopback unless you allow more in Settings ▸ Workflows.",
  off: 'Script steps run without a sandbox, with your access to this computer. The sandbox is switched off in Settings ▸ Workflows.',
  unconfined: 'Script steps run without a sandbox, with your access to this computer: Flint has no sandbox for Windows and you allowed script steps to run without one (Settings ▸ Windows).',
  unavailable: 'The sandbox is not available on this computer, so script steps will fail: switch off “Run script steps in a sandbox” in Settings ▸ Workflows to run them without one (Flint asks you once per folder).',
}

/** The sentence about the sandbox; '' for a value this file does not know. */
export const sandboxText = (sandbox: string): string => (sandbox in SANDBOX_TEXT ? SANDBOX_TEXT[sandbox as SandboxState] : '')

/** With the sandbox off: what Flint does before the first run in a folder, or that the user already said yes there. */
export const UNSANDBOXED_ASKS = 'Flint asks you once before the first such run in this folder.'
export const UNSANDBOXED_ALLOWED = 'You allowed scripts without a sandbox in this folder.'
export const consentText = (sandbox: string, allowed: boolean): string => (sandbox !== 'off' && sandbox !== 'unconfined' ? '' : allowed ? UNSANDBOXED_ALLOWED : UNSANDBOXED_ASKS)

/**
 * What the script steps of a workflow run, before the run starts: one line per script step and per server of a gate, one per
 * request and query Flint makes at a gate, then the sandbox. null when there is none. A command Go could not resolve shows its problem instead; Go decides
 * whether the run may start.
 */
export function scriptNotice(steps: readonly Pick<StepInfo, 'id' | 'title' | 'kind' | 'run' | 'command' | 'commandProblem' | 'checks' | 'server'>[], sandbox: string): ScriptNotice | null {
  const lines = steps
    .map((s, i) => ({ s: { ...s, run: s.run || s.server }, i }))
    .filter(({ s }) => s.run)
    .map(({ s, i }): ScriptLine => {
      const key = `${s.id}:${i}`
      if (s.commandProblem) return { key, before: `${s.title} cannot run: ${s.commandProblem}`, command: '', after: '' }
      if (s.command) return { key, before: `${s.title} runs `, command: s.command, after: ' on the code the agent wrote.' }
      return { key, before: `${s.title} runs the run configuration “${s.run}” on the code the agent wrote.`, command: '', after: '' }
    })
  const sends = steps.flatMap((s, i) =>
    (s.checks ?? []).map((c, k): ScriptLine => ({ key: `${s.id}:${i}:${k}`, before: `At ${s.title}, Flint checks `, command: c, after: '' })),
  )
  if (lines.length === 0 && sends.length === 0) return null
  // Without anything that runs, the sandbox has nothing to do with it.
  if (lines.length === 0) return { lines: sends, sandbox: '', warn: false }
  return { lines: [...lines, ...sends], sandbox: sandboxText(sandbox), warn: sandbox !== 'on' }
}

// ---- the diagram view of one workflow

/** The workflow tab's view id (a TabKind). */
export const WORKFLOW_VIEW = 'workflow-view'

/** What a workflow tab remembers: the folder and the workflow's name (JSON, so a session keeps it). */
export interface WorkflowViewData {
  dir: string
  name: string
}

/** The tab key of a workflow in a folder (one tab each). */
export const workflowViewKey = (dir: string, name: string): string => `${dir}\u0000${name}`

/** The tab's title: "Workflow: <name>". */
export const workflowViewTitle = (name: string): string => `Workflow: ${name}`

/** The folder and name a workflow tab holds; null when its data is not valid. */
export function workflowViewData(data: unknown): WorkflowViewData | null {
  if (typeof data !== 'object' || data === null) return null
  const { dir, name } = data as Record<string, unknown>
  return typeof dir === 'string' && dir && typeof name === 'string' && name ? { dir, name } : null
}

export const WORKFLOW_GONE = 'This workflow is not offered for the folder any more.'

/** The head of the diagram view: the name, the source badge, the description and the step count. */
export interface WorkflowHeader {
  name: string
  source: string
  description: string
  steps: string
}

export function workflowHeader(w: Pick<WorkflowInfo, 'name' | 'source' | 'description' | 'steps'>): WorkflowHeader {
  return { name: w.name, source: sourceLabel(w.source), description: w.description.trim(), steps: stepCount(w.steps.length) }
}

/** What the view shows: still reading, the read failed, the workflow is gone or cannot run, or the diagram. */
export type WorkflowViewState =
  | { kind: 'loading' }
  | { kind: 'error'; text: string }
  | { kind: 'missing'; text: string }
  | { kind: 'ready'; workflow: WorkflowInfo; /** why it cannot run ('' when it can) */ problem: string }

export function workflowViewState(listed: { workflows: readonly WorkflowInfo[] } | null, readError: string, name: string): WorkflowViewState {
  const workflow = listed?.workflows.find((w) => w.name === name)
  if (workflow) return { kind: 'ready', workflow, problem: workflow.problem || (workflow.steps.length === 0 ? 'It has no steps.' : '') }
  if (!listed) return readError ? { kind: 'error', text: readError } : { kind: 'loading' }
  return { kind: 'missing', text: WORKFLOW_GONE }
}

/** The step the diagram selects first: none (the text is shown when a card is picked), clamped when the workflow got shorter. */
export const clampStep = (picked: number | null, count: number): number | null => (picked === null || picked < 0 || picked >= count ? null : picked)

/** Whether a path is a workflow file: <folder>/.flint/workflows/<name>.md. */
export const isWorkflowFile = (path: string): boolean => /(^|\/)\.flint\/workflows\/[^/]+\.md$/i.test(path)

/** The workflow a file defines, by its path as the listing reports it. */
export const workflowForPath = <T extends Pick<WorkflowInfo, 'path'>>(list: readonly T[], path: string): T | undefined =>
  list.find((w) => w.path === path)

/** The folder a workflow file belongs to (the part before .flint/workflows), '' for any other path. */
export function workflowFileRoot(path: string): string {
  const at = path.search(/\/\.flint\/workflows\/[^/]+\.md$/i)
  return at > 0 ? path.slice(0, at) : ''
}

/** What a step without text of its own says: an agent or review step gets the task, a script runs its command, a gate waits. */
export function noTextNote(kind: string): string {
  if (kind === 'script') return 'A script step has no text: it runs the command shown on its card.'
  if (kind === 'gate') return 'An approval step has no text: the run waits here until you approve.'
  return 'This step has no text of its own: the task is what the agent gets.'
}

// ---- models and cost (Go: models.go, cost.go)

/** The model a step would run on now (API.StepModels). */
export interface StepModelInfo {
  step: string
  agent: string
  engine: string
  /** '' = the agent's own default. */
  model: string
  /** The layer that chose it: step, agent, settings or cli. */
  from: string
  note: string
  /** Per-step models are off (workflows.useStepModels): the step's own model is left out. */
  off: boolean
}

/** The usage totals the cost view needs (the Go usage.Totals). */
export interface CostTotals {
  inputTokens: number
  outputTokens: number
  costUsd: number
  estimatedUsd?: number
  turns: number
}

export interface StepCostInfo {
  step: string
  totals: CostTotals
  chats: number
  models: string[]
  estimated: boolean
}

export interface RunCostInfo {
  steps: StepCostInfo[]
  other: CostTotals
  total: CostTotals
  estimated: boolean
  unpriced: boolean
  partial: boolean
}

/** What a step's model is as the file says it, for the diagram: "model: strong" ('' without one). */
export const modelKey = (step: Pick<StepInfo, 'model'>): string => (step.model ? `model: ${step.model}` : '')

/**
 * The model of a step in a run: the model its latest attempt was asked to run on, else the file's key
 * ('' when the step names none: it runs on its agent's own).
 */
export const modelLabel = (step: Pick<StepInfo, 'model' | 'modelUsed'>): string => step.modelUsed || step.model || ''

/**
 * What a step will run on, for Run Workflow…: the tier (or name) it asked for and the model that gives on the
 * agent: "strong · opus", "balanced · sonnet", "gpt-5-codex" (the agent's own), "the agent's default".
 */
export function previewModel(m: StepModelInfo, stepModel: string): string {
  if (m.engine === '' && m.from === 'cli') return stepModel ? "the agent's own model" : ''
  if (m.off || !stepModel) return m.model ? `the agent's model · ${m.model}` : "the agent's default"
  const asked = stepModel === m.model ? '' : `${stepModel} · `
  if (m.from === 'step') return `${asked}${m.model}`
  return m.model ? `the agent's model · ${m.model}` : "the agent's default"
}

/** The tooltip of a preview: why the step's model did not apply, or that per-step models are off. */
export const previewNote = (m: StepModelInfo): string =>
  m.off ? 'Per-step models are off (Settings ▸ Workflows): this step runs on the agent\'s model.' : m.note

/** "412k tokens · $3.10"; "≈$3.10" when some money is an estimate; '' for nothing spent. */
export function costLabel(t: CostTotals, estimated: boolean): string {
  const tokens = t.inputTokens + t.outputTokens
  if (tokens === 0 && t.costUsd === 0 && !t.estimatedUsd) return ''
  const spent = t.costUsd + (t.estimatedUsd ?? 0)
  const money = spent > 0 ? `${estimated ? '≈' : ''}${formatCost(spent)}` : ''
  return [tokens > 0 ? `${formatTokens(tokens)} tokens` : '', money].filter(Boolean).join(' · ')
}

/** The cost of one step in a run ('' when it has none). */
export function stepCostLabel(cost: RunCostInfo | null | undefined, id: string): string {
  const c = cost?.steps.find((s) => s.step === id)
  return c ? costLabel(c.totals, c.estimated) : ''
}

/** What to say, in words, about the cost's quality: partial, estimated, unpriced. */
export function costNotes(c: Pick<RunCostInfo, 'estimated' | 'unpriced' | 'partial'>): string[] {
  const notes: string[] = []
  if (c.estimated) notes.push('≈ marks an estimate from the prices in Settings ▸ Usage: the agent reported no cost.')
  if (c.unpriced) notes.push('Some tokens have no price (Settings ▸ Usage), so the cost is more than shown.')
  if (c.partial) notes.push('Partial: the run forgot its oldest chats, so a step may have cost more.')
  return notes
}

// ---- per-step metrics (Go: metrics.go)

/** One row of API.Metrics: a step of a workflow taken by one agent. */
export interface MetricsRowInfo {
  workflow: string
  step: string
  title: string
  agent: string
  runs: number
  attempts: number
  sentBack: number
  sentBackRuns: number
  sentBackRate: number
  /** The average seconds over durationRuns runs; runs stored before durations existed are not among them. */
  avgSeconds: number
  durationRuns: number
  usage: CostTotals
  estimated: boolean
  unpriced: boolean
  partial: boolean
}

export interface MetricsInfo {
  /** How many stored runs the rows come from. */
  runs: number
  rows: MetricsRowInfo[]
}

/** "45s", "12m 05s", "2h 03m" from seconds. */
export function secondsLabel(s: number): string {
  const n = Math.max(0, Math.round(s))
  if (n >= 3600) return `${Math.floor(n / 3600)}h ${String(Math.floor((n % 3600) / 60)).padStart(2, '0')}m`
  if (n >= 60) return `${Math.floor(n / 60)}m ${String(n % 60).padStart(2, '0')}s`
  return `${n}s`
}

/** A table line of the metrics card, every cell already worded. */
export interface MetricsLine {
  key: string
  step: string
  agent: string
  runs: string
  attempts: string
  /** "2 (50%)": the times work was sent back to the step, and the share of runs where it happened. */
  sentBack: string
  /** '–' when no run recorded a time. */
  avg: string
  cost: string
}

/** The lines for one workflow, in the order Go sent them (the order of its steps). */
export function metricsLines(m: MetricsInfo | null | undefined, workflow: string): MetricsLine[] {
  return (m?.rows ?? [])
    .filter((r) => r.workflow === workflow)
    .map((r) => ({
      key: `${r.step}\u0000${r.agent}`,
      step: r.title || r.step,
      agent: r.agent || '–',
      runs: String(r.runs),
      attempts: String(r.attempts),
      sentBack: `${r.sentBack} (${Math.round(r.sentBackRate * 100)}%)`,
      avg: r.durationRuns > 0 ? secondsLabel(r.avgSeconds) : '–',
      cost: costLabel(r.usage, r.estimated) || '–',
    }))
}

/** What the figures are based on, said plainly: the stored runs only, and the notes on cost quality. */
export function metricsNotes(m: MetricsInfo, workflow: string): string[] {
  const rows = m.rows.filter((r) => r.workflow === workflow)
  const notes = [`Based on the ${m.runs} stored ${m.runs === 1 ? 'run' : 'runs'} Flint keeps and the usage it still has: older runs are not counted.`]
  if (rows.some((r) => r.durationRuns < r.runs)) notes.push('Time is averaged over the runs that recorded it; runs from before Flint recorded times are left out.')
  return [...notes, ...costNotes({ estimated: rows.some((r) => r.estimated), unpriced: rows.some((r) => r.unpriced), partial: rows.some((r) => r.partial) })]
}

// ---- runs across several repositories

/** The other workspace folders a run may also work in: every open folder but the one it starts in. Go checks each one (trusted, a git repository, another repository). */
export function otherFolders(roots: readonly string[], dir: string): string[] {
  const clean = (p: string) => p.replace(/\/+$/, '')
  return roots.filter((r) => clean(r) !== clean(dir) && clean(r) !== '')
}

/** "api + web": the repositories of a run on the panel's row ('' for a run in one). */
export function runReposLabel(run: { repos?: readonly Pick<RepoInfo, 'name'>[] }): string {
  return (run.repos ?? []).map((r) => r.name).join(' + ')
}

/** Where a step works: "in api", "in web, api"; '' when it works in all of the run's repositories (or in its only one). */
export function stepReposLabel(step: { repos?: readonly string[] }): string {
  const repos = step.repos ?? []
  return repos.length > 0 ? `in ${repos.join(', ')}` : ''
}

const plural = (n: number, one: string, many: string) => `${n} ${n === 1 ? one : many}`

/** A repository of a run in a line: its branch from its base, the commits beyond it, the files changed when known. */
export function repoLine(repo: Pick<RepoInfo, 'branch' | 'base' | 'ahead' | 'taskState'>, change?: Pick<RepoChangeInfo, 'files' | 'note'> | null): string {
  const parts = [repo.branch ? `${repo.branch} ← ${repo.base || '?'}` : 'no branch']
  if (repo.ahead > 0) parts.push(plural(repo.ahead, 'commit', 'commits'))
  if (change && !change.note) parts.push(change.files === 0 ? 'no files changed' : plural(change.files, 'file', 'files') + ' changed')
  if (repo.taskState) parts.push(repo.taskState)
  return parts.join(' · ')
}

/** What the toast says after Create pull requests…: one line per repository. */
export function pullRequestsSummary(results: readonly PullRequestInfo[]): string {
  return results
    .map((p) => (p.url ? `${p.repo}: ${p.url}` : p.skipped ? `${p.repo}: left out (${p.error})` : `${p.repo}: failed (${p.error})`))
    .join('\n')
}
