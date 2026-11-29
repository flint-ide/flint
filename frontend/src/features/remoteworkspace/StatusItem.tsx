import { useRemote } from './store'
import { workspaceLine } from '../../lib/remoteWorkspace'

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
