// The Dev Containers feature (Go: internal/features/devcontainer): the status
// bar item with its menu, the commands and the Settings page.
import { defineFeature } from '../../lib/features'
import { lazyPreload } from '../../lib/lazyPreload'
import { devContainerSettings } from './settings'
import { DevContainerStatusItem } from './StatusItem'
import { currentStatus, performHere, subscribeDevContainers } from './store'

const DevContainersSection = lazyPreload(() => import('./DevContainersSection').then((m) => ({ default: m.DevContainersSection })))

const KEYWORDS = 'devcontainer docker podman container'
const running = () => currentStatus()?.state === 'running'
const canStart = () => {
  const st = currentStatus()
  return !!st && st.trusted && st.state === 'stopped' && st.configs.length > 0
}

export default defineFeature({
  id: 'devcontainer',
  optional: true,
  name: 'Dev Containers',
  description: 'Run a project’s terminals, configurations, tests and language servers in the container its devcontainer.json describes.',
  settings: [devContainerSettings],
  settingsPages: [{ id: 'dev-containers', label: 'Dev Containers', order: 105, component: DevContainersSection }],
  statusItems: [{ id: 'devcontainer', order: 5, component: DevContainerStatusItem }],
  commands: [
    { id: 'devcontainer.start', title: 'Start Dev Container', category: 'Dev Containers', keywords: `${KEYWORDS} open reopen up`, when: canStart, run: () => performHere('start') },
    { id: 'devcontainer.terminal', title: 'New Terminal in Container', category: 'Dev Containers', keywords: `${KEYWORDS} shell exec`, when: running, run: () => performHere('terminal') },
    { id: 'devcontainer.rebuild', title: 'Rebuild Dev Container…', category: 'Dev Containers', keywords: `${KEYWORDS} recreate`, when: running, run: () => performHere('rebuild') },
    { id: 'devcontainer.stop', title: 'Stop Dev Container', category: 'Dev Containers', keywords: KEYWORDS, when: running, run: () => performHere('stop') },
    { id: 'devcontainer.output', title: 'Show Dev Container Output', category: 'Dev Containers', keywords: `${KEYWORDS} log build`, when: () => !!currentStatus()?.run, run: () => performHere('output') },
  ],
  activate: subscribeDevContainers,
})
