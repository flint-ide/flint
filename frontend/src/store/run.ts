import { createStore } from '../lib/store'
import * as RunAPI from '../../bindings/flint/runapi'
import { EventsOn } from '../wails/runtime'
import { runconfig, testrun } from '../wails/models'
import type { CoverageSummary } from '../../bindings/flint/models'
import { Workspace, errorMessage } from '../api/backend'
import { createReorderer } from '../lib/reorder'
import {
  applyNodes, countTests, emptyTree, failedNodes, nodeRequest, rerunFailedRequest, statusOf,
  type TestNode, type TestRequest, type TestTree,
} from '../lib/runTree'
import { testLang, type TestGutterHooks, type TestMark } from '../lib/testFiles'
import { extensionTestRunnerFor } from '../lib/extensionTools'
import { showToast } from './dialog'
import { useEditor, viewFor } from './editor'
import { onFileChanged } from './fsEvents'
import { decodeBase64 } from './terminal'
import { useWorkspace } from './workspace'
import { coverTests, useCoverage } from './coverage'
import { followedRoot, rootFor } from './activeRoot'
import { askAgent } from '../lib/askAgent'
import { failedTestsPrompt } from '../lib/agentPrompt'
import { describeRunCommand, describeTestRequest, failedExit, runExitPrompt } from '../lib/failurePrompts'
import { runSummary } from '../lib/alerts'
import { alertDone } from './alerts'
import { parseRunAdoption } from '../lib/runAdopt'
import { afterClose, shownRunKey } from '../lib/runPanel'
import { fromContainer } from '../lib/containerPaths'
import { basename, dirname, isAbsolute, resolvePath } from '../lib/paths'

// Run configurations (.flint/run.json + detected ones) and test runs. Every
// action is a plain exported function so the toolbar, shortcuts, the editor
// gutter, a command palette or a "fix failed tests with the agent" button can
// all drive the same thing. Running processes are never part of session
// restore; only the selected configuration is remembered (store/session.ts).
// With several workspace folders the configurations shown are those of the active
// tab's folder (like the Commit panel); each folder keeps its own selection.

export type RunConfig = runconfig.Config
export type RunType = 'command' | 'go' | 'npm' | 'make' | 'python'

/** How a run ended (runner.Result). */
export interface RunExit {
  code: number
  signal?: string
  stopped: boolean
  elapsedMs: number
  error?: string
}

/** One run tab: a configuration or the test runner, with its latest process. */
export interface RunSession {
  key: string
  /** Current process; a rerun gets a new id so late events of the old one are dropped. */
  runId: string
  /** tool: a program a feature runs here (Go: Host.RunTool); it has no Rerun, the feature starts it. */
  kind: 'config' | 'tests' | 'tool'
  title: string
  config?: RunConfig
  /** Workspace folder a configuration runs in. */
  root?: string
  request?: TestRequest
  /** Directories relative paths in the console are tried against. */
  bases: string[]
  running: boolean
  exit: RunExit | null
  tests: TestTree
  startedAt: number
  /** Rerun of a custom launch (profiling, a run without saving); plain runs rerun `request` or the saved configuration. */
  again?: () => Promise<void>
}

/** A test run started some other way than RunAPI.StartTests (profiling, see store/profile.ts). */
export interface TestLaunch {
  /** Starts the process under runId; returns the run's title. */
  start: (runId: string) => Promise<string>
  /** Called once the process ended; null when it was replaced, closed or failed to start first. */
  onExit: (exit: RunExit | null) => void
  /** Starts the same launch again (Rerun). */
  again: () => Promise<void>
}

/** A failed test, as handed to an agent ("Fix with agent"). */
export interface FailedTest {
  name: string
  lang: TestRequest['lang']
  output: string
  dir?: string
  location?: TestNode['location']
}

