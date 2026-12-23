import * as SessionAPI from '../../bindings/flint/sessionapi'
import { Scratch, errorMessage } from '../api/backend'
import { showToast } from './dialog'
import { MAX_TAB_DATA, SESSION_BUDGET, SESSION_LIMIT, SNAPSHOT_VERSION, chatsNeedSave, fileInSession, fitSnapshot, inside, parseSnapshot, trimChat, type Fit, type SavedTab, type Snapshot } from '../lib/sessionSnapshot'
import { sessionSaver } from '../lib/sessionSave'
import * as Diagnostics from '../../bindings/flint/diagnosticsapi'
import { tabKind } from '../lib/contributions'
import { tabKeyOf, webviewTabId } from '../features/extensions/webviewEvents'
import { diffTabId, fileTabId, historyTabId, isPeeked, remoteFileTabId, revisionDiffTabId, scratchTabId, useEditor, viewFor, type Tab } from './editor'
import { addressName, remoteUri } from '../lib/remoteUri'
import { recentOutput, terminalTabId, TerminalBackend, useTerminal } from './terminal'
import { chatTabId, useAgentChat } from './agentChat'
import { restoreRunSelections, useRun } from './run'
import { setAllBreakpoints, useDebug } from './debug'
import { parseBreakpoints, savedBreakpoints } from '../lib/breakpoints'
import { coerceResume, resumeCommand, type TerminalResume } from '../lib/terminalResume'
import { restoreMode } from '../lib/backgroundTerminals'
import { isRemoteTermId, restoreRemoteTab } from '../lib/machines'
import { configuredMachineIds } from './machines'
import { liveTerminalIds, noteUnclaimedTerminals } from './backgroundTerminals'
import { basename } from '../lib/paths'

// What was open in a project (tabs, terminals, agent chats) is saved per project
// so a restart comes back as it was left. Terminals reopen as new shells in their
// last directory with the earlier output dimmed above, and an agent CLI that ran
// in one (claude, codex) is started again on its conversation; chats keep their
// transcript and reconnect to the agent's conversation on the next message.
// With background terminals on, a terminal whose shell the background host still
// runs attaches to it instead (lib/backgroundTerminals.ts, restoreMode). A terminal on a
// machine (its id is "<machine>:<session>") only ever re-attaches: the saved id carries the
// machine, so the snapshot format is unchanged (lib/machines.ts, restoreRemoteTab).

const SAVE_DELAY_MS = 1500
const SAVE_MAX_WAIT_MS = 10_000
const SCROLLBACK_LINES = 400

/** The agent CLI each live terminal ran at its last save (terminal id → what to resume). */
const agentIn = new Map<string, TerminalResume | null>()

/** All folders of the workspace being saved (the primary one first). */
let workspaceRoots: string[] = []

/** Keeps the saved folder list in step with the workspace and saves the change. */
export function setSessionRoots(roots: string[]): void {
  const changed = roots.join('\0') !== workspaceRoots.join('\0')
  workspaceRoots = roots
  if (changed) scheduleSave()
}

/**
 * The session of root as it is saved: fitted under SESSION_BUDGET, with its JSON when it is at most
 * SESSION_LIMIT (Go decides about the margin between them: redaction may grow it a little or not).
 */
async function capture(root: string): Promise<Fit> {
  const sessions = useAgentChat.getState().sessions
  const dormant = new Set(Object.values(sessions).flatMap((s) => (s.dormant ? [s.id] : [])))
  return fitSnapshot(await captureAll(root), SESSION_BUDGET, dormant, SESSION_LIMIT)
}

async function captureAll(root: string): Promise<Snapshot> {
  const roots = root ? (workspaceRoots[0] === root ? workspaceRoots : [root]) : []
  const { tabs: all, activeId, hidden } = useEditor.getState()
  const tabs = all.filter((t) => !isPeeked(hidden, t))
  const saved: (SavedTab | null)[] = await Promise.all(tabs.map((t) => captureTab(t, roots)))
  const kept = tabs.flatMap((t, i) => (saved[i] ? [{ id: t.id, tab: saved[i]! }] : []))
  const { selected } = useRun.getState()
  const runConfigs = Object.fromEntries(roots.flatMap((r) => (selected[r] ? [[r, selected[r]]] : [])))
  const breakpoints = useDebug.getState().breakpoints
  const snap: Snapshot = {
    version: SNAPSHOT_VERSION,
    active: kept.findIndex((k) => k.id === activeId),
    tabs: kept.map((k) => k.tab),
    ...(Object.keys(runConfigs).length ? { runConfigs } : {}),
    breakpoints: Object.assign({}, ...roots.map((r) => savedBreakpoints(breakpoints, r))),
  }
  return roots.length > 1 ? { ...snap, roots: roots.slice(1) } : snap
}

