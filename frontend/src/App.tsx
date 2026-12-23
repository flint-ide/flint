import { Suspense, useEffect, useRef, type ReactNode, type RefObject } from 'react'
import { lazyPreload, preloadInBackground } from './lib/lazyPreload'
import { EventsOn } from './wails/runtime'
import { useWorkspace } from './store/workspace'
import { useEditor } from './store/editor'
import { useScratch } from './store/scratch'
import { subscribeTerminalEvents, toggleTerminal, useTerminal } from './store/terminal'
import { subscribeSearchEvents } from './store/search'
import { subscribeFsEvents } from './store/fsEvents'
import { subscribeQuit } from './store/quit'
import { subscribeSessionAutosave } from './store/session'
import { subscribeGitEvents } from './store/git'
import { subscribeLspEvents } from './store/lsp'
import { subscribeLspEdits } from './store/lspEdits'
import { subscribeAgentChatEvents } from './store/agentChat'
import { subscribeUsageEvents } from './store/usage'
import { subscribeSince } from './store/since'
import { subscribeStuck } from './store/stuck'
import { subscribeTaskQueue } from './store/agentTasks'
import { subscribeRunEvents, useRun } from './store/run'
import { subscribeHttpEvents } from './store/httpClient'
import { subscribeDebugEvents, useDebug } from './store/debug'
import { subscribeAutoSave, subscribeSettingsFile } from './store/settings'
import { subscribeScratchAutosave } from './store/scratch'
import { subscribeEditorContext } from './store/editorContext'
import { subscribeTrail, useTrailPopup } from './store/trail'
import { activeRoot } from './store/activeRoot'
import { openDropped, openInitialFiles } from './store/drop'
import { dropOnChat } from './store/chatImages'
import { refreshTrust, useTrust } from './store/trust'
import { TrustBanner } from './components/layout/TrustBanner'
import { copyDiagnostics, reportIssue, showLogs } from './store/diagnostics'
import { subscribeAlerts } from './store/alerts'
import { subscribeAgents } from './store/agents'
import { openToolCheck, openToolCheckOnFirstRun, useToolCheck } from './store/toolCheck'
import { refreshBackgroundTerminals, useBackgroundTerminals } from './store/backgroundTerminals'
import { subscribeMachineEvents, useMachines } from './store/machines'
import { useVSCodeImport } from './store/vscodeImport'
import { usePrompts } from './store/prompts'
import { useAgentDefs } from './store/agentDefs'
import type { FilesDropped } from './lib/drop'
import { CallPathModal } from './components/lsp/CallPathModal'
import { CallsModal } from './components/lsp/CallsModal'
import { UsagesModal } from './components/lsp/UsagesModal'
import { SymbolsModal } from './components/lsp/SymbolsModal'
import { TrailModal } from './components/editor/TrailModal'
import { showToast } from './store/dialog'
import { errorMessage } from './api/backend'
import { handleGlobalKey, setCommandErrorHandler } from './lib/commands'
import { registerAppCommands } from './commands/appCommands'
import { ActivityBar } from './components/layout/ActivityBar'
import { Splitter } from './components/layout/Splitter'
import { Overlays } from './components/layout/Overlays'
import { ErrorBoundary } from './components/layout/ErrorBoundary'
import { StatusBar } from './components/layout/StatusBar'
import { TitleBar } from './components/layout/TitleBar'
import { EditorArea } from './components/editor/EditorArea'
import { RunPanel } from './components/run/RunPanel'
import { usePanels } from './panels'
import { activateFeatures } from './features/install'
import { resolvePanel } from './panels/registry'
import { usePersistentNumber } from './lib/usePersistentNumber'

const ACTIVITY_BAR = 44

