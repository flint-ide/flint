// Agent tasks (TaskAPI in Go): the Tasks panel's list, the New Agent Task dialog
// and the row actions. State changes come as "tasks:changed" events (derived in
// Go from the chats' agent events); changed-file counts follow git and file events.
// Go also keeps the queue: it says which new tasks start now (this store starts
// those chats) and starts each queued one itself when a slot is free, telling
// the window with "chat:opened" (adopted in store/agentChat.ts).
import { createStore } from '../lib/store'
import * as TaskAPI from '../../bindings/flint/taskapi'
import { EventsOn } from '../wails/runtime'
import { git, main, risk } from '../wails/models'
import { errorMessage } from '../api/backend'
import { stillPassesPrompt, type TaskTestCheckInfo, type TestCheckInfo } from '../lib/testCheck'
import {
  failurePrompt,
  groupMates,
  jointLead,
  lacksChat,
  mergeTaskLists,
  pruneChanges,
  removeJointNote,
  removeOthersQuestion,
  removeQuestions,
  resumableChat,
  startsOwnChat,
  tasksTouchedBy,
  type TaskView,
} from '../lib/agentTasks'
import type { TaskOverlap } from '../lib/taskOverlap'
import { isWithin } from '../lib/fileTree'
import { askAgent } from '../lib/askAgent'
import { askWhyPrompt, outsideWhat, revertDone, revertQuestion } from '../lib/taskFiles'
import { confirmAction, showToast } from './dialog'
import { requestGitHubSignIn } from './accounts'
import { isSignInError } from '../lib/githubSettings'
import { useWorkspace } from './workspace'
import { useEditor } from './editor'
import { chatTabId, setTaskFolderOpener, useAgentChat } from './agentChat'
import { resolveConflictsWithAgent } from './agent'
import { activeRoot } from './activeRoot'
import { useCoverage } from './coverage'
import { joinPath } from '../lib/paths'

export type TaskChanges = main.TaskChanges
export type TaskComparison = main.TaskComparison
export type FileComparison = main.FileComparison
export type TaskFileDiff = main.TaskFileDiff
export type PullRequestText = main.PullRequestText

/** The comparison of a group of tasks that is open (components/tasks/CompareView.tsx). */
export interface CompareState {
  group: string
  data: TaskComparison | null
  /** The selected file and its diff in every task. */
  path: string | null
  file: FileComparison | null
  /** The two tasks of the direct diff (ids), and that diff of the selected file. */
  pair: [string, string] | null
  between: TaskFileDiff | null
  error: string | null
}

interface TasksState {
  tasks: TaskView[]
  /** What each task changed since its base, once loaded. */
  changes: Record<string, TaskChanges>
  /** The order to review an expanded task's files in (lib/riskOrder), or why there is none. */
  orders: Record<string, risk.File[] | string>
  /** The change lists follow that order; false: plain file order. Remembered. */
  byRisk: boolean
  /** Per task: the other live tasks that changed some of the same files (file level, a hint of a conflict). */
  overlaps: Record<string, TaskOverlap>
  /** Tasks whose changed files are listed in the panel. */
  expanded: Record<string, boolean>
  /** Tasks with an action running (merge, pull request, removal). */
  busy: Record<string, boolean>
  /** Whether a task's changed tests fail without its change, as last checked; none until the user asks. */
  testChecks: Record<string, TaskTestCheckInfo>
  /** Tasks whose changed tests are being checked. */
  testing: Record<string, boolean>
  error: string | null
  newTaskOpen: boolean
  compare: CompareState | null
}

const BY_RISK_KEY = 'flint.tasks.byRisk'

function storedByRisk(): boolean {
  try {
    return localStorage.getItem(BY_RISK_KEY) !== 'false'
  } catch {
    return true
  }
}

export const useTasks = createStore<TasksState>(() => ({
  tasks: [],
  changes: {},
  orders: {},
  byRisk: storedByRisk(),
  overlaps: {},
  expanded: {},
  busy: {},
  testChecks: {},
  testing: {},
  error: null,
  newTaskOpen: false,
  compare: null,
}))

/** Lists the tasks of every repository open in the window (Go reads each repository once). */
export async function loadTasks(): Promise<void> {
  const roots = useWorkspace.getState().roots
  try {
    const tasks = mergeTaskLists([((await TaskAPI.ListAll(roots)) ?? []) as TaskView[]])
    useTasks.setState((s) => ({ tasks, changes: pruneChanges(s.changes, tasks), orders: pruneChanges(s.orders, tasks), testChecks: pruneChanges(s.testChecks, tasks), error: null }))
  } catch (err) {
    useTasks.setState({ error: errorMessage(err) })
  }
}

