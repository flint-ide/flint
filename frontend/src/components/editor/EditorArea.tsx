import { Suspense, memo, useLayoutEffect, type MouseEvent } from 'react'
import { Alert, Badge, EditorTabs, IconButton, Spinner } from '@flint-ide/ui'
import { Plus } from '@flint-ide/ui/icons'
import { lazyPreload } from '../../lib/lazyPreload'
import { useEditor, type ContributedTab, type FileTab, type RemoteFileTab, type Tab } from '../../store/editor'
import { useContributions } from '../../lib/contributions'
import { Icon } from '../ui/Icon'
import { usePreview } from '../../store/preview'
import { isImage } from '../../lib/previewFiles'
import { confirmAction, useDialog } from '../../store/dialog'
import { useTerminal } from '../../store/terminal'
import { requestNewEntry } from '../../store/fileOps'
import { useAgentChat } from '../../store/agentChat'
import { settleChat } from '../../store/agents'
import { chatState, terminalBadge } from '../../lib/agentList'
import { openContextMenu } from '../../store/contextMenu'
import { createScratchFile, openScratchFilePicker, useScratch } from '../../store/scratch'
import { isFeatureActive } from '../../lib/activeFeatures'
import { isDebugging, stopDebug, useDebug } from '../../store/debug'
import { closeProfile } from '../../store/profile'
import { useHttpClient } from '../../store/httpClient'
import { dropDetails } from '../../store/pullRequests'
import { useWorkspace } from '../../store/workspace'
import { activeRoot } from '../../store/activeRoot'
import { labelOf, rootLabels } from '../../lib/workspaceRoots'
import { Welcome } from '../layout/Welcome'
import { ErrorBoundary } from '../layout/ErrorBoundary'
import { FileIcon, TabKindIcon } from '../icons/FileIcon'
import { Dropdown, type DropdownItem } from '../ui/Dropdown'
import { formatKeys } from '../../lib/commands'
import { machineBadge, machineLabel, tabBanner } from '../../lib/machines'
import { newTerminalOnMachine, useMachines } from '../../store/machines'
import { useSettings } from '../../store/settings'
import { useChangeMap } from '../../store/git'
import { KIND_LABEL } from '../../lib/changeStatus'
import { dirname } from '../../lib/paths'

// CodeMirror, the SQL console and the agent chat load on first use, keeping startup
// to the layout plus the terminal.
const FileView = lazyPreload(() => import('./FileView').then((m) => ({ default: m.FileView })), { early: true })
const RemoteFileView = lazyPreload(() => import('./RemoteFileView').then((m) => ({ default: m.RemoteFileView })))
const ImageView = lazyPreload(() => import('../preview/ImageView').then((m) => ({ default: m.ImageView })))
const ScratchView = lazyPreload(() => import('./ScratchView').then((m) => ({ default: m.ScratchView })))
const DiffView = lazyPreload(() => import('./DiffView').then((m) => ({ default: m.DiffView })))
const MergeView = lazyPreload(() => import('./MergeView').then((m) => ({ default: m.MergeView })))
const HistoryView = lazyPreload(() => import('./HistoryView').then((m) => ({ default: m.HistoryView })))
const AgentChat = lazyPreload(() => import('../agent/AgentChat').then((m) => ({ default: m.AgentChat })))
const DebugView = lazyPreload(() => import('../debug/DebugView').then((m) => ({ default: m.DebugView })))
const ProfileView = lazyPreload(() => import('../profile/ProfileView').then((m) => ({ default: m.ProfileView })))
const SettingsView = lazyPreload(() => import('../settings/SettingsView').then((m) => ({ default: m.SettingsView })))
const HttpResponseView = lazyPreload(() => import('../http/HttpResponseView').then((m) => ({ default: m.HttpResponseView })))
const PullRequestView = lazyPreload(() => import('../github/PullRequestView').then((m) => ({ default: m.PullRequestView })))
const PullRequestDiffView = lazyPreload(() => import('../github/PullRequestDiffView').then((m) => ({ default: m.PullRequestDiffView })))
const CILogView = lazyPreload(() => import('../github/CILogView').then((m) => ({ default: m.CILogView })))
// xterm.js is the biggest dependency; output that arrives first waits in store/terminal.
const TerminalView = lazyPreload(() => import('../terminal/TerminalView').then((m) => ({ default: m.TerminalView })))