const RecentProjects = lazyPreload(() => import('./components/RecentProjects').then((m) => ({ default: m.RecentProjects })))
const QuickOpen = lazyPreload(() => import('./components/QuickOpen').then((m) => ({ default: m.QuickOpen })), { early: true })
const RunConfigDialog = lazyPreload(() => import('./components/run/RunConfigDialog').then((m) => ({ default: m.RunConfigDialog })))
const CommandPalette = lazyPreload(() => import('./components/CommandPalette').then((m) => ({ default: m.CommandPalette })), { early: true })
const ToolCheck = lazyPreload(() => import('./components/layout/ToolCheck').then((m) => ({ default: m.ToolCheck })))
const BackgroundTerminals = lazyPreload(() => import('./components/layout/BackgroundTerminals').then((m) => ({ default: m.BackgroundTerminals })))
const MachinePicker = lazyPreload(() => import('./components/layout/MachinePicker').then((m) => ({ default: m.MachinePicker })))
const AgentDefDialog = lazyPreload(() => import('./components/agent/AgentDefDialog').then((m) => ({ default: m.AgentDefDialog })))
const BreakpointDialog = lazyPreload(() => import('./components/debug/BreakpointDialog').then((m) => ({ default: m.BreakpointDialog })))
const PromptDialog = lazyPreload(() => import('./components/agent/PromptDialog').then((m) => ({ default: m.PromptDialog })))
const ImportVSCodeDialog = lazyPreload(() => import('./components/settings/ImportVSCodeDialog').then((m) => ({ default: m.ImportVSCodeDialog })))

export default function App() {
  const sidebar = useWorkspace((s) => s.sidebar)
  // An unknown id (a panel that was removed or renamed) shows the Files panel.
  const panel = resolvePanel(usePanels(), sidebar)
  const focusToken = useWorkspace((s) => (panel ? (s.panelFocus[panel.id] ?? 0) : 0))
  const sidebarVisible = useWorkspace((s) => s.sidebarVisible)
  const quickOpen = useWorkspace((s) => s.quickOpen)
  const recentOpen = useWorkspace((s) => s.recentOpen)
  const paletteOpen = useWorkspace((s) => s.paletteOpen)
  const toolCheckOpen = useToolCheck((s) => s.open)
  const backgroundTerminalsOpen = useBackgroundTerminals((s) => s.open)
  const machinePickerOpen = useMachines((s) => s.pickerOpen)
  const importOpen = useVSCodeImport((s) => s.open)
  const promptDialog = usePrompts((s) => s.dialog)
  const agentDefDialog = useAgentDefs((s) => s.dialog)
  const trailOpen = useTrailPopup((s) => s.open)
  const root = useWorkspace((s) => s.root)
  const error = useWorkspace((s) => s.error)
  const editingRun = useRun((s) => s.editing)
  const editingBreakpoint = useDebug((s) => s.editing)
  const ready = useWorkspace((s) => s.ready)
  const workbench = useRef<HTMLDivElement>(null)

  useEffect(() => {
    subscribeSearchEvents()
    subscribeTerminalEvents()
    subscribeMachineEvents()
    subscribeFsEvents()
    subscribeQuit()
    subscribeGitEvents()
    subscribeLspEvents()
    subscribeLspEdits()
    subscribeAgentChatEvents()
    subscribeUsageEvents()
    subscribeStuck()
    subscribeSince()
    subscribeTaskQueue()
    subscribeRunEvents()
    subscribeHttpEvents()
    subscribeDebugEvents()
    subscribeSessionAutosave()
    subscribeAutoSave()
    subscribeSettingsFile()
    subscribeScratchAutosave()
    subscribeAlerts()
    subscribeAgents()
    subscribeEditorContext()
    subscribeTrail()
    // Native File menu: Open Folder… / Open Recent ▸ <folder>.
    EventsOn('menu:open-recent', () => useWorkspace.getState().setRecentOpen(true))
    EventsOn('menu:open-folder', (path: string) => void useWorkspace.getState().openFolder(path))
    EventsOn('menu:add-project', () => void useWorkspace.getState().pickRoot())
    EventsOn('menu:settings', () => useEditor.getState().openSettings()) // app menu ▸ Settings… (⌘,)
    EventsOn('menu:report-issue', () => void reportIssue())
    EventsOn('menu:copy-diagnostics', () => void copyDiagnostics())
    EventsOn('menu:show-logs', showLogs)
    EventsOn('menu:check-tools', openToolCheck)
    EventsOn('files:dropped', (e: FilesDropped) => void (e.chat ? dropOnChat(e.chat, e.paths ?? []) : openDropped(e.paths)))
    void useScratch.getState().load()
    void useWorkspace.getState().init().then(openInitialFiles)
    void openToolCheckOnFirstRun()
    void refreshBackgroundTerminals()
    // Panels, dialogs and views load on first use; fetch them once startup settled
    // so that first use is instant too.
    preloadInBackground()
  }, [])

  useEffect(() => {
    if (!error) return
    showToast(error, 'error')
    useWorkspace.getState().clearError()
  }, [error])

  const roots = useWorkspace((s) => s.roots)
  useEffect(() => void refreshTrust(roots), [roots])
  const rootTrusted = useTrust((s) => (root ? s.trusted[root] : undefined))

  // AI-first: a shell in the project is the first tab once the folder is known —
  // only in a trusted folder: a shell prompt runs git and version-manager hooks
  // that a hostile repository could abuse (Restricted Mode).
  useEffect(() => {
    if (ready && rootTrusted === true && !useEditor.getState().tabs.some((t) => t.kind === 'terminal')) {
      useTerminal.getState().create(root ?? '')
    }
  }, [ready, root, rootTrusted])

  useGlobalShortcuts()

  return (
    <div className="app">
      <TitleBar />
      <div className="workbench" ref={workbench}>
        <ActivityBar />
        {sidebarVisible && (
          <ResizableSidebar workbench={workbench}>
            <ErrorBoundary label="Sidebar">
            {panel && (
              // key: switching panels unmounts the previous one, as separate elements did.
              <Suspense key={panel.id} fallback={null}>
                <panel.component focusToken={focusToken} />
              </Suspense>
            )}
            </ErrorBoundary>
          </ResizableSidebar>
        )}
        {/* Files, terminals and agent chats share one tab area. */}
        <main className="main">
          <TrustBanner />
          <EditorArea />
          <RunPanel />
        </main>
      </div>
      <StatusBar />
      {quickOpen && (
        <Suspense fallback={null}>
          <QuickOpen />
        </Suspense>
      )}
      {recentOpen && (
        <Suspense fallback={null}>
          <RecentProjects />
        </Suspense>
      )}
      {editingRun && (
        <Suspense fallback={null}>
          <RunConfigDialog key={editingRun.replaces ?? editingRun.config.id} editing={editingRun} />
        </Suspense>
      )}
      {editingBreakpoint && (
        <Suspense fallback={null}>
          <BreakpointDialog key={`${editingBreakpoint.path}:${editingBreakpoint.line}`} at={editingBreakpoint} />
        </Suspense>
      )}
      {paletteOpen && (
        <Suspense fallback={null}>
          <CommandPalette />
        </Suspense>
      )}
      {promptDialog && (
        <Suspense fallback={null}>
          <PromptDialog />
        </Suspense>
      )}
      {agentDefDialog && (
        <Suspense fallback={null}>
          <AgentDefDialog />
        </Suspense>
      )}
      {toolCheckOpen && (
        <Suspense fallback={null}>
          <ToolCheck />
        </Suspense>
      )}
      {backgroundTerminalsOpen && (
        <Suspense fallback={null}>
          <BackgroundTerminals />
        </Suspense>
      )}
      {machinePickerOpen && (
        <Suspense fallback={null}>
          <MachinePicker />
        </Suspense>
      )}
      {importOpen && (
        <Suspense fallback={null}>
          <ImportVSCodeDialog />
        </Suspense>
      )}
      <UsagesModal />
      <CallsModal />
      <CallPathModal />
      <SymbolsModal />
      {trailOpen && <TrailModal />}
      <Overlays />
    </div>
  )
}