/** Re-reads what the given tasks (default: all live ones) changed. */
export async function loadChanges(ids?: string[]): Promise<void> {
  const live = useTasks.getState().tasks.filter((t) => !t.stale && (!ids || ids.includes(t.id)))
  await Promise.all(
    live.map(async (t) => {
      try {
        const stat = await TaskAPI.Changes(t.id)
        useTasks.setState((s) => ({ changes: { ...s.changes, [t.id]: stat } }))
        if (useTasks.getState().expanded[t.id]) {
          void loadOrder(t.id)
          void loadTestCheck(t.id)
        }
      } catch {
        // A worktree removed meanwhile: the next list shows it as stale.
      }
    }),
  )
  await loadOverlaps()
}

const orderRequests = new Map<string, ReturnType<typeof TaskAPI.ReviewOrder>>()

/** Re-reads the order to review a task's files in; a newer request takes the place of one still running. */
async function loadOrder(id: string): Promise<void> {
  void orderRequests.get(id)?.cancel()
  const request = TaskAPI.ReviewOrder(id)
  orderRequests.set(id, request)
  let order: risk.File[] | string
  try {
    order = (await request) ?? []
  } catch (err) {
    order = errorMessage(err)
  }
  if (orderRequests.get(id) !== request) return
  orderRequests.delete(id)
  useTasks.setState((s) => ({ orders: { ...s.orders, [id]: order } }))
}

/** Re-reads what the last check of the task's tests gave, and whether it is still of this code. */
async function loadTestCheck(id: string): Promise<void> {
  try {
    const last = await TaskAPI.TestCheck(id)
    if (last) useTasks.setState((s) => ({ testChecks: { ...s.testChecks, [id]: last } }))
  } catch {
    // The task is gone: the next list drops it.
  }
}

const testRequests = new Map<string, ReturnType<typeof TaskAPI.CheckTests>>()

/** Checks whether the task's changed tests fail without its change (in a copy: the worktree stays as it is). */
export async function checkTaskTests(t: TaskView): Promise<void> {
  if (testRequests.has(t.id)) return
  const request = TaskAPI.CheckTests(t.id)
  testRequests.set(t.id, request)
  useTasks.setState((s) => ({ testing: { ...s.testing, [t.id]: true } }))
  try {
    const got = await request
    useTasks.setState((s) => ({ testChecks: { ...s.testChecks, [t.id]: got } }))
  } catch (err) {
    // Stopped by the user: nothing to say.
    if (testRequests.get(t.id) === request) showToast(errorMessage(err), 'error')
  } finally {
    if (testRequests.get(t.id) === request) testRequests.delete(t.id)
    useTasks.setState((s) => ({ testing: { ...s.testing, [t.id]: testRequests.has(t.id) } }))
  }
}

export function stopTaskTests(t: TaskView): void {
  const request = testRequests.get(t.id)
  testRequests.delete(t.id)
  void request?.cancel()
}

/** Lists the changed files by risk, or in plain file order; remembered. */
export function setByRisk(byRisk: boolean): void {
  useTasks.setState({ byRisk })
  try {
    localStorage.setItem(BY_RISK_KEY, String(byRisk))
  } catch {
    // Storage blocked: the choice holds for this session.
  }
}

/** Re-reads which live tasks share changed files; asked whenever the counts are (events, never a timer). */
async function loadOverlaps(): Promise<void> {
  try {
    const lists = await Promise.all(useWorkspace.getState().roots.map((r) => TaskAPI.Overlaps(r)))
    const overlaps: Record<string, TaskOverlap> = {}
    for (const o of lists.flat()) overlaps[o.task] = o
    useTasks.setState({ overlaps })
  } catch {
    // Not a repository, or a git error: the badges stay as they were.
  }
}

/** Edits and commits come in bursts (an agent at work): counts wait until they settle. */
const SETTLE_MS = 800

/**
 * Follows task, git and file events while the panel is shown; returns the
 * unsubscribe. No timer polls: every refresh answers an event.
 */