async function captureTab(t: Tab, roots: string[]): Promise<SavedTab | null> {
  if (roots.length === 0 && t.kind !== 'file') return null
  const inWorkspace = (path: string) => roots.some((r) => inside(path, r))
  switch (t.kind) {
    case 'file': {
      if (!fileInSession(t.path, t.openedIn, roots)) return null
      const view = viewFor(t.id)
      if (!view) return { kind: 'file', path: t.path }
      const head = view.state.selection.main.head
      const line = view.state.doc.lineAt(head)
      return { kind: 'file', path: t.path, line: line.number, col: head - line.from }
    }
    case 'remote-file':
      return { kind: 'remote-file', machine: t.machine, folder: t.folder, path: t.path } // the address only: no contents, no cursor
    case 'scratch':
      return { kind: 'scratch', scratchId: t.scratchId, scratchKind: t.scratchKind, title: t.title }
    case 'diff': {
      if (!inWorkspace(t.path)) return null
      const { path, basePath, repoRoot, title, baseRev, rev, baseLabel, label } = t
      return { kind: 'diff', path, basePath, repoRoot, title, baseRev, rev, baseLabel, label }
    }
    case 'history':
      return inWorkspace(t.path) ? { kind: 'history', path: t.path } : null
    case 'terminal': {
      const term = useTerminal.getState().tabs.find((x) => x.id === t.termId)
      // A shell in a container is not reopened as one of this computer.
      if (!term || term.container || (!roots.includes(term.project ?? '') && !inWorkspace(term.cwd))) return null
      const live = term.exitCode === null
      const cwd = live ? await TerminalBackend.Cwd(t.termId).catch(() => '') : ''
      // Only while a command runs: at the prompt there is no agent to come back to.
      // A shell that is gone (Flint is quitting) keeps what it ran last.
      if (live) agentIn.set(t.termId, term.command ? coerceResume(await TerminalBackend.Resume(t.termId).catch(() => null)) : null)
      const resume = agentIn.get(t.termId) ?? null
      return {
        kind: 'terminal', id: t.termId, title: t.title, pinned: term.pinned, env: term.env, tag: term.tag, cwd: cwd || term.cwd,
        output: recentOutput(t.termId, SCROLLBACK_LINES), project: term.project, ...(resume ? { resume } : {}),
      }
    }
    case 'chat': {
      const s = useAgentChat.getState().sessions[t.sessionId]
      if (!s || !inWorkspace(s.cwd)) return null
      return {
        kind: 'chat',
        title: t.title,
        chat: { id: s.id, agent: s.agent, engine: s.engine, cwd: s.cwd, model: s.model, draft: s.draft, chat: trimChat(s.chat), ...(s.shortened ? { shortened: s.shortened } : {}) },
        ...(useEditor.getState().hidden.includes(t.id) ? { settled: true } : {}),
      }
    }
    case 'debug':
      return null // processes are not restored; only the selected configuration is
    case 'profile':
      return null // temporary profiles are deleted when Flint quits
    case 'http':
      return null // responses live in memory only
    case 'settings':
      return null // opened with ⌘, when needed
    case 'pr':
    case 'prdiff':
    case 'cilog':
      return null // pull requests and CI logs are fetched from GitHub when opened
    case 'merge':
      return null // conflicts are reopened from the Commit panel
    case 'contrib': {
      // Only kinds that ask for it (extension tab views): others may not exist next time.
      if (!tabKind(t.view)?.restore) return null
      const key = tabKeyOf(t)
      const size = JSON.stringify(t.data ?? null).length
      return key ? { kind: 'contrib', view: t.view, key, title: t.title, ...(size <= MAX_TAB_DATA ? { data: t.data } : {}) } : null
    }
  }
}