/** Closes a tab, returning false when the user cancels or another confirmation is open. */
export async function requestCloseTab(tab: Tab): Promise<boolean> {
  if (useDialog.getState().confirm) return false
  switch (tab.kind) {
    case 'file':
    case 'remote-file':
    case 'merge':
      // Scratchpads autosave, so only file and merge tabs can lose unsaved edits.
      if (tab.dirty && !(await confirmAction(`Discard unsaved changes in ${tab.title}?`, 'Discard'))) return false
      break
    case 'terminal': {
      const term = useTerminal.getState().tabs.find((t) => t.id === tab.termId)
      if (term && term.exitCode === null && !(await confirmAction(`Close ${tab.title}? Programs running in it (e.g. an agent) are stopped.`, 'Close'))) {
        return false
      }
      useTerminal.getState().close(tab.termId) // also removes the editor tab
      return true
    }
    case 'chat':
      if (useAgentChat.getState().sessions[tab.sessionId]?.chat.busy && !(await confirmAction('The agent is still working. Stop it and close the chat?', 'Stop'))) {
        return false
      }
      void useAgentChat.getState().stop(tab.sessionId) // also removes the editor tab
      return true
    case 'debug':
      if (isDebugging() && !(await confirmAction('The debugged program is still running. Stop it and close the tab?', 'Stop'))) return false
      void stopDebug()
      useEditor.getState().closeTab(tab.id)
      return true
    case 'profile':
      closeProfile(tab.profileId) // also removes the editor tab and the temporary files
      return true
    case 'pr':
    case 'prdiff':
      useEditor.getState().closeTab(tab.id)
      dropDetails(tab.root, tab.number) // kept while another tab of the pull request is open
      return true
  }
  useEditor.getState().closeTab(tab.id)
  return true
}

async function closeTabs(tabs: readonly Tab[]): Promise<void> {
  // Look up each tab again after any previous confirmation.
  for (const { id } of tabs) {
    const tab = useEditor.getState().tabs.find((t) => t.id === id)
    if (tab && !(await requestCloseTab(tab))) break
  }
}

function openTabMenu(e: MouseEvent, id: string, tabs: readonly Tab[]): void {
  const index = tabs.findIndex((tab) => tab.id === id)
  if (index === -1) return
  e.preventDefault()
  const tab = tabs[index]
  const close = (label: string, targets: readonly Tab[]): DropdownItem => ({
    label, disabled: targets.length === 0, onSelect: () => void closeTabs(targets),
  })
  const items = [
    close('Close', [tab]),
    close('Close Others', tabs.filter((t) => t.id !== id)),
    close('Close Tabs to the Left', tabs.slice(0, index)),
    close('Close Tabs to the Right', tabs.slice(index + 1)),
    close('Close All Tabs', tabs),
  ]
  if (tab.kind === 'chat') items.push(
    { type: 'separator' },
    { key: 'settle', label: 'Hide Until Agent Needs Me', onSelect: () => settleChat(tab.sessionId) },
  )
  openContextMenu(e.clientX, e.clientY, items)
}

/** The tab strip's close (button or middle click) for the tab with this id. */
function closeById(id: string): void {
  const tab = useEditor.getState().tabs.find((t) => t.id === id)
  if (tab) void requestCloseTab(tab)
}

/** Ids of the terminals whose program exited, one per line. */
function exitedTerminals(tabs: readonly { id: string; exitCode?: number | null }[]): string {
  return tabs.filter((t) => t.exitCode != null).map((t) => t.id).join('\n')
}