export function followTasks(): () => void {
  let listTimer: ReturnType<typeof setTimeout> | undefined
  let changeTimer: ReturnType<typeof setTimeout> | undefined
  const pending = new Set<string>()
  const relist = () => {
    clearTimeout(listTimer)
    listTimer = setTimeout(() => void loadTasks(), 100)
  }
  const recount = (ids: string[]) => {
    ids.forEach((id) => pending.add(id))
    clearTimeout(changeTimer)
    changeTimer = setTimeout(() => {
      const batch = [...pending]
      pending.clear()
      void loadChanges(batch)
    }, SETTLE_MS)
  }
  const all = () => useTasks.getState().tasks.map((t) => t.id)
  const offs = [
    // Usage of a turn arrives after its end: the tokens of a task follow it.
    EventsOn('usage:changed', relist),
    EventsOn('tasks:changed', relist),
    // Also one made with `flint task testcheck`.
    EventsOn('tasks:testschecked', (id: string) => void loadTestCheck(id)),
    // A commit, merge or checkout anywhere changes ahead/merged and the counts.
    EventsOn('git:changed', () => {
      relist()
      recount(all())
    }),
    EventsOn('fs:changed', (paths: string[]) => {
      const ids = tasksTouchedBy(paths, useTasks.getState().tasks)
      if (ids.length) recount(ids)
    }),
  ]
  void loadTasks().then(() => loadChanges())
  const offRoots = useWorkspace.subscribe((s, prev) => {
    if (s.roots !== prev.roots) relist()
  })
  // Tests ran with coverage, or their report was cleared: what they ran decides the order.
  const offCoverage = useCoverage.subscribe((s, prev) => {
    if (s.summary === prev.summary) return
    const { expanded, tasks } = useTasks.getState()
    for (const t of tasks) if (expanded[t.id] && !t.stale) void loadOrder(t.id)
  })
  return () => {
    offCoverage()
    clearTimeout(listTimer)
    clearTimeout(changeTimer)
    offs.forEach((off) => off())
    offRoots()
  }
}

/** Opens the New Agent Task dialog (in the Tasks panel). */
export function openNewTask(): void {
  useWorkspace.getState().setSidebar('tasks')
  useTasks.setState({ newTaskOpen: true })
}

export function closeNewTask(): void {
  useTasks.setState({ newTaskOpen: false })
}

/** Shows a task's folder in the window: attached to the workspace unless a workspace folder already holds it. */
export async function showFolder(path: string): Promise<boolean> {
  const { roots, addRoot } = useWorkspace.getState()
  if (roots.some((r) => isWithin(r, path))) return true
  return (await addRoot(path)) !== null
}

setTaskFolderOpener(showFolder)

/** The open chat working in a task's folder, most recently opened first. */
function chatOf(t: TaskView): string | null {
  const { sessions, order } = useAgentChat.getState()
  for (let i = order.length - 1; i >= 0; i--) if (sessions[order[i]]?.cwd === t.worktree) return order[i]
  return null
}

export interface NewTaskInput {
  description: string
  /** One task per entry; an agent named twice gets two attempts (lib planAgents). */
  agents: string[]
  base: string
  /** Globs of where the work is expected (lib/expectedPaths): a review aid on the changes, not enforced. */
  expectedPaths?: string[]
}

/**
 * Creates the tasks (a branch and a worktree each) and starts the ones Go gave a
 * slot: opens the folder, starts a chat with the agent there and sends the
 * description, which the user wrote and started. The others are queued; Go
 * announces them later. Returns an error message, or null when the tasks exist.
 */
export async function startTask(input: NewTaskInput): Promise<string | null> {
  let tasks: TaskView[]
  try {
    const req = main.NewTaskGroup.createFrom({
      dir: activeRoot(), description: input.description, base: input.base, agents: input.agents, expectedPaths: input.expectedPaths ?? [],
    })
    tasks = ((await TaskAPI.CreateGroup(req)) ?? []) as TaskView[]
  } catch (err) {
    return errorMessage(err)
  }
  closeNewTask()
  void loadTasks()
  const queued = tasks.filter((t) => t.state === 'queued').length
  if (queued > 0) showToast(`${queued} ${queued === 1 ? 'task is' : 'tasks are'} queued: ${queued === 1 ? 'it starts' : 'they start'} when a working task settles`)
  for (const t of tasks) if (t.state !== 'queued') await beginTask(t, input.description.trim())
  return null
}

/**
 * Starts a task's chat and sends its description, then tells Go the start is
 * over (whether the turn began or not), so the slot held for it is counted right.
 */
