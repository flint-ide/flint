// Remote workspaces, stage (a) (docs/design/remote-workspaces.md; Go: api_remote_workspace.go in the main
// package, internal/remote's DaemonLink): a folder on a machine of Settings ▸ Machines, opened as a tab whose
// workflow runs, agent tasks and agent chats run in the headless Flint there. The machine decides trust and
// approval; gates and permission questions are answered in this window's native dialog.
//
// Not a feature module: it has no Go module that could be switched off (its Go half is the Machines API's
// neighbour, like remote terminals), so features/install.ts hands this to the registries itself.
import { lazy } from 'react'
import type { Command } from '../../lib/commands'
import type { StatusItem, TabKind } from '../../lib/features'
import { REMOTE_WORKSPACE_VIEW } from '../../lib/remoteWorkspace'
import { openRemoteWorkspacePicker, subscribeRemoteEvents } from './store'
import { RemoteStatusItem } from './StatusItem'

const RemoteWorkspaceView = lazy(() => import('./RemoteWorkspaceView').then((m) => ({ default: m.RemoteWorkspaceView })))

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
  tabKinds: [{ id: REMOTE_WORKSPACE_VIEW, component: RemoteWorkspaceView, restore: true }],
  statusItems: [{ id: 'remote-workspace', order: 90, component: RemoteStatusItem }],
  activate: () => subscribeRemoteEvents(),
}
