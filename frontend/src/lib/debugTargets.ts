// Which breakpoints, source files and toggles belong to which debug session
// (docs/design/remote-workspaces-code.md, "Frontend"). A local session only
// ever gets local absolute paths and a remote session only the flint-remote://
// addresses of its own machine and folder, so a breakpoint of one never leaks
// into the other. Pure, so it is testable with node:test.
import { isRemoteUri, toAddress, type RemoteAddress } from './remoteUri'

/** Where a debug session runs: nothing for this computer, else the machine and folder. */
export interface DebugTarget {
  remote?: { machine: string; folder: string }
}

/** An absolute local path on any OS: POSIX, a Windows drive path or a UNC path. Remote addresses are handled before this is asked. */
function isLocalAbsolute(path: string): boolean {
  return !path.includes('\0') && (path.startsWith('/') || /^[A-Za-z]:[\\/]/.test(path) || path.startsWith('\\\\'))
}

/** The breakpoints of a session: a local one gets the local paths, a remote one only the addresses of its machine and folder. */
export function breakpointsFor<T>(map: Record<string, T>, target: DebugTarget): Record<string, T> {
  const out: Record<string, T> = {}
  for (const [path, value] of Object.entries(map)) {
    if (isRemoteUri(path)) {
      const a = toAddress(path)
      if (target.remote && a && a.machine === target.remote.machine && a.folder === target.remote.folder && a.path !== '') out[path] = value
    } else if (!target.remote && isLocalAbsolute(path)) {
      out[path] = value
    }
  }
  return out
}

/** How to open the source of a stack frame or a stop: a remote address as a remote file tab, an absolute local path as a local file, anything else not at all. */
export type SourceOpener = { kind: 'remote'; address: RemoteAddress } | { kind: 'local'; path: string } | null

export function sourceOpener(path: string | undefined | null): SourceOpener {
  if (!path) return null
  if (isRemoteUri(path)) {
    const address = toAddress(path)
    return address && address.path !== '' ? { kind: 'remote', address } : null
  }
  return isLocalAbsolute(path) ? { kind: 'local', path } : null
}

/** Whether a breakpoint toggled in path goes to the session now running: its own kind of file only, and only while the program can take it. */
export function syncTarget(path: string, session: { status: string; remote?: { machine: string; folder: string } } | null): boolean {
  if (!session || session.status === 'ended' || session.status === 'starting') return false
  return path in breakpointsFor({ [path]: true }, { remote: session.remote })
}