async function beginTask(t: TaskView, text: string): Promise<void> {
  try {
    if (!(await showFolder(t.worktree))) return
    const chat = useAgentChat.getState()
    const id = await chat.start(t.agent, t.worktree)
    if (!id) return // start() told the user why; the task stays, Open retries
    chat.setDraft(id, text)
    await useAgentChat.getState().send(id)
  } finally {
    await TaskAPI.StartDone(t.id).catch(() => undefined)
  }
}

/** Starts a queued task now, although the limit of working tasks is reached. */
export async function startQueuedNow(t: TaskView): Promise<void> {
  const started = await withBusy(t, () => TaskAPI.StartNow(t.id))
  if (!started) return
  void loadTasks()
  // A joint group's one chat is started by Go, in the lead's worktree: a chat started here would be a stray one.
  if (!startsOwnChat(started as TaskView)) return
  await beginTask(started as TaskView, t.prompt)
}

let subscribed = false
/**
 * Follows the queue for the whole session (not only while the panel is shown):
 * starts the chats of tasks Go takes off the queue, and lets Go look at the queue
 * when the window's folders are known or change (after a restart queued tasks
 * wait for their repository to be open).
 */
export function subscribeTaskQueue(): void {
  if (subscribed) return
  subscribed = true
  // Go starts a queued task's chat itself now and announces it with
  // "chat:opened" (store/agentChat.ts). This listener stays, doing nothing, for
  // one release: a Go that still emitted "tasks:start" must not make this
  // window start a second chat for a task whose chat Go starts.
  EventsOn('tasks:start', () => undefined)
  const pump = () => void TaskAPI.StartQueued().catch(() => undefined)
  useWorkspace.subscribe((s, prev) => {
    if (s.roots !== prev.roots && s.roots.length > 0) pump()
  })
  if (useWorkspace.getState().roots.length > 0) pump()
  // "✦ Ask Agent" in one of Go's own questions (the secrets found before a push).
  EventsOn('agent:ask', (e: { prompt: string; root: string; task: TaskView | null }) => void askAgentFromGo(e))
}

/** Puts Go's question in the draft of the chat that works in root: the task's own, when it is a task's. */
async function askAgentFromGo({ prompt, root, task }: { prompt: string; root: string; task: TaskView | null }): Promise<void> {
  if (task) await openTask(task)
  else if (!(await showFolder(root))) return
  await askAgent({ prompt, root })
}

/** Shows the task's folder and its chat (a new one when none is open). */
export async function openTask(t: TaskView): Promise<void> {
  // The tasks of a joint group have one chat, in the lead's worktree: Open on any member opens that.
  const target = jointLead(t, useTasks.getState().tasks)
  if (lacksChat(target)) {
    showToast("This task shares one agent chat with its group, and the group's lead task is not listed: its repository may not be open in this window", 'error')
    return
  }
  if (!(await showFolder(target.worktree))) return
  const id = chatOf(target)
  if (id) {
    useEditor.getState().setActive(chatTabId(id))
    return
  }
  // The task's earlier conversation (its tab is gone, e.g. after a restart): reopened dormant, the
  // agent picks it up with the next message, rather than a new chat that knows nothing of it.
  const saved = resumableChat(target)
  if (saved) {
    useAgentChat.getState().restore(saved)
    useEditor.getState().setActive(chatTabId(saved.id))
  } else await useAgentChat.getState().start(target.agent, target.worktree)
}

export function toggleChanges(t: TaskView): void {
  const open = !useTasks.getState().expanded[t.id]
  useTasks.setState((s) => ({ expanded: { ...s.expanded, [t.id]: open } }))
  if (open) void loadChanges([t.id])
}

/** Opens one changed file in the diff view, against where the task left its base. */
export function openTaskFileDiff(t: TaskView, f: git.FileStat): void {
  const changes = useTasks.getState().changes[t.id]
  if (!changes) return
  useEditor.getState().openRevisionDiff({
    repoRoot: t.worktree,
    path: joinPath(t.worktree, f.path),
    basePath: joinPath(t.worktree, f.origPath || f.path),
    baseRev: changes.mergeBase,
    baseLabel: t.base,
  })
}