interface RunState {
  /** Workspace folder whose configurations are loaded (follows the active tab's folder). */
  root: string | null
  saved: RunConfig[]
  detected: RunConfig[]
  capabilities: Record<string, runconfig.Capabilities>
  /** Why .flint/run.json could not be used. */
  loadError: string
  /** Selected configuration id per workspace folder. */
  selected: Record<string, string>
  sessions: Record<string, RunSession>
  /** Session that Stop / Rerun act on when none is given. */
  lastKey: string | null
  /** The panel under the editor; its sessions are `sessions` and `shownKey` is the one in front. */
  panelOpen: boolean
  shownKey: string | null
  /** Open configuration dialog: the draft and the id it replaces (null: new). */
  editing: { config: RunConfig; replaces: string | null } | null
}

export const TESTS_KEY = 'tests'
/** What a "run finished" notification carries back (notification:open), to show that session. */
export const runAlertId = (key: string) => `run:${key}`
export const runKeyOfAlert = (id: string) => (id.startsWith('run:') ? id.slice(4) : null)
/** Session key of a configuration; ids are only unique within one folder. */
export const configKey = (root: string, id: string) => `cfg:${id}@${root}`
/** Session key of a feature's program in a folder. */
const toolKey = (root: string, title: string) => `tool:${title}@${root}`

export const useRun = createStore<RunState>(() => ({
  root: null,
  saved: [],
  detected: [],
  capabilities: {},
  loadError: '',
  selected: {},
  sessions: {},
  lastKey: null,
  panelOpen: false,
  shownKey: null,
  editing: null,
}))

/** Opens the panel on a session; the editor's active tab stays. */
export function showRun(key: string): void {
  if (useRun.getState().sessions[key]) useRun.setState({ panelOpen: true, shownKey: key })
}

export function hideRunPanel(): void {
  useRun.setState({ panelOpen: false })
}

/** Hides the panel, or shows it again on the session in front (its output is kept while hidden). */
export function toggleRunPanel(): void {
  const s = useRun.getState()
  if (s.panelOpen) return hideRunPanel()
  const key = shownRunKey(Object.keys(s.sessions), s.shownKey)
  if (key) showRun(key)
}

// ---------- configurations ----------

export function allConfigs(s: RunState = useRun.getState()): RunConfig[] {
  return [...s.saved, ...s.detected]
}

export const isDetected = (c: RunConfig) => c.id.startsWith('detected:')

/** The selected configuration of the shown folder, falling back to the first one. */
export function selectedRunConfig(s: RunState = useRun.getState()): RunConfig | null {
  const all = allConfigs(s)
  const id = s.root ? s.selected[s.root] : undefined
  return all.find((c) => c.id === id) ?? all[0] ?? null
}

/** Selects id in root (default: the shown folder); null forgets the selection. */
export function selectRunConfig(id: string | null, root: string | null = useRun.getState().root): void {
  if (!root) return
  useRun.setState((s) => {
    if ((s.selected[root] ?? null) === id) return {}
    const { [root]: _, ...rest } = s.selected
    return { selected: id ? { ...rest, [root]: id } : rest }
  })
}

/** Selections restored from a session (folder → configuration id), on top of the current ones. */
export function restoreRunSelections(selected: Record<string, string>): void {
  useRun.setState((s) => ({ selected: { ...s.selected, ...selected } }))
}

type Loaded = Pick<RunState, 'saved' | 'detected' | 'capabilities' | 'loadError'>
const EMPTY: Loaded = { saved: [], detected: [], capabilities: {}, loadError: '' }
/** Last configurations per folder, so switching folders shows them before the reload. */
const loadedByRoot = new Map<string, Loaded>()
/** The folder configurations follow (see subscribeRunEvents). */
let following: string | null = null

export async function loadRunConfigs(root: string | null = following): Promise<void> {
  if (!root) {
    useRun.setState({ root: null, ...EMPTY })
    return
  }
  try {
    const res = await RunAPI.Configs(root)
    const loaded: Loaded = {
      saved: res.saved ?? [],
      detected: res.detected ?? [],
      capabilities: (res.capabilities ?? {}) as Loaded['capabilities'],
      loadError: res.error,
    }
    loadedByRoot.set(root, loaded)
    if (following === root) useRun.setState({ root, ...loaded })
  } catch (err) {
    showToast(`Run configurations: ${errorMessage(err)}`, 'error')
  }
}