/**
 * Registers the app's commands, then the feature modules' (features/install.ts),
 * and runs their shortcuts from one capturing keydown listener, so they fire
 * before editors and terminals see the keys (see lib/commands.ts).
 */
/**
 * The sidebar and its splitter. The width lives here: a drag re-renders only this
 * frame, while the panel (children, made by App) and the rest of the shell stay put.
 */
function ResizableSidebar({ workbench, children }: { workbench: RefObject<HTMLDivElement | null>; children: ReactNode }) {
  const [width, setWidth] = usePersistentNumber('flint.sidebarWidth', 280)
  const onResize = (ratio: number) => {
    const total = workbench.current?.getBoundingClientRect().width ?? 1200
    setWidth(Math.min(600, Math.max(180, ratio * total - ACTIVITY_BAR)))
  }
  return (
    <>
      <aside className="sidebar" style={{ width }}>
        {children}
      </aside>
      <Splitter direction="horizontal" onResize={onResize} />
    </>
  )
}

function useGlobalShortcuts() {
  useEffect(() => {
    setCommandErrorHandler((err) => showToast(errorMessage(err), 'error'))
    const unregister = registerAppCommands()
    const deactivate = activateFeatures()
    const onKey = (e: KeyboardEvent) => void handleGlobalKey(e)
    window.addEventListener('keydown', onKey, true)
    return () => {
      window.removeEventListener('keydown', onKey, true)
      deactivate()
      unregister()
    }
  }, [])
}