export function EditorArea() {
  const tabs = useEditor((s) => s.tabs)
  const activeId = useEditor((s) => s.activeId)
  const hidden = useEditor((s) => s.hidden)
  const changes = useChangeMap()
  const setActive = useEditor((s) => s.setActive)
  // Only which terminals exited (a string, so retitles and cwd changes don't re-render the tabs).
  const exited = useTerminal((s) => exitedTerminals(s.tabs))
  // Busy flags and chat transcripts are selected per tab below: streamed agent tokens
  // and run output must not re-render the whole editor area.
  const debugActive = useDebug((s) => s.session?.status === 'running' || s.session?.status === 'starting')

  // WebKit (the macOS webview) keeps focus on an element that becomes hidden, so a
  // hidden editor would keep receiving keystrokes typed "into the terminal". Drop
  // focus from inactive tabs on every switch; the active tab focuses itself.
  useLayoutEffect(() => {
    const focused = document.activeElement
    if (focused instanceof HTMLElement) {
      const panel = focused.closest<HTMLElement>('.tab-panel')
      if (panel && panel.dataset.tabId !== activeId) focused.blur()
    }
  }, [activeId])

  if (tabs.length === 0) return <Welcome />

  const visibleTabs = tabs.filter((t) => !hidden.includes(t.id))
  return (
    <div className="editor-area">
      <div className="tab-strip">
        <EditorTabs
          tabs={visibleTabs.map((tab) => ({
            id: tab.id,
            title: tab.title,
            icon: <TabIcon tab={tab} debugActive={debugActive} />,
            dirty: tab.dirty,
            tip: tab.kind === 'file' ? (changes.has(tab.path) ? `${tab.path}\n${KIND_LABEL[changes.get(tab.path)!]}` : tab.path) : tab.kind === 'remote-file' ? remoteTip(tab) : tab.title,
            titleClassName: tab.kind === 'file' && changes.has(tab.path) ? `change-${changes.get(tab.path)}` : undefined,
            extra: <TabBadges tab={tab} />,
            className: tab.kind === 'terminal' && exited.split('\n').includes(tab.termId) ? 'exited' : undefined,
          }))}
          active={activeId ?? ''}
          onSelect={setActive}
          onClose={closeById}
          onContextMenu={(id, e) => openTabMenu(e, id, visibleTabs)}
        />
        <NewTabMenu />
      </div>
      <div className="tab-panels">
        {/* All tabs stay mounted so shells, agents, undo history and scroll survive tab switches. */}
        {tabs.map((tab) => <TabPanel key={tab.id} tab={tab} active={tab.id === activeId} />)}
      </div>
    </div>
  )
}

// memo: a tab's body re-renders only when its tab or visibility changes (or the
// store slice it selects itself), not when the tab bar does.
const TabPanel = memo(function TabPanel({ tab, active }: { tab: Tab; active: boolean }) {
  return (
    <div className="tab-panel" data-tab-id={tab.id} hidden={!active}>
      <ErrorBoundary label={tab.title}>
        <Suspense fallback={null}>
          {tab.kind === 'file' && <FileOrImage tab={tab} active={active} />}
          {tab.kind === 'remote-file' && <RemoteFileView tab={tab} active={active} />}
          {tab.kind === 'scratch' && <ScratchView tab={tab} active={active} />}
          {tab.kind === 'diff' && <DiffView tab={tab} />}
          {tab.kind === 'merge' && <MergeView tab={tab} active={active} />}
          {tab.kind === 'history' && <HistoryView tab={tab} active={active} />}
          {tab.kind === 'terminal' && <TerminalTabView termId={tab.termId} active={active} />}
          {tab.kind === 'chat' && <ChatTabView sessionId={tab.sessionId} active={active} />}
          {tab.kind === 'debug' && <DebugView />}
          {tab.kind === 'profile' && <ProfileView profileId={tab.profileId} />}
          {tab.kind === 'http' && <HttpResponseView tab={tab} active={active} />}
          {tab.kind === 'settings' && <SettingsView active={active} page={tab.page} />}
          {tab.kind === 'pr' && <PullRequestView tab={tab} active={active} />}
          {tab.kind === 'prdiff' && <PullRequestDiffView tab={tab} active={active} />}
          {tab.kind === 'cilog' && <CILogView tab={tab} />}
          {tab.kind === 'contrib' && <ContributedTabView tab={tab} active={active} />}
        </Suspense>
      </ErrorBoundary>
    </div>
  )
})

/** Images open in the image view (an SVG can switch to its source); everything else in the editor. */
function FileOrImage({ tab, active }: { tab: FileTab; active: boolean }) {
  const source = usePreview((s) => !!s.svgSource[tab.path])
  if (isImage(tab.path) && !source) return <ImageView path={tab.path} active={active} />
  return <FileView tab={tab} active={active} />
}