/** Opens a task's diff of the file at `path` (its changes are read first when not yet loaded); false when the task did not change it. */
export async function openTaskDiffByPath(t: TaskView, path: string): Promise<boolean> {
  if (!useTasks.getState().changes[t.id]) await loadChanges([t.id])
  const f = useTasks.getState().changes[t.id]?.files.find((x) => x.path === path)
  if (!f) {
    showToast(`“${t.title}” has no change to ${path} in the list shown (it may be one of the files not listed)`, 'info')
    return false
  }
  openTaskFileDiff(t, f)
  return true
}

/** Expands a task's changes and scrolls its row into view (the overlap popover's "Go to task"). */
export function revealTask(t: TaskView): void {
  if (!useTasks.getState().expanded[t.id]) toggleChanges(t)
  requestAnimationFrame(() =>
    document.querySelector(`[data-task-id="${CSS.escape(t.id)}"]`)?.scrollIntoView({ block: 'nearest' }),
  )
}

async function withBusy<T>(t: TaskView, fn: () => Promise<T>): Promise<T | undefined> {
  if (useTasks.getState().busy[t.id]) return undefined
  useTasks.setState((s) => ({ busy: { ...s.busy, [t.id]: true } }))
  try {
    return await fn()
  } catch (err) {
    showToast(errorMessage(err), 'error')
    return undefined
  } finally {
    useTasks.setState((s) => ({ busy: { ...s.busy, [t.id]: false } }))
  }
}

/** Runs the repository's command that prepares the task's worktree (Go asks first unless the user allowed it). */
export async function prepareTask(t: TaskView): Promise<void> {
  try {
    await TaskAPI.Prepare(t.id) // the row shows how it goes, and a failure
  } catch (err) {
    const message = errorMessage(err)
    if (!message.includes('cancelled')) showToast(message, 'error')
  }
}

/** Keep CI green for the task's pull request: Go asks how in a native dialog. */
export const startCIRepair = (t: TaskView) => withBusy(t, () => TaskAPI.StartCIRepair(t.id))

/** Pushes the checked CI fix that waits, after Go's native question. */
export const pushCIRepair = (t: TaskView) => withBusy(t, () => TaskAPI.PushCIRepair(t.id))

/** Ends the task's CI repair, or clears the line of one that has stopped. */
export const stopCIRepair = (t: TaskView) => TaskAPI.StopCIRepair(t.id).catch((err) => showToast(errorMessage(err), 'error'))

/** Merges the task into its base checkout; on conflicts offers the agent hand-off. True when it was merged. */
export async function mergeTask(t: TaskView): Promise<boolean> {
  if (!(await confirmAction(`Merge ${t.branch} (${t.ahead} commit(s)) into ${t.base}?`, 'Merge'))) return false
  const res = await withBusy(t, () => TaskAPI.Merge(t.id))
  if (!res) return false
  if (res.merged) {
    showToast(`Merged ${t.branch} into ${t.base}`)
    return true
  }
  const list = res.conflicts.slice(0, 5).join(', ') + (res.conflicts.length > 5 ? ', …' : '')
  const ok = await confirmAction(
    `Merging into ${t.base} would conflict in ${list}. Nothing was changed. Merge ${t.base} into the task's branch instead and let an agent resolve the conflicts there? Then merge again.`,
    'Resolve with agent',
  )
  if (ok) await resolveInTask(t)
  return false
}

async function resolveInTask(t: TaskView): Promise<void> {
  const files = await withBusy(t, () => TaskAPI.UpdateFromBase(t.id))
  if (!files) return
  if (files.length === 0) {
    showToast(`${t.base} merged into the task cleanly: merge the task again`)
    return
  }
  await showFolder(t.worktree)
  await resolveConflictsWithAgent(t.worktree, 'merging', files)
}

/** What Create PR would publish for t now; null when that could not be read (a toast says why). */
export async function readPullRequestText(t: TaskView): Promise<PullRequestText | null> {
  try {
    return await TaskAPI.PullRequestText(t.id)
  } catch (err) {
    showToast(errorMessage(err), 'error')
    return null
  }
}

/** Pushes the branch and opens a pull request (Go asks for confirmation first). True when it was created. */
export async function createTaskPullRequest(t: TaskView): Promise<boolean> {
  try {
    useTasks.setState((s) => ({ busy: { ...s.busy, [t.id]: true } }))
    const url = await TaskAPI.CreatePullRequest(t.id)
    showToast(`Pull request created: ${url}`)
    return true
  } catch (err) {
    const msg = errorMessage(err)
    if (isSignInError(msg)) requestGitHubSignIn()
    else if (!msg.includes('cancelled')) showToast(msg, 'error')
    return false
  } finally {
    useTasks.setState((s) => ({ busy: { ...s.busy, [t.id]: false } }))
  }
}

