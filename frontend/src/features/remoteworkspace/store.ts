import * as RemoteWorkspaceAPI from '../../../bindings/flint/remoteworkspaceapi'
import { createStore } from '../../lib/store'
import { EventsOn } from '../../wails/runtime'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { useSettings } from '../../store/settings'
import {
  REMOTE_WORKSPACE_VIEW,
  remoteTabKey,
  workspaceTitle,
  machinesWithTabs,
  machinesWithoutTabs,
  type Changed,
  type RemoteFolder,
  type WorkspaceStatus,
} from '../../lib/remoteWorkspace'

// Remote workspaces: a folder on a machine of Settings ▸ Machines, whose
// workflow runs, agent tasks and chats run in the Flint daemon there. Go owns
// the connection (ssh, the protocol, trust and approval); this store keeps what
// the tab shows of it: machine:workspace events, what the machine listed when
// it was opened, and the remote:changed events that tell a tab what to read.
// Nothing here connects on its own: a restored tab says "Not connected" until
// the user presses Connect.

export { RemoteWorkspaceAPI }

interface RemoteState {
  statuses: Record<string, WorkspaceStatus>
  /** The folders each machine's daemon served when it was opened, with the machine's version. */
  folders: Record<string, RemoteFolder[]>
  versions: Record<string, string>
}

export const useRemote = createStore<RemoteState>(() => ({ statuses: {}, folders: {}, versions: {} }))

type Listener = (machine: string, c: Changed) => void
const listeners = new Set<Listener>()

/** Calls fn for every remote:changed of any machine; returns the unsubscribe. */
export function onRemoteChanged(fn: Listener): () => void {
  listeners.add(fn)
  return () => void listeners.delete(fn)
}

/** Listens for link changes and changes of the machines' daemons. */
export function subscribeRemoteEvents(): () => void {
  const offStatus = EventsOn('machine:workspace', (st: WorkspaceStatus) =>
    useRemote.setState((s) => ({ statuses: { ...s.statuses, [st.id]: st } })),
  )
  const offChanged = EventsOn('remote:changed', (c: Changed & { machine: string }) => {
    for (const fn of listeners) fn(c.machine, c)
  })
  // The link reconnects only while a tab of the machine is open: closing the last one ends it.
  let open = machinesWithTabs(useEditor.getState().tabs)
  const offTabs = useEditor.subscribe((s) => {
    const now = machinesWithTabs(s.tabs)
    const gone = machinesWithoutTabs(open, now)
    open = now
    for (const m of gone) void RemoteWorkspaceAPI.Disconnect(m).catch(() => undefined)
  })
  return () => {
    offStatus()
    offChanged()
    offTabs()
  }
}

/** Opens (or shows) the tab that picks a machine and a folder. */
export function openRemoteWorkspacePicker(): void {
  useEditor.getState().openContributed(REMOTE_WORKSPACE_VIEW, remoteTabKey('', ''), workspaceTitle('', ''), { machine: '', folder: '' })
}

/** The name the user gave a machine, or its id. */
export function machineName(id: string): string {
  const m = useSettings.getState().settings.machines.find((x) => x.id === id)
  return m?.name || id
}

/**
 * Connects to the machine's daemon (Go asks first, in a native dialog, with the
 * exact ssh command) and remembers its folders. A failure is shown by the
 * link's status; the error text is returned for the caller to show.
 */
export async function connectMachine(machine: string): Promise<string> {
  try {
    const info = await RemoteWorkspaceAPI.Open(machine)
    useRemote.setState((s) => ({
      statuses: { ...s.statuses, [machine]: info.status as WorkspaceStatus },
      folders: { ...s.folders, [machine]: (info.folders ?? []) as RemoteFolder[] },
      versions: { ...s.versions, [machine]: info.version },
    }))
    return ''
  } catch (err) {
    void refreshStatus(machine)
    return errorMessage(err)
  }
}

/** Reads the link's state (a tab that was restored, or opened before the events). */
export async function refreshStatus(machine: string): Promise<void> {
  try {
    const info = await RemoteWorkspaceAPI.Info(machine)
    useRemote.setState((s) => ({
      statuses: { ...s.statuses, [machine]: info.status as WorkspaceStatus },
      folders: info.folders?.length ? { ...s.folders, [machine]: info.folders as RemoteFolder[] } : s.folders,
    }))
  } catch {
    // The tab then shows "Not connected".
  }
}

/** Opens the workspace tab of a folder. */
export function openRemoteFolder(machine: string, folder: string): void {
  useEditor.getState().openContributed(REMOTE_WORKSPACE_VIEW, remoteTabKey(machine, folder), workspaceTitle(machineName(machine), folder), { machine, folder })
}

/** Ends the link (the daemon keeps running on the machine). */
export async function disconnectMachine(machine: string): Promise<void> {
  try {
    await RemoteWorkspaceAPI.Disconnect(machine)
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}

/** "Open Remote Workspace…" on a machine's row: connect, then show its folders. */
export function openMachineWorkspace(machine: string): void {
  void connectMachine(machine).then((err) => {
    if (err) showToast(err, 'error')
    openRemoteFolder(machine, '')
  })
}