/** Re-opens what capture saved, after the tabs already open. roots: the folders actually attached. */
async function apply(root: string, snap: Snapshot, roots: string[]): Promise<void> {
  const inWorkspace = (path: string) => roots.some((r) => inside(path, r))
  // A session saved before workspaces has one selection, the project's own.
  const runConfigs = { ...(snap.runConfig ? { [root]: snap.runConfig } : {}), ...snap.runConfigs }
  restoreRunSelections(Object.fromEntries(Object.entries(runConfigs).filter(([r]) => roots.includes(r))))
  if (snap.breakpoints) {
    const others = Object.entries(useDebug.getState().breakpoints).filter(([path]) => !inWorkspace(path))
    const restored = Object.entries(parseBreakpoints(snap.breakpoints)).filter(([path]) => inWorkspace(path))
    setAllBreakpoints(Object.fromEntries([...others, ...restored]))
  }
  const editor = useEditor.getState()
  const scratchIds = snap.tabs.some((t) => t.kind === 'scratch')
    ? new Set(((await Scratch.List().catch(() => [])) ?? []).map((s) => s.id))
    : new Set<string>()
  const dirs = new Map<string, boolean>()
  await Promise.all(
    snap.tabs.flatMap((t) => (t.kind === 'terminal' && !isRemoteTermId(t.id ?? '') ? [SessionAPI.Exists(t.cwd).then((ok) => void dirs.set(t.cwd, ok))] : [])),
  )
  const live = snap.tabs.some((t) => t.kind === 'terminal') ? await liveTerminalIds() : new Set<string>()
  const machineIds = snap.tabs.some((t) => t.kind === 'terminal' && isRemoteTermId(t.id ?? '')) ? await configuredMachineIds() : new Set<string>()
  const claimed = new Set(useTerminal.getState().tabs.map((t) => t.id))

  const ids: (string | null)[] = []
  const settled: string[] = []
  for (const t of snap.tabs) {
    switch (t.kind) {
      case 'file':
        editor.addTab({
          id: fileTabId(t.path),
          kind: 'file',
          path: t.path,
          openedIn: root,
          title: basename(t.path),
          dirty: false,
          reveal: t.line ? { line: t.line, from: t.col ?? 0, to: t.col ?? 0, nonce: 0, quiet: true } : undefined,
        })
        ids.push(fileTabId(t.path))
        break
      case 'remote-file': {
        const uri = remoteUri(t)
        if (!uri) {
          ids.push(null)
          break
        }
        const id = remoteFileTabId(uri)
        editor.addTab({ id, kind: 'remote-file', machine: t.machine, folder: t.folder, path: t.path, title: addressName(t), dirty: false })
        ids.push(id)
        break
      }
      case 'scratch':
        if (!scratchIds.has(t.scratchId)) {
          ids.push(null)
          break
        }
        editor.addTab({ id: scratchTabId(t.scratchId), kind: 'scratch', scratchId: t.scratchId, scratchKind: t.scratchKind, title: t.title, dirty: false })
        ids.push(scratchTabId(t.scratchId))
        break
      case 'diff': {
        const { path, basePath, repoRoot, title, baseRev, rev, baseLabel, label } = t
        const id = baseRev || rev ? revisionDiffTabId(t) : diffTabId(path)
        editor.addTab({ id, kind: 'diff', path, basePath, repoRoot, title, baseRev, rev, baseLabel, label, dirty: false })
        ids.push(id)
        break
      }
      case 'history':
        editor.addTab({ id: historyTabId(t.path), kind: 'history', path: t.path, title: `History: ${basename(t.path)}`, dirty: false })
        ids.push(historyTabId(t.path))
        break
      case 'terminal': {
        const project = t.project && roots.includes(t.project) ? t.project : root
        // A terminal on a machine never respawns, and never as a local shell: it re-attaches to the
        // session the machine kept (the tab says so when it is gone) or opens ended.
        const remote = restoreRemoteTab(t.id, machineIds)
        if (remote) {
          claimed.add(t.id!)
          const id = useTerminal.getState().create('', {
            title: t.pinned ? t.title : undefined, background: true, project, attachId: t.id,
            ...(remote.mode === 'ended' ? { endedWith: `${t.output ? `${t.output}\n── restored ──\n` : ''}${remote.reason}` } : {}),
          })
          ids.push(terminalTabId(id))
          break
        }
        if (restoreMode(t.id, live, claimed) === 'attach') {
          // Still running in the background host: shown as it is, nothing typed into it.
          claimed.add(t.id!)
          const id = useTerminal.getState().create(t.cwd, {
            title: t.pinned ? t.title : undefined, background: true, project, env: t.env, tag: t.tag, attachId: t.id,
          })
          ids.push(terminalTabId(id))
          break
        }
        const cwd = dirs.get(t.cwd) ? t.cwd : project
        // The agent's conversation belongs to the folder it ran in: elsewhere it would resume another one.
        const input = cwd === t.cwd ? resumeCommand(t.resume) : ''
        const id = useTerminal.getState().create(cwd, {
          title: t.pinned ? t.title : undefined, restored: t.output || undefined, background: true, project, env: t.env, tag: t.tag, input: input || undefined,
        })
        ids.push(terminalTabId(id))
        break
      }
      case 'chat':
        useAgentChat.getState().restore(t.chat)
        ids.push(chatTabId(t.chat.id))
        if (t.settled) settled.push(chatTabId(t.chat.id))
        break
      case 'contrib': {
        // Shown as soon as its extension's tab kind is contributed (after the extensions load).
        const id = webviewTabId(t.view, t.key)
        editor.addTab({ id, kind: 'contrib', view: t.view, title: t.title, data: t.data ?? null, dirty: false })
        ids.push(id)
        break
      }
    }
  }
  const active = ids[snap.active]
  if (active && useEditor.getState().tabs.some((t) => t.id === active)) useEditor.getState().setActive(active)
  // After the active tab is chosen: a settled tab is never the one shown (hideTab refuses when it would be the last drawn).
  for (const id of settled) if (id !== active) useEditor.getState().hideTab(id)
}

