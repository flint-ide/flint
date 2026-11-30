// Remote workspaces (docs/design/remote-workspaces.md; Go: api_remote_workspace.go in the main
// package, internal/remote's DaemonLink): a folder on a machine of Settings ▸ Machines, opened as a tab whose
// workflow runs, agent tasks and agent chats run in the headless Flint there. The machine decides trust and
// approval; gates and permission questions are answered in this window's native dialog.
// Stage (c) (docs/design/remote-workspaces-code.md) adds the machine's language servers for remote files and debugging
// of its run configurations (remoteCode.ts, RemoteRun.tsx).
// Stage (b) (docs/design/remote-workspaces-files.md) adds the folder's files, search and git: the Remote panel,
// remote file tabs (store/editor.ts, components/editor/RemoteFileView.tsx) and read-only diffs.
//
// Not a feature module: it has no Go module that could be switched off (its Go half is the Machines API's
// neighbour, like remote terminals), so features/install.ts hands this to the registries itself.
import { lazy } from 'react'
import type { Command } from '../../lib/commands'
import { contribute } from '../../lib/contributions'
import type { StatusItem, TabKind } from '../../lib/features'
import { REMOTE_WORKSPACE_VIEW } from '../../lib/remoteWorkspace'
import type { PanelSpec } from '../../panels/registry'
import { useEditor } from '../../store/editor'
import { REMOTE_DIFF_VIEW } from './diff'
import { openTargets, subscribeFileEvents } from './filesStore'
import { openRemoteWorkspacePicker, subscribeRemoteEvents } from './store'
import { RemoteStatusItem, RemoteLspStatusItem } from './StatusItem'
import { subscribeRemoteCodeEvents } from './remoteCode'

const RemoteWorkspaceView = lazy(() => import('./RemoteWorkspaceView').then((m) => ({ default: m.RemoteWorkspaceView })))
const RemoteDiffView = lazy(() => import('./RemoteDiffView').then((m) => ({ default: m.RemoteDiffView })))
const RemotePanel = lazy(() => import('./RemotePanel').then((m) => ({ default: m.RemotePanel })))

/** The Remote panel: on the activity bar only while a remote workspace tab or a remote file is open. */
const remotePanel: PanelSpec = {
  id: 'remote', title: 'Remote', icon: 'cloud', order: 25, component: RemotePanel,
  command: { id: 'view.remote', title: 'Show Remote Files', category: 'Machines', keywords: 'ssh remote machine server files search git commit' },
}

export const remoteWorkspace: {
  commands: readonly Command[]
  tabKinds: readonly TabKind[]
  statusItems: readonly StatusItem[]
  activate: () => () => void
} = {
  commands: [
    {
      id: 'remote.openWorkspace', title: 'Open Remote Workspace…', category: 'Machines',
      keywords: 'ssh remote machine server daemon headless workflow runs agent tasks chats',
      run: () => openRemoteWorkspacePicker(),
    },
  ],
  tabKinds: [
    { id: REMOTE_WORKSPACE_VIEW, component: RemoteWorkspaceView, restore: true },
    { id: REMOTE_DIFF_VIEW, component: RemoteDiffView }, // texts from the machine are not kept with the session
  ],
  statusItems: [
    { id: 'remote-workspace', order: 90, component: RemoteStatusItem },
    { id: 'remote-lsp', order: 91, component: RemoteLspStatusItem },
  ],
  activate: () => {
    const offEvents = subscribeRemoteEvents()
    const offFiles = subscribeFileEvents()
    const offCode = subscribeRemoteCodeEvents()
    let offPanel: (() => void) | undefined
    const follow = () => {
      const has = openTargets(useEditor.getState().tabs).length > 0
      if (has && !offPanel) offPanel = contribute('core:remote-panel', { panels: [remotePanel] })
      else if (!has && offPanel) {
        offPanel()
        offPanel = undefined
      }
    }
    const offTabs = useEditor.subscribe(follow)
    follow()
    return () => {
      offEvents()
      offFiles()
      offCode()
      offTabs()
      offPanel?.()
    }
  },
}