/** Opens the dialog for config (default: the selected one). Detected ones are saved as new. */
export function editRunConfig(config: RunConfig | null = selectedRunConfig()): void {
  if (!config) return newRunConfig()
  useRun.setState({ editing: { config: runconfig.Config.createFrom(config), replaces: isDetected(config) ? null : config.id } })
}

export function newRunConfig(type: RunType = 'command'): void {
  useRun.setState({ editing: { config: runconfig.Config.createFrom({ id: '', name: '', type }), replaces: null } })
}

export function closeRunConfigDialog(): void {
  useRun.setState({ editing: null })
}

/** Writes config into .flint/run.json (replacing `replaces`) and selects it. Throws on invalid input. */
export async function saveRunConfig(config: RunConfig, replaces: string | null): Promise<RunConfig> {
  const { root, saved } = useRun.getState()
  if (!root) throw new Error('No folder open')
  // One configuration of a file prepares the worktrees of agent tasks: this one takes over.
  const others = config.preparesWorktree ? saved.map((c) => runconfig.Config.createFrom({ ...c, preparesWorktree: undefined })) : saved
  const list = replaces !== null && others.some((c) => c.id === replaces)
    ? others.map((c) => (c.id === replaces ? config : c))
    : [...others, config]
  const index = replaces !== null ? Math.max(0, list.indexOf(config)) : list.length - 1
  const result = (await RunAPI.SaveConfigs(root, list)) ?? []
  const stored = result[index] ?? result[result.length - 1]
  if (useRun.getState().root === root) useRun.setState({ saved: result })
  selectRunConfig(stored?.id ?? null, root)
  void loadRunConfigs(root) // capabilities and detection
  return stored
}

export async function deleteRunConfig(id: string): Promise<void> {
  const { root, saved, selected } = useRun.getState()
  if (!root) return
  const result = (await RunAPI.SaveConfigs(root, saved.filter((c) => c.id !== id))) ?? []
  if (useRun.getState().root === root) useRun.setState({ saved: result })
  if (selected[root] === id) selectRunConfig(null, root)
}

// ---------- running ----------

/** ▶ / ⌃R: runs (or restarts) the selected configuration. */
export async function runSelected(): Promise<void> {
  const config = selectedRunConfig()
  if (!config) return newRunConfig()
  await runConfiguration(config)
}

/** Runs config of root (default: the folder whose configurations are shown). */
export async function runConfiguration(config: RunConfig, root: string | null = useRun.getState().root): Promise<void> {
  if (!root) return
  selectRunConfig(config.id, root)
  await launchConfig(config, root)
}

/** Stands in for the id of a configuration that was never saved (Go requires one). */
export const UNSAVED_RUN_ID = 'unsaved'

/**
 * Runs config as it is in the dialog without writing it to .flint/run.json (the file is
 * committed: one-off variables stay out of it). The selection is left alone, and `again`
 * keeps Rerun on these values instead of the saved configuration's.
 */
export async function runUnsaved(config: RunConfig, root: string | null = useRun.getState().root): Promise<void> {
  if (!root) return
  const once = runconfig.Config.createFrom({ ...config, id: config.id || UNSAVED_RUN_ID })
  await launchConfig(once, root, () => runUnsaved(once, root))
}

function launchConfig(config: RunConfig, root: string, again?: () => Promise<void>): Promise<void> {
  return startSession(
    configKey(root, config.id),
    { kind: 'config', title: config.name, config, root, bases: [resolvePath(root, config.cwd || '.')], again },
    async (runId, cols, rows) => {
      await RunAPI.Start(runId, root, runconfig.Config.createFrom(config), cols, rows)
      return config.name
    },
  )
}

/** Runs tests in the Tests tab (replacing the previous test run); launch: a custom start (profiling). */
export async function runTests(req: TestRequest, launch?: TestLaunch): Promise<void> {
  const root = rootFor(req.file ?? req.dirs[0])
  await startSession(
    TESTS_KEY,
    { kind: 'tests', title: 'Tests', request: req, bases: [...req.dirs, root].filter(Boolean), again: launch?.again },
    launch?.start ?? ((runId) => RunAPI.StartTests(runId, testrun.Request.createFrom(req))),
    launch?.onExit,
  )
}

