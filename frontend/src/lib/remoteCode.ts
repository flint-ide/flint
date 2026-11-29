// The words and rules of language servers and debugging on a remote machine
// (docs/design/remote-workspaces-code.md, "Frontend"). Pure, so it is testable
// with node:test. What the machine says arrives already cleaned and bounded by
// Go and is shown as text; nothing here renders or follows it.
import { addressName, toAddress, type RemoteAddress } from './remoteUri'

const PREFIXES = ['remote-refused: ', 'remote-too-old: ', 'remote-busy: ', 'remote-not-connected: ', 'remote-too-large: ', 'remote-changed: ']

/** A binding's error as the sentence to show: Go's kind prefixes (api_remote_workspace_files.go) are dropped. */
export function remoteErrorText(err: unknown): string {
  let msg = err instanceof Error ? err.message : typeof err === 'object' && err && 'message' in err ? String((err as { message: unknown }).message) : String(err)
  for (const p of PREFIXES) {
    const at = msg.indexOf(p)
    if (at >= 0) {
      msg = msg.slice(at + p.length)
      break
    }
  }
  return msg.trim()
}

/** Whether an error says the daemon is too old for language servers and debugging. */
export function isTooOld(err: unknown): boolean {
  return String(err instanceof Error ? err.message : typeof err === 'object' && err && 'message' in err ? (err as { message: unknown }).message : err).includes('remote-too-old: ')
}

export type LspState = 'starting' | 'ready' | 'unavailable' | 'failed' | 'restricted' | 'disconnected'

/** A remote language server's state as Go reports it (remote:lspStatus). */
export interface RemoteLspStatus {
  machine: string
  folder: string
  language: string
  state: LspState | string
  /** The machine's sentence, prefixed by "On <machine>: " by Go. */
  message: string
  served?: boolean
}

const languageName = (language: string) => (language ? language.charAt(0).toUpperCase() + language.slice(1) : 'Language')

/** The status bar's words for a remote tab's language server. */
export function lspStatusLine(machine: string, st: RemoteLspStatus): string {
  const lang = languageName(st.language)
  const reason = st.message.startsWith(`On ${machine}: `) ? st.message.slice(`On ${machine}: `.length) : st.message
  switch (st.state) {
    case 'ready':
      return `${lang} on ${machine}: ready`
    case 'starting':
      return `${lang} on ${machine}: starting…`
    case 'unavailable':
      return `${lang} not installed on ${machine}: ${reason}`
    case 'restricted':
      return `Restricted Mode on ${machine}: ${reason}`
    case 'disconnected':
      return `${lang} on ${machine}: not connected`
    default:
      return `${lang} on ${machine}: ${reason || 'stopped'}`
  }
}

/** The status of a file the machine has no language server for: the machine's own hint, if it gave one. */
export function unservedLine(machine: string, message: string): string {
  const reason = message.startsWith(`On ${machine}: `) ? message.slice(`On ${machine}: `.length) : message
  return reason ? `No language server on ${machine}: ${reason}` : `No language server on ${machine} for this file`
}

/**
 * The address of a location a server named, when it may be opened from the tab at (machine, folder): a
 * flint-remote:// address of that machine and folder, and no other (a local path, another machine's or
 * folder's address, a malformed one). Go built it from the daemon's relative path, so this is a second check.
 */
export function locationAddress(path: string, machine: string, folder: string): RemoteAddress | null {
  const a = toAddress(path)
  return a && a.machine === machine && a.folder === folder && a.path !== '' ? a : null
}

/** The editor's words when every definition the server found was outside the folder. */
export function outsideNotice(folder: string, machine: string): string {
  return `The definition is outside ${folder} on ${machine}, which a remote workspace does not open`
}

/** A run configuration as the Remote panel lists it (Go: RemoteRunConfig). */
export interface RemoteRunConfig {
  id: string
  name: string
  type: string
  detected: boolean
  debug: string
  why: string
}

/** Whether a configuration has a Debug button, and else the reason to show. */
export function debugAction(c: RemoteRunConfig): { enabled: true } | { enabled: false; why: string } {
  if (c.debug) return { enabled: true }
  return { enabled: false, why: c.why || "Only Go, Python, npm and node configurations can be debugged" }
}

/** The debug tab's title for a remote session. */
export function debugTitle(name: string, machine: string): string {
  return `Debug ${name} on ${machine}`
}

/** The console's first line for a remote session. */
export function debugStartLine(name: string, machine: string, adapter: string): string {
  if (adapter === 'debugpy' || adapter === 'js-debug') return `Starting ${name} on ${machine} with ${adapter}…`
  return `Building and starting ${name} on ${machine}…`
}

/** Why a session ended, for the line the console shows (the debugger says it when the machine did not). */
export function endedLine(reason: string): string {
  return reason ? `Ended: ${reason}` : 'Ended'
}

/** The name a remote document is shown by. */
export function documentName(a: RemoteAddress): string {
  return addressName(a)
}

/** The notice of an older daemon, with what to do. */
export function tooOldNotice(machine: string): string {
  return `Flint on ${machine} is too old for language servers and debugging: update it`
}