function TerminalTabView({ termId, active }: { termId: string; active: boolean }) {
  const tab = useTerminal((s) => s.tabs.find((t) => t.id === termId))
  const status = useMachines((s) => s.statuses.find((x) => x.id === tab?.machine))
  if (!tab) return null
  const banner = tab.machine ? tabBanner(status) : null
  return (
    <>
      {banner && (
        <Alert
          variant={banner.tone === 'error' ? 'negative' : 'plain'}
          size="small"
          icon={banner.tone === 'error' ? undefined : <Spinner />}
          className="terminal-banner"
          role="status"
        >
          {banner.text}
        </Alert>
      )}
      <TerminalView tab={tab} active={active} />
    </>
  )
}

/** A tab of a kind a feature contributed; its view may be gone (an extension that stopped). */
function ContributedTabView({ tab, active }: { tab: ContributedTab; active: boolean }) {
  const kind = useContributions((s) => s.tabKinds.find((k) => k.id === tab.view))
  if (!kind) return <p className="muted empty">{tab.title} is not available.</p>
  return <kind.component tab={tab} active={active} />
}

function ContributedTabIcon({ view }: { view: string }) {
  const icon = useContributions((s) => s.tabKinds.find((k) => k.id === view)?.icon)
  return icon ? <Icon name={icon} /> : null
}

function ChatTabView({ sessionId, active }: { sessionId: string; active: boolean }) {
  const session = useAgentChat((s) => s.sessions[sessionId])
  return session ? <AgentChat session={session} active={active} /> : null
}

function TabIcon({ tab, debugActive }: { tab: Tab; debugActive: boolean }) {
  switch (tab.kind) {
    case 'file':
    case 'remote-file':
      return <FileIcon name={tab.title} />
    case 'scratch':
      return <TabKindIcon kind={tab.scratchKind} />
    case 'chat':
      return <ChatTabIcon sessionId={tab.sessionId} />
    case 'debug':
      return <TabKindIcon kind="debug" busy={debugActive} />
    case 'http':
      return <HttpTabIcon path={tab.path} />
    case 'pr':
    case 'prdiff':
    case 'merge':
      return <TabKindIcon kind={tab.kind === 'pr' ? 'pr' : 'diff'} />
    case 'cilog':
      return <TabKindIcon kind="run" />
    case 'contrib':
      return <ContributedTabIcon view={tab.view} />
    default:
      return <TabKindIcon kind={tab.kind} busy={false} />
  }
}

/** After a tab's title: a terminal's machine and agent state, a chat waiting for approval. */
function TabBadges({ tab }: { tab: Tab }) {
  if (tab.kind === 'terminal') {
    return (
      <>
        <TerminalMachineBadge termId={tab.termId} />
        <TerminalAgentBadge termId={tab.termId} />
      </>
    )
  }
  if (tab.kind === 'remote-file') return <RemoteMachineBadge machine={tab.machine} />
  return tab.kind === 'chat' ? <ChatWaitingBadge sessionId={tab.sessionId} /> : null
}

/** The machine a remote file is on, small, after its title. */
function RemoteMachineBadge({ machine }: { machine: string }) {
  const name = useSettings((s) => s.settings.machines.find((m) => m.id === machine)?.name || machine)
  return (
    <Badge size="sm" badgeStyle="border_grey" title={`On ${name}`}>
      {machineBadge(name)}
    </Badge>
  )
}

/** `<machine> ▸ <folder>/<path>`: the tooltip of a remote file tab. */
function remoteTip(tab: RemoteFileTab): string {
  const name = useSettings.getState().settings.machines.find((m) => m.id === tab.machine)?.name || tab.machine
  return `${name} ▸ ${tab.folder}/${tab.path}`
}

/** The machine a terminal runs on, small, before its agent badge; nothing for a local shell. */
function TerminalMachineBadge({ termId }: { termId: string }) {
  const name = useTerminal((s) => {
    const machine = s.tabs.find((t) => t.id === termId)?.machine
    return machine ? (useSettings.getState().settings.machines.find((m) => m.id === machine)?.name || machine) : ''
  })
  return name ? (
    <Badge size="sm" badgeStyle="border_grey" title={`Runs on ${name}`}>
      {machineBadge(name)}
    </Badge>
  ) : null
}