/** A file whose tests an extension's test runner runs (Flint's own test files excluded). */
export const extensionTestFile = (path: string | null | undefined): path is string =>
  !!path && !testLang(path) && !!extensionTestRunnerFor(path)

/** An extension runner's request for path: the project folder, the file and maybe some tests. */
const extensionRequest = (path: string, tests?: string[]): TestRequest => ({ lang: 'ext', dirs: [rootFor(path) || dirname(path)], file: path, tests })

/** Runs one test (full name as in the gutter / results tree) of a test file. */
export function runTestAt(path: string, name: string): Promise<void> {
  const lang = testLang(path)
  if (!lang) return extensionTestFile(path) ? runTests(extensionRequest(path, [name])) : Promise.resolve()
  return runTests({ lang, dirs: [dirname(path)], file: lang === 'js' ? path : undefined, tests: [name] })
}

export function runTestsInFile(path: string): Promise<void> {
  const lang = testLang(path)
  if (!lang) return extensionTestFile(path) ? runTests(extensionRequest(path)) : Promise.resolve()
  return runTests({ lang, dirs: [dirname(path)], file: path })
}

/** Go: the file's package; JS: every test of the file's package.json project. */
export function runTestsInPackage(path: string): Promise<void> {
  const lang = testLang(path)
  if (!lang) return Promise.resolve()
  return runTests({ lang, dirs: [dirname(path)] })
}

export function rerunFailedTests(): Promise<void> {
  const session = useRun.getState().sessions[TESTS_KEY]
  const req = session?.request && rerunFailedRequest(session.tests, session.request)
  if (!req) {
    showToast('No failed tests to rerun')
    return Promise.resolve()
  }
  return runTests(req)
}

/** Reruns one node of the results tree (a package, suite or test). */
export function runTestNode(node: TestNode): Promise<void> {
  const req = useRun.getState().sessions[TESTS_KEY]?.request
  return req ? runTests(nodeRequest(node, req)) : Promise.resolve()
}

/** The failures of the last test run, innermost first (for "Fix with agent"). */
export function failedTests(): FailedTest[] {
  const session = useRun.getState().sessions[TESTS_KEY]
  if (!session?.request) return []
  const lang = session.request.lang
  return failedNodes(session.tests).map((n) => ({ name: n.test ?? n.name, lang, output: n.output ?? '', dir: n.dir, location: n.location }))
}

/** Hands the last run's failures to the agent chat (draft, or sent right away). */
export async function fixFailedTestsWithAgent(send = false): Promise<void> {
  const failed = failedTests()
  if (failed.length === 0) return showToast('No failed tests')
  const req = useRun.getState().sessions[TESTS_KEY]?.request
  const root = rootFor(req?.file ?? req?.dirs[0])
  const attachments = failed.flatMap((t) => (t.location ? [{ path: t.location.path, startLine: t.location.line, endLine: t.location.line }] : []))
  await askAgent({ prompt: failedTestsPrompt(failed, root), attachments, send, root })
}

/**
 * Whether a run ended in a way "Fix with agent" can help with: not stopped by the
 * user, and non-zero, killed or not started. For tests only when no test failed:
 * then the failed-tests prompt is the better one.
 */
export function canFixRunExit(session: RunSession | undefined | null): session is RunSession {
  if (!session || session.running || !failedExit(session.exit)) return false
  return session.kind !== 'tests' || failedNodes(session.tests).length === 0
}

/** The session "Fix Failed Run with Agent" acts on: the one in the open panel, else the last run. */
export function fixableRunKey(): string | null {
  const key = currentKey()
  return key && canFixRunExit(useRun.getState().sessions[key]) ? key : null
}