/** Hands a failed task to its agent: a draft in the task's chat, for the user to send. */
export async function askAgentAboutTask(t: TaskView): Promise<void> {
  if (!(await showFolder(t.worktree))) return
  // In the task's own conversation when it can be resumed: the agent then knows what it did. A
  // joint group's one chat runs in its lead's worktree, which openTask shows.
  await openTask(t)
  await askAgent({ prompt: failurePrompt(t), root: jointLead(t, useTasks.getState().tasks).worktree })
}

/** Tells the task's agent that a test does not notice its change: a draft in the task's chat, for the user to send. */
export async function askAgentAboutTest(t: TaskView, check: TestCheckInfo): Promise<void> {
  if (!(await showFolder(t.worktree))) return
  await openTask(t)
  await askAgent({ prompt: stillPassesPrompt(check), root: jointLead(t, useTasks.getState().tasks).worktree })
}

/**
 * Asks the task's agent why it changed one file: a question in the task's chat draft (the one ask-agent path:
 * redacted, nothing sent until the user sends it), saying when the file lies outside the expected paths or scope.
 */
export async function askAgentAboutFile(t: TaskView, f: git.FileStat): Promise<void> {
  const changes = useTasks.getState().changes[t.id]
  const outside = changes?.outside?.includes(f.path) ? outsideWhat(changes.scope ?? [], changes.scopeFrom) : null
  if (!(await showFolder(t.worktree))) return
  await openTask(t)
  await askAgent({ prompt: askWhyPrompt(t, f, outside), root: jointLead(t, useTasks.getState().tasks).worktree })
}

/**
 * Reverts the task's change to one file after the user confirmed what is lost (Go: TaskAPI.RevertFile, which
 * commits the undo of a committed change on the task's branch and refuses while the agent works).
 */
export async function revertTaskFile(t: TaskView, f: git.FileStat): Promise<void> {
  if (!(await confirmAction(revertQuestion(t, f), 'Revert file'))) return
  const res = await withBusy(t, () => TaskAPI.RevertFile(t.id, f.path))
  if (!res) return
  showToast(revertDone(res.paths, res.commit))
  void loadChanges([t.id])
}

/**
 * Marks (or unmarks) one file of a task's changes as reviewed by the user: their direct action, never automatic
 * (opening a diff does not mark it). Go records the file's content now; the mark clears when the file changes again.
 */
