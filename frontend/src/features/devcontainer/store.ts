// The dev containers of the open folders: Go keeps them, this mirrors their
// Status and does what the menu and the commands say.
import * as API from '../../../bindings/flint/internal/features/devcontainer/api'
import { errorMessage } from '../../api/backend'
import { setContainerFolder } from '../../lib/containerPaths'
import { createStore } from '../../lib/store'
import { followedRoot } from '../../store/activeRoot'
import { showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { onFileChanged } from '../../store/fsEvents'
import { showRunOf } from '../../store/run'
import { useTerminal } from '../../store/terminal'
import { useTrust } from '../../store/trust'
import { useWorkspace } from '../../store/workspace'
import { EventsOn } from '../../wails/runtime'
import { defaultConfig, type Action, type Status } from './model'

interface DevContainerState {
  /** By workspace folder; missing until Go answered. */
  statuses: Readonly<Record<string, Status>>
  /** The folder the status bar and the commands are about: the active tab's. */
  root: string | null
}

export const useDevContainers = createStore<DevContainerState>(() => ({ statuses: {}, root: null }))

/** The status of the folder the active tab is in. */
export function currentStatus(): Status | undefined {
  const { root, statuses } = useDevContainers.getState()
  return root ? statuses[root] : undefined
}

/** Reads root's status; ask: Docker says first whether the container still runs. */
export async function refresh(root: string, ask = false): Promise<Status | undefined> {
  const st = await (ask ? API.Refresh(root) : API.Status(root)).catch(() => undefined) // Windows, or the folder was closed
  useDevContainers.setState((s) => {
    const { [root]: _, ...rest } = s.statuses
    return { statuses: st && useWorkspace.getState().roots.includes(root) ? { ...rest, [root]: st } : rest }
  })
  setContainerFolder(root, st?.state === 'running' ? st.folder : null)
  return st
}

export async function perform(root: string, action: Action): Promise<void> {
  try {
    switch (action.do) {
      case 'start':
      case 'rebuild':
        await API.Start(root, action.config, action.do === 'rebuild')
        return
      case 'stop':
        await API.Stop(root)
        return
      case 'output': {
        const run = useDevContainers.getState().statuses[root]?.run
        if (run && !showRunOf(run)) showToast('The output was closed')
        return
      }
      case 'terminal':
        useTerminal.getState().create(root, {
          title: useDevContainers.getState().statuses[root]?.name || 'Dev container',
          container: { start: (id, cols, rows) => API.OpenTerminal(id, root, cols, rows) },
        })
    }
  } catch (err) {
    // A build that failed is in the run panel, which start opened, and in the status bar.
    const st = await refresh(root)
    if ((action.do === 'start' || action.do === 'rebuild') && st?.error && st.run) return
    showToast(errorMessage(err), 'error')
  }
}

/** Runs a command on the active tab's folder. */
export function performHere(what: Action['do']): void {
  const { root } = useDevContainers.getState()
  const st = currentStatus()
  if (!root || !st) return
  void perform(root, what === 'start' || what === 'rebuild' ? { do: what, config: defaultConfig(st) } : { do: what })
}

const CONFIG_FILES = ['.devcontainer/devcontainer.json', '.devcontainer.json']

/** Follows the open folders, the active tab, trust and Go's events; returns the unsubscribe. */
export function subscribeDevContainers(): () => void {
  let watched = new Map<string, () => void>()
  const follow = () => {
    const root = followedRoot(useDevContainers.getState().root)
    if (root !== useDevContainers.getState().root) useDevContainers.setState({ root })
  }
  const roots = () => {
    const open = useWorkspace.getState().roots
    const next = new Map<string, () => void>()
    for (const root of open) {
      const off = watched.get(root)
      if (off) {
        next.set(root, off)
        continue
      }
      const offs = CONFIG_FILES.map((f) => onFileChanged(`${root}/${f}`, () => void refresh(root)))
      next.set(root, () => offs.forEach((fn) => fn()))
      void refresh(root)
    }
    for (const [root, off] of watched) {
      if (next.has(root)) continue
      off()
      setContainerFolder(root, null)
    }
    watched = next
    useDevContainers.setState((s) => ({ statuses: Object.fromEntries(Object.entries(s.statuses).filter(([r]) => next.has(r))) }))
    follow()
  }
  const offs = [
    EventsOn('devcontainer:changed', (root: string) => void refresh(root)),
    useWorkspace.subscribe((s, prev) => s.roots !== prev.roots && roots()),
    useEditor.subscribe((s, prev) => s.activeId !== prev.activeId && follow()),
    useTrust.subscribe((s, prev) => {
      for (const root of watched.keys()) if (s.trusted[root] !== prev.trusted[root]) void refresh(root)
    }),
  ]
  roots()
  return () => {
    offs.forEach((off) => off())
    watched.forEach((off) => off())
  }
}