/** Hands a failed run (command, how it ended, the end of its output) to the agent chat. */
export async function fixRunExitWithAgent(key: string | null = fixableRunKey(), send = false): Promise<void> {
  const session = key ? useRun.getState().sessions[key] : undefined
  if (!canFixRunExit(session)) return showToast('The last run did not fail')
  const root = session.root ?? rootFor(session.request?.file ?? session.request?.dirs[0] ?? session.bases[0])
  const config = session.config
  const prompt = runExitPrompt(
    {
      title: session.title,
      kind: session.kind === 'tests' ? 'tests' : 'config',
      command: config ? describeRunCommand(config) : session.request ? describeTestRequest(session.request, root) : session.title,
      cwd: session.bases[0] ?? root,
      // Names only: values may be credentials and are never read into a prompt.
      envNames: Object.keys(config?.env ?? {}).sort(),
      exit: session.exit!,
      output: outputs.get(key!)?.text ?? '',
    },
    root,
  )
  await askAgent({ prompt, send, root })
}

/** ⌃⇧R: the test at the cursor in a test file, else the selected configuration. */
export async function runContext(): Promise<void> {
  const { tabs, activeId } = useEditor.getState()
  const tab = tabs.find((t) => t.id === activeId)
  if (tab?.kind !== 'file' || !testLang(tab.path)) return runSelected()
  const view = viewFor(tab.id)
  if (!view) return runTestsInFile(tab.path)
  const line = view.state.doc.lineAt(view.state.selection.main.head).number
  const marks = ((await RunAPI.TestMarks(tab.path, view.state.doc.toString()).catch(() => [])) ?? []) as TestMark[]
  const at = marks.filter((m) => m.name && m.line <= line).pop()
  return at ? runTestAt(tab.path, at.name) : runTestsInFile(tab.path)
}

/** Stops a session (default: the last one used). */
export async function stopRun(key: string | null = currentKey()): Promise<void> {
  const session = key ? useRun.getState().sessions[key] : undefined
  if (session?.running) await RunAPI.Stop(session.runId)
}

/** Runs a session again with what it ran last (a configuration edited meanwhile runs as saved). */
export async function rerun(key: string | null = currentKey()): Promise<void> {
  const session = key ? useRun.getState().sessions[key] : undefined
  if (!session || session.kind === 'tool') return runSelected()
  if (session.again) return session.again()
  if (session.kind === 'tests' && session.request) return runTests(session.request)
  if (session.config) {
    const shown = session.root === useRun.getState().root
    const latest = (shown && allConfigs().find((c) => c.id === session.config!.id)) || session.config
    return runConfiguration(latest, session.root)
  }
}

/** Closes a session's tab in the panel, stopping its process. */
export async function closeRunSession(key: string): Promise<void> {
  const session = useRun.getState().sessions[key]
  if (session?.running) await RunAPI.Stop(session.runId).catch(() => undefined)
  if (session) dropRun(session.runId)
  consoles.delete(key)
  backlog.delete(key)
  outputs.delete(key)
  sizes.delete(key)
  useRun.setState((s) => {
    const { [key]: _, ...sessions } = s.sessions
    const shownKey = afterClose(Object.keys(s.sessions), key, s.shownKey)
    return { sessions, shownKey, panelOpen: s.panelOpen && shownKey !== null, lastKey: s.lastKey === key ? null : s.lastKey }
  })
}

/** The session Stop / Rerun target: the one in the open panel, else the last started one. */
export function currentKey(): string | null {
  const { sessions, lastKey, panelOpen, shownKey } = useRun.getState()
  return panelOpen && shownKey && sessions[shownKey] ? shownKey : lastKey
}

/** Process ids → the session (key) they belong to. */
const runKeys = new Map<string, string>()
/** Process ids → what to do once they ended (TestLaunch.onExit). */
const exitHooks = new Map<string, (exit: RunExit | null) => void>()

function settleExit(runId: string, exit: RunExit | null): void {
  const hook = exitHooks.get(runId)
  exitHooks.delete(runId)
  hook?.(exit)
}

/** Forgets a process (tab closed or rerun): its late events are dropped. */
function dropRun(runId: string): void {
  settleExit(runId, null)
  runKeys.delete(runId)
  pendingNodes.delete(runId)
  inputs.delete(runId)
  deliver.forget(runId)
}