let restoring = false
let timer: ReturnType<typeof setTimeout> | undefined
let firstPending = 0
let currentRoot: string | null = null
let restored: Promise<void> | null = null
const save = sessionSaver({
  send: (root, json) => SessionAPI.Save(root, json),
  report: (text, log) => {
    showToast(text, 'error')
    if (log) Diagnostics.LogFrontend('session', text, '').catch(() => {})
  },
  limit: SESSION_LIMIT,
  describe: errorMessage,
})

/** Saves root's session now (pending autosaves are folded in). */
export async function saveSession(root = currentRoot): Promise<void> {
  clearTimeout(timer)
  timer = undefined
  firstPending = 0
  if (root === null || restoring) return
  await save(root, () => capture(root))
}

/**
 * Opens root's saved session; autosave then follows root. Folders that were
 * attached are handed to attach first (it returns those it could attach), so their
 * tabs come back too. Calls for the root already restored share that restore (init
 * runs twice under StrictMode).
 */
export function restoreSession(root: string, attach?: (roots: string[]) => Promise<string[]>): Promise<void> {
  if (currentRoot === root && restored) return restored
  currentRoot = root
  restored = (async () => {
    restoring = true
    try {
      const snap = parseSnapshot(await SessionAPI.Load(root))
      if (!snap) return
      const attached = snap.roots?.length && attach ? await attach(snap.roots) : []
      workspaceRoots = root ? [root, ...attached] : []
      await apply(root, snap, workspaceRoots)
    } catch (err) {
      showToast(`Could not restore open tabs: ${errorMessage(err)}`, 'error')
    } finally {
      restoring = false
    }
    // After the tabs claimed theirs: what the host still runs without a tab.
    void noteUnclaimedTerminals()
  })()
  return restored
}

/** Debounced save, at most SAVE_MAX_WAIT_MS behind while agents stream. */
function scheduleSave(): void {
  if (restoring || currentRoot === null) return
  const now = Date.now()
  firstPending ||= now
  clearTimeout(timer)
  const wait = Math.max(0, Math.min(SAVE_DELAY_MS, firstPending + SAVE_MAX_WAIT_MS - now))
  timer = setTimeout(() => void saveSession(), wait)
}

let subscribed = false
export function subscribeSessionAutosave(): void {
  if (subscribed) return
  subscribed = true
  useEditor.subscribe((s, prev) => {
    if (s.tabs !== prev.tabs || s.activeId !== prev.activeId || s.hidden !== prev.hidden) scheduleSave()
  })
  useTerminal.subscribe((s, prev) => {
    if (s.tabs !== prev.tabs) scheduleSave()
  })
  useAgentChat.subscribe((s, prev) => {
    if (chatsNeedSave(prev.sessions, s.sessions)) scheduleSave()
  })
  useDebug.subscribe((s, prev) => {
    if (s.breakpoints !== prev.breakpoints) scheduleSave()
  })
  useRun.subscribe((s, prev) => {
    if (s.selected !== prev.selected) scheduleSave()
  })
  // Cursor moves and terminal output don't touch the stores; catch them when the
  // window loses focus.
  window.addEventListener('blur', () => scheduleSave())
}