/** What an agent CLI in a terminal reported: working, waiting for you, done. */
function TerminalAgentBadge({ termId }: { termId: string }) {
  const badge = useTerminal((s) => terminalBadge(s.tabs.find((t) => t.id === termId)?.agentState))
  return badge ? <span className={`task-state ${badge.look}`} title={badge.hint}>{badge.label}</span> : null
}

/** "waiting" on a chat's tab while its agent waits for your approval, like a terminal agent's. */
function ChatWaitingBadge({ sessionId }: { sessionId: string }) {
  const waiting = useAgentChat((s) => {
    const session = s.sessions[sessionId]
    return !!session && chatState(session.chat, !!session.dormant) === 'waiting'
  })
  return waiting ? <span className="task-state waiting" title="The agent waits for your approval in this chat">waiting</span> : null
}

function ChatTabIcon({ sessionId }: { sessionId: string }) {
  const busy = useAgentChat((s) => !!s.sessions[sessionId]?.chat.busy)
  return <TabKindIcon kind="chat" busy={busy} />
}

function HttpTabIcon({ path }: { path: string }) {
  const sending = useHttpClient((s) => !!s.files[path]?.pending)
  return <TabKindIcon kind="http" busy={sending} />
}

/** Folder ＋ ▸ New File… creates in: the active file's folder, else the active tab's workspace folder. */
function newFileDir(): string {
  const { tabs, activeId } = useEditor.getState()
  const tab = tabs.find((t) => t.id === activeId)
  if (tab?.kind === 'file') return dirname(tab.path)
  return activeRoot()
}

/** "+" at the end of the tab bar: a new file or scratch, then terminals (agent chats live in the title bar). */
function NewTabMenu() {
  const roots = useWorkspace((s) => s.roots)
  const machines = useSettings((s) => s.settings.machines)
  const items = (): DropdownItem[] => {
    const here = activeRoot()
    const labels = rootLabels(roots)
    const terminal = (root: string, label: string, kbd?: string): DropdownItem => ({
      key: `t:${root}`,
      label,
      kbd,
      icon: <TabKindIcon kind="terminal" />,
      onSelect: () => void useTerminal.getState().create(root),
    })
    const scratch = (kind: 'text' | 'markdown' | 'sql', label: string, kbd?: string): DropdownItem => ({
      key: `s:${kind}`,
      label,
      kbd,
      icon: <TabKindIcon kind={kind} />,
      onSelect: () => void useScratch.getState().create(kind),
    })
    return [
      { key: 'file', label: 'New File…', icon: <FileIcon name="untitled" />, disabled: !roots.length, onSelect: () => requestNewEntry(newFileDir()) },
      { type: 'section', label: 'Scratch' },
      { key: 'http', label: 'HTTP Request', icon: <TabKindIcon kind="http" />, onSelect: () => void createScratchFile('http') },
      scratch('text', 'Text scratch'),
      scratch('markdown', 'Markdown note'),
      ...(isFeatureActive('database') ? [scratch('sql', 'SQL console', formatKeys('Mod+N'))] : []),
      { key: 'scratchFile', label: 'Scratch File…', hint: 'JSON, Go, YAML, …', icon: <FileIcon name="scratch" />, onSelect: openScratchFilePicker },
      { type: 'separator' },
      terminal(here, roots.length < 2 ? 'Terminal' : `Terminal in ${labelOf(roots, here)}`, formatKeys('Mod+Shift+T')),
      ...roots.flatMap((r, i) => (r === here ? [] : [terminal(r, `Terminal in ${labels[i]}`)])),
      ...machines.map((m): DropdownItem => ({
        key: `m:${m.id}`,
        label: `Terminal on ${machineLabel(m)}`,
        hint: m.target,
        icon: <TabKindIcon kind="terminal" />,
        onSelect: () => newTerminalOnMachine(m.id),
      })),
    ]
  }
  return (
    <span className="new-tab-wrap">
      <Dropdown
        align="end"
        items={items}
        trigger={(t) => (
          <IconButton {...t} size="sm" variant="ghost" aria-label="New file, scratch or terminal" title="New file, scratch or terminal">
            <Plus />
          </IconButton>
        )}
      />
    </span>
  )
}