async function startSession(
  key: string,
  base: Pick<RunSession, 'kind' | 'title' | 'config' | 'root' | 'request' | 'bases' | 'again'>,
  start: (runId: string, cols: number, rows: number) => Promise<string>,
  onExit?: (exit: RunExit | null) => void,
): Promise<void> {
  const prev = useRun.getState().sessions[key]
  if (prev?.running) await RunAPI.Stop(prev.runId).catch(() => undefined)
  if (prev) dropRun(prev.runId)
  const runId = crypto.randomUUID()
  runKeys.set(runId, key)
  if (onExit) exitHooks.set(runId, onExit)
  resetConsole(key)
  const session: RunSession = { key, runId, running: true, exit: null, tests: emptyTree, startedAt: Date.now(), ...base }
  useRun.setState((s) => ({ sessions: { ...s.sessions, [key]: session }, lastKey: key }))
  notifyResults()
  showRun(key)
  const size = sizes.get(key) ?? { cols: 120, rows: 30 }
  try {
    const title = await start(runId, size.cols, size.rows)
    if (title && title !== base.title) updateSession(key, runId, () => ({ title }))
  } catch (err) {
    const message = errorMessage(err)
    writeConsole(key, new TextEncoder().encode(`\x1b[31m${message}\x1b[0m\r\n`))
    updateSession(key, runId, () => ({ running: false, exit: { code: -1, stopped: false, elapsedMs: 0, error: message } }))
    settleExit(runId, null)
    showToast(message, 'error')
  }
}

/**
 * Shows a run the backend started by itself (an agent's run_tests or
 * run_configuration tool, a feature's program) in the run panel, like one started here. It runs
 * synchronously in the event handler: the run's first output follows at once.
 */
function adoptRun(payload: unknown): void {
  const a = parseRunAdoption(payload)
  if (!a || runKeys.has(a.id)) return
  const key = a.kind === 'tests' ? TESTS_KEY : a.kind === 'tool' ? toolKey(a.root, a.title) : configKey(a.root, a.config.id)
  const base: Pick<RunSession, 'kind' | 'title' | 'config' | 'root' | 'request' | 'bases' | 'again'> = a.kind === 'tests'
    ? { kind: 'tests', title: 'Tests', request: a.request, bases: [...a.request.dirs, a.root].filter(Boolean), again: a.coverage ? () => coverTests(a.request) : undefined }
    : a.kind === 'tool' ? { kind: 'tool', title: a.title, root: a.root, bases: [a.root] }
    : { kind: 'config', title: a.config.name, config: runconfig.Config.createFrom(a.config), root: a.root, bases: [resolvePath(a.root, a.config.cwd || '.')] }
  const prev = useRun.getState().sessions[key]
  if (prev?.running) void RunAPI.Stop(prev.runId).catch(() => undefined)
  if (prev) dropRun(prev.runId)
  runKeys.set(a.id, key)
  resetConsole(key)
  const session: RunSession = { key, runId: a.id, running: true, exit: null, tests: emptyTree, startedAt: Date.now(), ...base, title: a.title || base.title }
  useRun.setState((s) => ({ sessions: { ...s.sessions, [key]: session }, lastKey: key }))
  notifyResults()
  // An agent's run leaves the panel as it is: the user is in the chat, and the session is
  // there to look at. A feature's program was asked for by the user just now.
  if (a.kind === 'tool') showRun(key)
}

/** Opens the panel on the session process runId belongs to; false when it was closed. */
export function showRunOf(runId: string): boolean {
  const key = runKeys.get(runId)
  if (key) showRun(key)
  return key !== undefined
}

/** Updates a session only while runId is still its current process. */
function updateSession(key: string, runId: string, patch: (s: RunSession) => Partial<RunSession>): void {
  useRun.setState((s) => {
    const session = s.sessions[key]
    if (!session || session.runId !== runId) return {}
    return { sessions: { ...s.sessions, [key]: { ...session, ...patch(session) } } }
  })
}

// ---------- console ----------

export interface RunConsole {
  write: (data: Uint8Array) => void
  reset: () => void
}

const consoles = new Map<string, RunConsole>()
const backlog = new Map<string, Uint8Array[]>()
const sizes = new Map<string, { cols: number; rows: number }>()
const MAX_BACKLOG_CHUNKS = 2000

/**
 * The end of each session's output as text, for "Fix with agent" (outputTail cuts
 * lines from it then). Private like backlog, not store state: it changes per chunk.
 */
