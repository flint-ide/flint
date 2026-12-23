// Workflows (Go: internal/features/workflows): the panel's and the run tab's state and actions.
// Go emits "workflows:changed" (a run id, or "" for the list) after every change of a run; the
// views reload from it. Nothing polls.
import { createStore } from '../../lib/store'
import * as API from '../../../bindings/flint/internal/features/workflows/api'
import { EventsOn } from '../../wails/runtime'
import { askAgent } from '../../lib/askAgent'
import { useSettings } from '../../store/settings'
import { errorMessage } from '../../api/backend'
import { confirmAction, showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { useWorkspace } from '../../store/workspace'
import { useAgentChat, chatTabId, chatLocalId } from '../../store/agentChat'
import * as Chat from '../../../bindings/flint/agentchatapi'
import { addLeavable, dropSince } from '../../store/since'
import { showRun, useRun } from '../../store/run'
import { activeContextPath, activeRoot, rootFor } from '../../store/activeRoot'
import { trustFolder } from '../../store/trust'
import type { TestCheckInfo } from '../../lib/testCheck'
import { askAgentAboutTest, loadTasks, openTask as openAgentTask, showFolder, toggleChanges, useTasks } from '../../store/agentTasks'
import { useAgentDefs, loadAgentDefs } from '../../store/agentDefs'
import type { ScheduleView } from '../../../bindings/flint/internal/features/workflows/models'
import { evidenceState } from './evidence'
import { isImage } from '../../lib/previewFiles'
import type { GateSummaryInfo } from './gate'
import { chatButton, pullRequestsSummary, sizeText, orderedActions, runTabTitle, RUN_VIEW, WORKFLOW_VIEW, isWorkflowFile, needsYou, workflowForPath, workflowViewKey, workflowViewTitle, type ArtifactShown, type OutputContent, type QuestionInfo, type RepoChangeInfo, type RepoInfo, type MetricsInfo, type RunCostInfo, type RunInfo, type StepInfo, type StepModelInfo, type WorkflowInfo } from './workflows'
import { joinPath } from '../../lib/paths'

export interface Listing {
  workflows: WorkflowInfo[]
  problems: string[]
  restricted: boolean
  hidden: number
  /** How script steps run: 'on', 'off' or 'unavailable'. */
  sandbox: string
  /** With the sandbox off: the user already allowed script steps without it in this folder. */
  unsandboxedOK: boolean
}

export interface Listed {
  listing: Listing | null
  /** Why the last read failed ('' when it worked); the previous listing stays. */
  error: string
}

/** Where a dialog is drawn: the panel hosts Run Workflow… and New Workflow…, the run tab hosts Send back…. */
export type WorkflowDialog =
  | { kind: 'run'; dir: string; workflow: string }
  | { kind: 'new'; dir: string }
  | { kind: 'coordinate'; dir: string }
  | { kind: 'sendBack'; run: string }

interface WorkflowsState {
  /** The runs, newest first; null before the first answer. */
  runs: RunInfo[] | null
  /** Why the runs could not be read ('' when they could). */
  error: string
  /** The workflows of a folder, by folder. */
  lists: Record<string, Listed>
  /** Runs with an action under way, by id. */
  busy: Record<string, boolean>
  dialog: WorkflowDialog | null
  /** The schedules with their next start; null before the first answer. */
  schedules: ScheduleView[] | null
  /** What each run cost, by run id (read when its tab is shown). */
  costs: Record<string, RunCostInfo>
  /** The per-step metrics of the stored runs; read when the user asks for them (it reads every run's usage). */
  metrics: MetricsInfo | null
}

export const useWorkflows = createStore<WorkflowsState>(() => ({ runs: null, error: '', lists: {}, busy: {}, dialog: null, schedules: null, costs: {}, metrics: null }))

// ---- reading

let runsSeq = 0

/** Reads the runs; the previous ones stay when the read fails. */
export async function loadRuns(): Promise<void> {
  const seq = ++runsSeq
  try {
    const runs = (await API.Runs()) ?? []
    if (seq === runsSeq) useWorkflows.setState({ runs, error: '' })
  } catch (err) {
    if (seq === runsSeq) useWorkflows.setState({ error: errorMessage(err) })
  }
}

/** Reads what a run cost; the previous figures stay when the read fails. */
export async function loadCost(runId: string): Promise<void> {
  try {
    const cost = await API.RunCost(runId)
    useWorkflows.setState((s) => ({ costs: { ...s.costs, [runId]: cost } }))
  } catch {
    // The tab only shows it; the next change reads it again.
  }
}

/** Reads the per-step metrics; resolves to an error text ('' when it worked). */
export async function loadMetrics(): Promise<string> {
  try {
    useWorkflows.setState({ metrics: await API.Metrics() })
    return ''
  } catch (err) {
    return errorMessage(err)
  }
}

/** The shortest time between two reads of a run's cost while its tab is shown (usage changes with every turn). */
const COST_EVERY_MS = 2000

/**
 * Keeps the cost of a run read while its tab is visible: now, on "workflows:changed" and on "usage:changed",
 * at most every COST_EVERY_MS. Returns the unsubscribe.
 */
export function followRunCost(runId: string): () => void {
  let last = 0
  let pending: ReturnType<typeof setTimeout> | undefined
  const read = () => {
    pending = undefined
    last = Date.now()
    void loadCost(runId)
  }
  const ask = () => {
    if (pending) return
    const wait = Math.max(0, last + COST_EVERY_MS - Date.now())
    pending = setTimeout(read, wait)
  }
  const offs = [EventsOn('usage:changed', ask), EventsOn('workflows:changed', ask)]
  ask()
  return () => {
    clearTimeout(pending)
    offs.forEach((off) => off())
  }
}

/** The model each agent and review step of a workflow would run on with the agent (API.StepModels); [] when it cannot be read. */
export async function loadStepModels(dir: string, workflow: string, agent: string): Promise<StepModelInfo[]> {
  try {
    return (await API.StepModels(dir, workflow, agent)) ?? []
  } catch {
    return []
  }
}

const listSeq: Record<string, number> = {}

/** Reads the workflows offered for a folder. */
export async function loadList(dir: string): Promise<void> {
  if (!dir) return
  const seq = (listSeq[dir] = (listSeq[dir] ?? 0) + 1)
  let next: Listed
  try {
    next = { listing: await API.List(dir), error: '' }
  } catch (err) {
    next = { listing: useWorkflows.getState().lists[dir]?.listing ?? null, error: errorMessage(err) }
  }
  if (seq !== listSeq[dir]) return
  useWorkflows.setState((s) => ({ lists: { ...s.lists, [dir]: next } }))
}

/** Reads the schedules with their next start; the previous list stays when the read fails. */
export async function loadSchedules(): Promise<void> {
  try {
    useWorkflows.setState({ schedules: (await API.Schedules()) ?? [] })
  } catch {
    // Keep the previous list: the panel only shows it, and the next change reads it again.
  }
}

let timer: ReturnType<typeof setTimeout> | undefined
let metricsTimer: ReturnType<typeof setTimeout> | undefined

function scheduleRuns(): void {
  clearTimeout(timer)
  timer = setTimeout(() => {
    void loadRuns()
    void loadSchedules()
  }, 100)
  // Metrics read every run's usage: once the user has asked for them, keep them current, but less often.
  if (useWorkflows.getState().metrics && !metricsTimer) {
    metricsTimer = setTimeout(() => {
      metricsTimer = undefined
      void loadMetrics()
    }, 2000)
  }
}

const WORKFLOW_FILE = /\/workflows\/[^/]+\.md$/

/**
 * Follows the runs for the whole session (the badge and the status bar item need them while no view is
 * open): reads them now and again on "workflows:changed". The folders that were listed are read again
 * when a workflow file changes. Returns the unsubscribe.
 */
export function followWorkflows(): () => void {
  const offs = [
    EventsOn('workflows:changed', scheduleRuns),
    // A step's chat asked or got an answer: the run view shows the question (StepView.question).
    EventsOn('chat:questions', scheduleRuns),
    EventsOn('chat:stuck', scheduleRuns), // StepView.stuck
    EventsOn('fs:changed', (paths: unknown) => {
      if (!Array.isArray(paths) || !paths.some((p) => typeof p === 'string' && WORKFLOW_FILE.test(p))) return
      for (const dir of Object.keys(useWorkflows.getState().lists)) void loadList(dir)
    }),
  ]
  const offRoots = useWorkspace.subscribe((s, prev) => {
    if (s.roots !== prev.roots) for (const dir of Object.keys(useWorkflows.getState().lists)) void loadList(dir)
  })
  const offLeavable = addLeavable({
    idOf: (tab) => (tab.startsWith(RUN_TAB) ? tab.slice(RUN_TAB.length) : ''),
    left: API.Left,
    back: API.Back,
  })
  // A saved schedule changes its next start.
  const offSettings = useSettings.subscribe((s, prev) => {
    if (s.settings.workflows?.schedules !== prev.settings.workflows?.schedules) void loadSchedules()
  })
  void loadRuns()
  void loadSchedules()
  return () => {
    clearTimeout(timer)
    offs.forEach((off) => off())
    offRoots()
    offLeavable()
    offSettings()
  }
}

// ---- dialogs

export function closeDialog(): void {
  useWorkflows.setState({ dialog: null })
}

/** Run Workflow…: asks for the workflow, the task and the agent, in the panel (the commands switch to it). */
export function openRunDialog(workflow = '', folder = ''): void {
  const dir = folder || activeRoot()
  if (!dir) {
    showToast('Open a folder first: a workflow runs in a branch and worktree of it', 'error')
    return
  }
  useWorkspace.getState().setSidebar('workflows')
  if (useAgentDefs.getState().defs === null) void loadAgentDefs()
  void loadList(dir)
  useWorkflows.setState({ dialog: { kind: 'run', dir, workflow } })
}

/** New Workflow…: asks for a name; the file is made in the active folder. */
export function openNewDialog(): void {
  const dir = activeRoot()
  if (!dir) {
    showToast('Open a folder first: a workflow file is written into its .flint/workflows', 'error')
    return
  }
  useWorkspace.getState().setSidebar('workflows')
  useWorkflows.setState({ dialog: { kind: 'new', dir } })
}

/** Coordinate with Agent…: asks for a goal and the agent, in the panel (the commands switch to it). */
export function openCoordinateDialog(): void {
  const dir = activeRoot()
  if (!dir) {
    showToast('Open a folder first: the agent coordinates the workflows of the active folder', 'error')
    return
  }
  useWorkspace.getState().setSidebar('workflows')
  useWorkflows.setState({ dialog: { kind: 'coordinate', dir } })
}

/**
 * Asks Go for the coordinator prompt and puts it into a chat draft with the chosen agent: the user reads it and
 * sends it; nothing is sent for them. Returns the error to show in the dialog ('' on success) and whether the
 * workflow tools are off (then the dialog stays open to say what to switch on).
 */
export async function coordinateWithAgent(dir: string, goal: string, agent: string): Promise<{ error: string; toolOff: boolean }> {
  let prompt
  try {
    prompt = await API.CoordinatePrompt(dir, goal.trim())
  } catch (err) {
    return { error: errorMessage(err), toolOff: false }
  }
  const id = await askAgent({ prompt: prompt.prompt, root: rootFor(dir) || dir, agent })
  if (!id) return { error: `No chat with ${agent} could be opened.`, toolOff: false }
  if (prompt.toolOn) closeDialog()
  return { error: '', toolOff: !prompt.toolOn }
}

/** Opens Settings ▸ Agent Context, where the workflow tools are switched on. */
export function openAgentContextSettings(): void {
  closeDialog()
  useEditor.getState().openSettings('agentContext')
}

/** Accepts the current workflow of a schedule (Go starts running it again), then reads the schedules. Returns the error to show, '' on success. */
export async function acceptSchedule(name: string): Promise<string> {
  try {
    await API.AcceptSchedule(name)
    await loadSchedules()
    return ''
  } catch (err) {
    return errorMessage(err)
  }
}

/** Takes back the user's OK to run script steps without a sandbox in dir; '' or why it failed. */
export async function forgetUnsandboxed(dir: string): Promise<string> {
  try {
    await API.ForgetUnsandboxed(dir)
    await loadList(dir)
    return ''
  } catch (err) {
    return errorMessage(err)
  }
}

/** Opens Settings ▸ Workflows (schedules, sandbox). */
export const openWorkflowSettings = (): void => useEditor.getState().openSettings('workflows')

/** Starts a run. Returns the error to show in the dialog, '' on success (the run tab opens). */
export async function startRun(req: { dir: string; repos?: string[]; workflow: string; description: string; agent: string; expectedPaths?: string[] }): Promise<string> {
  try {
    const run = await API.Start({ repos: [], expectedPaths: [], ...req, description: req.description.trim() } as Parameters<typeof API.Start>[0])
    await loadRuns()
    closeDialog()
    void loadTasks()
    openRun(run.id, runTabTitle(run))
    return ''
  } catch (err) {
    return errorMessage(err)
  }
}

/** Writes a starter workflow into the folder's .flint/workflows and opens it. Returns the error to show, '' on success. */
export async function createWorkflow(dir: string, name: string): Promise<string> {
  try {
    const path = await API.NewWorkflow(dir, name)
    useEditor.getState().openFile(path)
    void loadList(dir)
    return ''
  } catch (err) {
    return errorMessage(err)
  }
}

/** Trusts the folder (asked first), so its repository's workflows are offered. */
export async function trustWorkflowFolder(dir: string): Promise<void> {
  const ok = await confirmAction(
    `Trust the folder ${dir}?\n\nIts workflows can then be run, and the steps run in a worktree of it. Trust is for the whole folder from now on: its hooks, settings and language servers run too. Trust it only if you trust its authors.`,
    'Trust Folder',
  )
  if (!ok) return
  await trustFolder(dir)
  void loadList(dir)
}

// ---- actions on a run

async function withBusy(id: string, fn: () => Promise<void>): Promise<void> {
  if (useWorkflows.getState().busy[id]) return
  useWorkflows.setState((s) => ({ busy: { ...s.busy, [id]: true } }))
  try {
    await fn()
  } finally {
    useWorkflows.setState((s) => ({ busy: { ...s.busy, [id]: false } }))
    await loadRuns()
  }
}

/** Sends the steps from `step` back, with a note. Returns the error to show in the dialog, '' on success. */
export async function sendBack(id: string, step: string, note: string): Promise<string> {
  let error = ''
  await withBusy(id, async () => {
    try {
      await API.SendBack(id, step, note.trim())
    } catch (err) {
      error = errorMessage(err)
    }
  })
  if (!error) closeDialog()
  return error
}

const CALLS: Record<string, (id: string) => Promise<void>> = {
  approve: (id) => API.Approve(id),
  recheck: (id) => API.Recheck(id),
  retry: (id) => API.Retry(id),
  skip: (id) => API.Skip(id),
  pause: (id) => API.Pause(id),
  resume: (id) => API.Resume(id),
  stop: (id) => API.Stop(id),
  remove: (id) => API.Remove(id),
  pullRequests: async (id) => {
    const results = await API.CreatePullRequests(id)
    showToast(pullRequestsSummary(results), results.some((p) => p.error && !p.skipped) ? 'error' : 'info')
    void loadTasks()
  },
}

/** Makes the checks of the gate a run waits at again; Go asks natively first for what the run added or changed. */
export async function checkGate(id: string): Promise<void> {
  await withBusy(id, async () => {
    try {
      await API.CheckGate(id)
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  })
}

/**
 * Checks whether the test named for a criterion fails without the change. The run stays usable meanwhile: approving it
 * ends the check.
 */
export async function checkNamedTest(id: string, criterion: number): Promise<void> {
  try {
    await API.CheckTest(id, criterion)
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}

export const stopNamedTest = (id: string): Promise<void> => API.StopTestCheck(id)

/** Puts what the check of a test found in the draft of the task's chat. */
export async function askAboutTest(run: Pick<RunInfo, 'task'>, check: TestCheckInfo): Promise<void> {
  const task = await taskOf(run)
  if (!task) return showToast(TASK_GONE, 'error')
  await askAgentAboutTest(task, check)
}

/**
 * Does what a button of a run says: asks first when the action ends or overrides something, then calls Go,
 * whose refusal is shown as it is. Send back… opens its dialog instead. Removing a run closes its tab.
 */
export async function perform(run: Pick<RunInfo, 'id'>, name: string): Promise<void> {
  if (name === 'sendBack') {
    useWorkflows.setState({ dialog: { kind: 'sendBack', run: run.id } })
    return
  }
  const info = orderedActions([name])[0]
  const call = CALLS[name]
  if (!info || !call) return
  if (info.confirm && !(await confirmAction(info.confirm, info.confirmLabel))) return
  dropSince(runTabKey(run.id))
  await withBusy(run.id, async () => {
    try {
      await call(run.id)
      if (name === 'remove') useEditor.getState().closeTab(runTabKey(run.id))
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  })
}

/**
 * Answers the permission question a step's chat waits on, from the run tab: through the chat's store when this
 * window shows the chat (its transcript records the answer), else straight to Go.
 */
export async function answerQuestion(q: QuestionInfo, option: { id: string; name: string }): Promise<void> {
  const local = chatLocalId(q.chat)
  try {
    if (useAgentChat.getState().sessions[local]) await useAgentChat.getState().respond(local, q.request, option.id, option.name)
    else await Chat.Respond(q.chat, q.request, option.id)
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
  scheduleRuns()
}

// ---- opening things

const RUN_TAB = `contrib:${RUN_VIEW}:`
/** The id of a run's tab. */
export const runTabKey = (id: string): string => RUN_TAB + id

/** Opens the run's tab (the one place a run is steered from). */
export function openRun(id: string, title?: string): void {
  const run = useWorkflows.getState().runs?.find((r) => r.id === id)
  useEditor.getState().openContributed(RUN_VIEW, id, title ?? (run ? runTabTitle(run) : 'Workflow run'), { runId: id })
}

/** Opens the diagram tab of one workflow of a folder (one tab each). */
export function openWorkflowView(dir: string, name: string): void {
  useEditor.getState().openContributed(WORKFLOW_VIEW, workflowViewKey(dir, name), workflowViewTitle(name), { dir, name })
}

/**
 * Show Workflow Diagram…: the workflow of the given file, else of the active file when that is a workflow file,
 * else the first workflow of the active folder (there is no quick pick to choose from).
 */
export async function showWorkflowDiagram(folder = '', file = ''): Promise<void> {
  const dir = folder || activeRoot()
  if (!dir) return showToast('Open a folder first: its workflows are shown there', 'error')
  const active = activeContextPath()
  const path = file || (active && isWorkflowFile(active) ? active : '')
  await loadList(dir)
  const list = useWorkflows.getState().lists[dir]?.listing?.workflows ?? []
  const wanted = path ? workflowForPath(list, path) : undefined
  const workflow = wanted ?? list[0]
  if (!workflow) return showToast('This folder offers no workflow to show', 'info')
  openWorkflowView(dir, workflow.name)
}

async function taskOf(run: Pick<RunInfo, 'task'>) {
  const find = () => useTasks.getState().tasks.find((t) => t.id === run.task)
  let task = find()
  if (!task) {
    await loadTasks()
    task = find()
  }
  return task
}

const TASK_GONE = "The run's agent task is not listed: its repository may not be open in this window"

/** Shows the chat of a step (a chat is an ordinary chat tab in the task's worktree). */
export async function openStepChat(run: Pick<RunInfo, 'task'>, step: Pick<StepInfo, 'chat'>): Promise<void> {
  if (!step.chat) return showToast('This step has no chat yet', 'info')
  const task = await taskOf(run)
  if (task && !(await showFolder(task.worktree))) return
  if (!useAgentChat.getState().sessions[step.chat]) return showToast('This chat is closed. Open task shows the task and its latest chat.', 'info')
  useEditor.getState().setActive(chatTabId(step.chat))
}

/** What Open chat does for a step: its own chat, or (the first step still running in the task's chat) the agent task. */
export async function openRunChat(run: Pick<RunInfo, 'task' | 'steps' | 'queued'>, index: number): Promise<void> {
  const button = chatButton(run, index)
  if (button.target === 'task') return openTask(run)
  if (button.target === 'step') return openStepChat(run, run.steps[index])
  showToast(button.hint, 'info')
}

/** Shows the output of a script step in the run panel. */
export function openStepRun(step: Pick<StepInfo, 'runTab'>): void {
  if (!step.runTab) return showToast('This step has not run yet', 'info')
  if (!useRun.getState().sessions[step.runTab]) return showToast('This output is closed. Run the script step again to see it.', 'info')
  showRun(step.runTab)
}

/** Open task: the run's agent task, its folder and chat, as in the Agent Tasks panel. */
export async function openTask(run: Pick<RunInfo, 'task'>): Promise<void> {
  const task = await taskOf(run)
  if (!task) return showToast(TASK_GONE, 'error')
  await openAgentTask(task)
}

/** Show changes: the Agent Tasks panel with the task's changed files open (Merge and Create PR are there). */
export async function showTaskChanges(run: Pick<RunInfo, 'task'>): Promise<void> {
  const task = await taskOf(run)
  if (!task) return showToast(TASK_GONE, 'error')
  useWorkspace.getState().setSidebar('tasks')
  if (!useTasks.getState().expanded[task.id]) toggleChanges(task)
}

/** Show changes of one repository of a run across several: the Agent Tasks panel at that repository's task. */
export async function showRepoChanges(repo: Pick<RepoInfo, 'task'>): Promise<void> {
  await showTaskChanges(repo)
}

/** What each repository of the run changed (git in each worktree: asked when the card is shown); [] when unknown. */
export async function readRunChanges(runId: string): Promise<RepoChangeInfo[]> {
  try {
    return (await API.RunChanges(runId)) as RepoChangeInfo[]
  } catch {
    return []
  }
}

/** The shortest time between two reads of a gate's summary (git in every worktree of the repository). */
const GATE_EVERY_MS = 3000
/** How often a summary that says "checked by Flint" is read again without an event: an edit in a worktree sends none. */
const GATE_CHECKED_MS = 10_000

/**
 * Keeps the summary of what the user approves at a run's gate read while it is shown (API.GateSummary): now, and on
 * "workflows:changed" and "tasks:changed" (a task's files or another task's overlap moved), at most every
 * GATE_EVERY_MS. A summary with a criterion Flint checked is also read on the window's focus and every GATE_CHECKED_MS
 * while the window is visible: "checked" speaks of the code as it is now. onRead gets the summary, or null and why it could not be read. Returns the unsubscribe.
 */
export function followGateSummary(runId: string, onRead: (summary: GateSummaryInfo | null, error: string) => void): () => void {
  let last = 0
  let pending: ReturnType<typeof setTimeout> | undefined
  let seq = 0
  let done = false
  let checked = false
  const read = () => {
    pending = undefined
    last = Date.now()
    const mine = ++seq
    API.GateSummary(runId).then(
      (s) => {
        if (done || mine !== seq) return
        const summary = s as GateSummaryInfo
        checked = [...summary.evidence, ...summary.checks].some((e) => evidenceState(e.state) === 'checked')
        onRead(summary, '')
      },
      (e) => !done && mine === seq && onRead(null, errorMessage(e)),
    )
  }
  const ask = () => {
    if (pending) return
    pending = setTimeout(read, Math.max(0, last + GATE_EVERY_MS - Date.now()))
  }
  const recheck = () => {
    if (checked && !document.hidden) ask()
  }
  const offs = [EventsOn('workflows:changed', ask), EventsOn('tasks:changed', ask)]
  const every = setInterval(recheck, GATE_CHECKED_MS)
  window.addEventListener('focus', recheck)
  ask()
  return () => {
    done = true
    clearTimeout(pending)
    clearInterval(every)
    window.removeEventListener('focus', recheck)
    offs.forEach((off) => off())
  }
}

export const openWorkflowFile = (path: string): void => useEditor.getState().openFile(path)

/** The copy Flint keeps of a file a step left, as plain text for the step's detail; note says why there is none. */
export async function readArtifact(runId: string, step: string, path: string): Promise<ArtifactShown> {
  try {
    if (isImage(path)) {
      const img = await API.ArtifactImage(runId, step, path)
      return { text: '', note: img.tooLarge ? 'This image is too large to show here: open it in the worktree.' : '', image: img.dataUrl }
    }
    const c = await API.Artifact(runId, step, path)
    if (c.binary) return { text: '', note: `This file is not text (${sizeText(c.size)}): open it in the worktree.` }
    return { text: c.text, note: c.cut ? 'Only the first 1 MiB is shown.' : '' }
  } catch (e) {
    return { text: '', note: errorMessage(e) }
  }
}

/** The whole output Flint keeps of a script step's attempt, or a note why it cannot be shown. */
export async function readStepOutput(runId: string, step: string, attempt: number): Promise<{ content: OutputContent | null; note: string }> {
  try {
    return { content: await API.StepOutput(runId, step, attempt), note: '' }
  } catch (e) {
    return { content: null, note: errorMessage(e) }
  }
}

/** Open in worktree: the file as it is now in the run's worktree, in the editor. */
export async function openInWorktree(run: Pick<RunInfo, 'task'>, path: string): Promise<void> {
  const task = await taskOf(run)
  if (!task) return showToast(TASK_GONE, 'error')
  if (!(await showFolder(task.worktree))) return
  useEditor.getState().openFile(joinPath(task.worktree, path))
}

/** The runs that wait for the user: the activity bar's badge and the status bar item (a hook). */
export const useNeedsYou = (): number => useWorkflows((s) => (s.runs ? s.runs.filter(needsYou).length : 0))
