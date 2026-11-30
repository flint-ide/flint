import { useEditor } from '../../store/editor'
import { remoteUri } from '../../lib/remoteUri'
import { lspStatusLine, unservedLine } from '../../lib/remoteCode'
import { workspaceLine } from '../../lib/remoteWorkspace'
import { machineName, useRemote } from './store'
import { useRemoteLsp } from './remoteCode'

/** The status bar says when a remote workspace's link is connecting, reconnecting or failed. */
export function RemoteStatusItem() {
  const statuses = useRemote((s) => s.statuses)
  const lines = Object.values(statuses).map(workspaceLine).filter(Boolean)
  if (lines.length === 0) return null
  return (
    <span role="status" className="truncate" title={lines.join('\n')}>
      {lines.length === 1 ? lines[0] : `${lines.length} remote workspaces need attention`}
    </span>
  )
}

/** The language server of the active remote tab: "<Language> on <machine>: ready", or why there is none. */
export function RemoteLspStatusItem() {
  const tab = useEditor((s) => s.tabs.find((t) => t.id === s.activeId))
  const docs = useRemoteLsp((s) => s.docs)
  if (tab?.kind !== 'remote-file') return null
  const uri = remoteUri(tab)
  const doc = uri ? docs[uri] : undefined
  if (!doc) return null
  const machine = machineName(tab.machine)
  const text = doc.served === false ? unservedLine(machine, doc.message) : lspStatusLine(machine, doc)
  return (
    <span role="status" className="truncate" title={text}>
      {text}
    </span>
  )
}