const outputs = new Map<string, { decoder: TextDecoder; text: string }>()
const MAX_OUTPUT_CHARS = 64 * 1024

function keepOutput(key: string, data: Uint8Array): void {
  let out = outputs.get(key)
  if (!out) outputs.set(key, (out = { decoder: new TextDecoder(), text: '' }))
  out.text += out.decoder.decode(data, { stream: true })
  if (out.text.length > MAX_OUTPUT_CHARS * 2) out.text = out.text.slice(-MAX_OUTPUT_CHARS)
}

/** A mounted run view registers its xterm; output from before is replayed. */
export function attachConsole(key: string, sink: RunConsole): () => void {
  consoles.set(key, sink)
  for (const chunk of backlog.get(key) ?? []) sink.write(chunk)
  backlog.delete(key)
  return () => {
    if (consoles.get(key) === sink) consoles.delete(key)
  }
}

function writeConsole(key: string, data: Uint8Array): void {
  keepOutput(key, data)
  const sink = consoles.get(key)
  if (sink) return sink.write(data)
  // Appended in place (a private buffer, not store state): copying it per chunk made a
  // long run without a mounted console quadratic.
  const pending = backlog.get(key)
  if (!pending) backlog.set(key, [data])
  else if (pending.push(data) > MAX_BACKLOG_CHUNKS) pending.shift()
}

function resetConsole(key: string): void {
  backlog.delete(key)
  outputs.delete(key)
  consoles.get(key)?.reset()
}

export function setConsoleSize(key: string, cols: number, rows: number): void {
  sizes.set(key, { cols, rows })
  const session = useRun.getState().sessions[key]
  if (session?.running) void RunAPI.Resize(session.runId, cols, rows).catch(() => undefined)
}

interface InputQueue {
  pending: string
  inFlight: boolean
}
const inputs = new Map<string, InputQueue>()

/** Keystrokes for a running configuration, one write in flight at a time (like terminals). */
export function sendRunInput(key: string, data: string): void {
  const session = useRun.getState().sessions[key]
  if (!session?.running || session.kind !== 'config') return
  const q = inputs.get(session.runId) ?? { pending: '', inFlight: false }
  inputs.set(session.runId, q)
  q.pending += data
  if (!q.inFlight) void flushInput(session.runId, q)
}

async function flushInput(runId: string, q: InputQueue): Promise<void> {
  q.inFlight = true
  while (q.pending) {
    const chunk = q.pending
    q.pending = ''
    try {
      await RunAPI.Write(runId, chunk)
    } catch {
      q.pending = ''
    }
  }
  q.inFlight = false
}

/** Opens a path printed by a run, trying the session's directories for relative ones. */
export async function openRunLink(key: string, path: string, line?: number, column?: number, dir?: string): Promise<void> {
  const session = useRun.getState().sessions[key]
  const root = session?.root ?? rootFor(session?.bases[0])
  const dirs = new Set([dir ?? '', ...(session?.bases ?? []), ...Object.values(session?.tests.nodes ?? {}).flatMap((n) => (n.dir ? [n.dir] : [])), root])
  const candidates = isAbsolute(path) ? [fromContainer(root, path) ?? path] : [...dirs].filter(Boolean).map((d) => resolvePath(d, path))
  for (const candidate of candidates) {
    if (await fileExists(candidate)) {
      useEditor.getState().openFile(candidate, line ? { line, from: Math.max(0, (column ?? 1) - 1), to: Math.max(0, (column ?? 1) - 1) } : undefined)
      return
    }
  }
  showToast(`${path} not found`, 'error')
}

/** Whether path is an existing file (a listing of its folder: no binding for a single stat). */
export async function fileExists(path: string): Promise<boolean> {
  const entries = await Workspace.ListDir(dirname(path)).catch(() => null)
  const name = basename(path)
  return !!entries?.some((e) => e.name === name && !e.isDir)
}

// ---------- test results for the editor gutter ----------

const resultListeners = new Set<() => void>()
let notifyQueued = false