export async function setFileReviewed(t: TaskView, path: string, reviewed: boolean): Promise<void> {
  try {
    const stat = await TaskAPI.SetReviewed(t.id, [path], reviewed)
    useTasks.setState((s) => ({ changes: { ...s.changes, [t.id]: stat } }))
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}

/**
 * Keeps one task of a group: merges it (or opens its pull request), exactly as
 * Merge and Create PR do, then offers to remove the others. Each removal goes
 * through removeTask's own questions about uncommitted work and unmerged branches.
 */
export async function keepTask(t: TaskView, how: 'merge' | 'pr'): Promise<void> {
  const kept = how === 'merge' ? await mergeTask(t) : await createTaskPullRequest(t)
  if (!kept) return
  await loadTasks()
  const others = groupMates(t, useTasks.getState().tasks)
  if (others.length === 0) return
  if (!(await confirmAction(removeOthersQuestion(t, others), others.length === 1 ? 'Remove it' : 'Remove them'))) return
  for (const o of others) await removeTask(o, true)
  if (useTasks.getState().compare?.group === t.group) closeCompare()
}

/** Opens the comparison of a group of tasks. */
export async function openCompare(group: string): Promise<void> {
  useTasks.setState({ compare: { group, data: null, path: null, file: null, pair: null, between: null, error: null } })
  await refreshCompare()
}

export function closeCompare(): void {
  useTasks.setState({ compare: null })
}

const patchCompare = (group: string, patch: Partial<CompareState>) =>
  useTasks.setState((s) => (s.compare?.group === group ? { compare: { ...s.compare, ...patch } } : {}))

/** Re-reads the open comparison (the file list, and the selected file's diffs). */
export async function refreshCompare(): Promise<void> {
  const open = useTasks.getState().compare
  if (!open) return
  try {
    const data = await TaskAPI.Compare(open.group)
    const live = data.tasks.filter((c) => !c.task.stale).map((c) => c.task.id)
    const now = useTasks.getState().compare
    const pair = now?.pair && now.pair.every((id) => live.includes(id)) ? now.pair : live.length >= 2 ? ([live[0], live[1]] as [string, string]) : null
    patchCompare(open.group, { data, pair, error: null })
    const path = now?.path && data.files.some((f) => f.path === now.path) ? now.path : (data.files[0]?.path ?? null)
    await selectCompareFile(path)
  } catch (err) {
    patchCompare(open.group, { error: errorMessage(err) })
  }
}

/** Shows one file of the open comparison: its diff in every task, and between the chosen pair. */
export async function selectCompareFile(path: string | null): Promise<void> {
  const open = useTasks.getState().compare
  if (!open) return
  if (path === null) {
    patchCompare(open.group, { path: null, file: null, between: null })
    return
  }
  if (path !== open.path) patchCompare(open.group, { path, file: null, between: null })
  try {
    const [file, between] = await Promise.all([
      TaskAPI.CompareFile(open.group, path),
      open.pair ? TaskAPI.DiffBetween(open.pair[0], open.pair[1], path) : Promise.resolve(null),
    ])
    if (useTasks.getState().compare?.path === path) patchCompare(open.group, { file, between, error: null })
  } catch (err) {
    patchCompare(open.group, { error: errorMessage(err) })
  }
}

/** Chooses the two tasks of the direct diff. */
export async function setComparePair(pair: [string, string]): Promise<void> {
  const open = useTasks.getState().compare
  if (!open || pair[0] === pair[1]) return
  patchCompare(open.group, { pair, between: null })
  await selectCompareFile(open.path)
}

/** Opens a compared file in the diff view of one task, against where it left its base. */
export function openComparedFileDiff(c: main.ComparedTask, path: string, origPath: string): void {
  useEditor.getState().openRevisionDiff({
    repoRoot: c.task.worktree,
    path: joinPath(c.task.worktree, path),
    basePath: joinPath(c.task.worktree, origPath || path),
    baseRev: c.mergeBase,
    baseLabel: c.task.base,
  })
}

/**
 * Removes a task after confirming; closes its chats and its folder first.
 * asked: the user already said yes to removing it (the questions about work that
 * would be lost are still asked).
 */
export async function removeTask(t: TaskView, asked = false): Promise<void> {
  const { roots } = useWorkspace.getState()
  if (roots[0] === t.worktree) {
    showToast("The task's folder is this window's main folder: open another folder first", 'error')
    return
  }
  let info: main.RemoveInfo
  try {
    info = await TaskAPI.RemoveCheck(t.id)
  } catch (err) {
    showToast(errorMessage(err), 'error')
    return
  }
  const what = t.stale ? 'The task is forgotten (its folder is already gone).' : `Its chats are stopped and the folder ${t.worktree} is deleted.`
  const joint = removeJointNote(info)
  if (!asked && !(await confirmAction(`Remove the task "${t.title}"? ${what}${joint ? ` ${joint}` : ''}`, 'Remove'))) return
  const q = removeQuestions(info)
  const which = asked ? `${t.branch}: ` : ''
  if (q.discard && !(await confirmAction(which + q.discard, 'Delete them'))) return
  const deleteBranch = q.branch ? await confirmAction(which + q.branch, 'Delete branch') : false
  const chat = useAgentChat.getState()
  for (const s of Object.values(chat.sessions)) if (isWithin(t.worktree, s.cwd)) await chat.stop(s.id)
  // The chat a member shares with its group runs in the lead's worktree.
  const lead = info.stopsJointChat ? jointLead(t, useTasks.getState().tasks) : t
  if (lead !== t) for (const s of Object.values(chat.sessions)) if (isWithin(lead.worktree, s.cwd)) await chat.stop(s.id)
  if (roots.includes(t.worktree)) await useWorkspace.getState().removeRoot(t.worktree)
  else useEditor.getState().closePaths([t.worktree])
  const res = await withBusy(t, () =>
    TaskAPI.Remove(t.id, main.RemoveOptions.createFrom({ discardChanges: !!q.discard, deleteBranch })),
  )
  if (!res) return
  showToast(res.branchKept ? `Task removed; the branch ${t.branch} was kept` : 'Task removed')
  void loadTasks()
}