/** Coalesced to one notification per frame while results stream in. */
function notifyResults(): void {
  if (notifyQueued) return
  notifyQueued = true
  requestAnimationFrame(() => {
    notifyQueued = false
    resultListeners.forEach((fn) => fn())
  })
}

export const testGutterHooks: TestGutterHooks = {
  run: (path, mark, alt) => {
    if (mark.kind === 'file') void (alt ? runTestsInPackage(path) : runTestsInFile(path))
    else void runTestAt(path, mark.name)
  },
  status: (path, name) => {
    const tree = useRun.getState().sessions[TESTS_KEY]?.tests
    return tree ? statusOf(tree, path, name) : undefined
  },
  onResults: (listener) => {
    resultListeners.add(listener)
    return () => resultListeners.delete(listener)
  },
}

// ---------- events ----------

interface RunEventMsg {
  id: string
  seq?: number
  data?: string
  tests?: TestNode[]
  exit?: RunExit
}

/**
 * Test nodes waiting for the next frame, by process id: a run reporting thousands of
 * tests updates the tree (and every view of it) once per frame, not once per event.
 */
const pendingNodes = new Map<string, { key: string; nodes: TestNode[] }>()
let nodesQueued = false

function queueNodes(key: string, runId: string, nodes: TestNode[]): void {
  const pending = pendingNodes.get(runId)
  if (pending) for (const n of nodes) pending.nodes.push(n)
  else pendingNodes.set(runId, { key, nodes: [...nodes] })
  if (nodesQueued) return
  nodesQueued = true
  requestAnimationFrame(() => {
    nodesQueued = false
    for (const id of [...pendingNodes.keys()]) flushNodes(id)
  })
}

function flushNodes(runId: string): void {
  const pending = pendingNodes.get(runId)
  if (!pending) return
  pendingNodes.delete(runId)
  updateSession(pending.key, runId, (s) => ({ tests: applyNodes(s.tests, pending.nodes) }))
  notifyResults()
}

function applyRunEvent(runId: string, ev: RunEventMsg): void {
  const key = runKeys.get(runId) // undefined: closed tab or replaced by a rerun
  if (key && ev.data) writeConsole(key, decodeBase64(ev.data))
  if (key && ev.tests?.length) queueNodes(key, runId, ev.tests)
  if (!ev.exit) return
  // The exit is the process's last event: settle its results first, then forget it.
  flushNodes(runId)
  if (key) updateSession(key, runId, () => ({ running: false, exit: ev.exit! }))
  const session = key ? useRun.getState().sessions[key] : undefined
  const summary = session && runSummary({ kind: session.kind, exit: ev.exit, tests: countTests(session.tests) })
  if (session && summary) alertDone(session.title, summary, runAlertId(session.key))
  settleExit(runId, ev.exit)
  inputs.delete(runId)
  deliver.forget(runId)
}

const deliver = createReorderer<RunEventMsg>(applyRunEvent)

let subscribed = false
export function subscribeRunEvents(): void {
  if (subscribed) return
  subscribed = true
  EventsOn('run:event', (ev: RunEventMsg) => deliver(ev.id, ev))
  EventsOn('run:adopt', adoptRun)
  // The coverage of a run `flint task coverage` started: Go read it already.
  EventsOn('coverage:loaded', (summary: CoverageSummary) => useCoverage.setState({ summary }))

  // Configurations follow the active tab's workspace folder and edits of its .flint/run.json.
  let unwatch: (() => void) | null = null
  const follow = () => {
    const root = followedRoot(following)
    if (root === following) return
    following = root
    unwatch?.()
    unwatch = root ? onFileChanged(`${root}/.flint/run.json`, () => void loadRunConfigs(root)) : null
    // Show what is known about the folder at once; the reload refreshes it.
    useRun.setState({ root, ...((root && loadedByRoot.get(root)) || EMPTY) })
    void loadRunConfigs(root)
  }
  useWorkspace.subscribe((s, prev) => {
    if (s.roots !== prev.roots) {
      for (const r of loadedByRoot.keys()) if (!s.roots.includes(r)) loadedByRoot.delete(r)
      follow()
    }
  })
  useEditor.subscribe((s, prev) => {
    if (s.activeId !== prev.activeId) follow()
  })
  follow()
}
