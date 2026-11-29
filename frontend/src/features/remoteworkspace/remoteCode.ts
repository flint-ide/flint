import { createStore } from '../../lib/store'
import { EventsOn } from '../../wails/runtime'
import * as RemoteWorkspaceAPI from '../../../bindings/flint/remoteworkspaceapi'
import type { lsp } from '../../wails/models'
import type { Diagnostic } from '../../store/lsp'
import type { LspClient } from '../../lib/lspClient'
import { remoteUri } from '../../lib/remoteUri'
import { isTooOld, outsideNotice, remoteErrorText, tooOldNotice, unservedLine, type RemoteLspStatus } from '../../lib/remoteCode'
import { machineName } from './store'

// Language servers of a remote machine for its files (docs/design/remote-workspaces-code.md):
// the client the editor's language-server extension talks to, the diagnostics and server states
// the machine pushes. Diagnostics live in a map of their own, bounded to the open remote
// documents, and never reach the local diagnostics store (local Problems, an agent's tools).

// ---- diagnostics ------------------------------------------------------------

const diagnostics = new Map<string, Diagnostic[]>()
const listeners = new Map<string, Set<() => void>>()

export const remoteDiagnostics = {
  current: (uri: string): Diagnostic[] => diagnostics.get(uri) ?? [],
  subscribe(uri: string, fn: () => void): () => void {
    const set = listeners.get(uri) ?? new Set()
    set.add(fn)
    listeners.set(uri, set)
    return () => {
      set.delete(fn)
      if (set.size === 0) listeners.delete(uri)
    }
  },
  /** Drops a closed document's diagnostics. */
  clear(uri: string): void {
    diagnostics.delete(uri)
  },
  /** Documents that have diagnostics (for tests and the status line). */
  size: () => diagnostics.size,
}

// ---- server states ----------------------------------------------------------

interface DocStatus extends RemoteLspStatus {
  uri: string
}

interface LspStatusState {
  /** By the document's address: only open remote documents have one. */
  docs: Record<string, DocStatus>
}

export const useRemoteLsp = createStore<LspStatusState>(() => ({ docs: {} }))

function setDoc(uri: string, st: RemoteLspStatus): void {
  useRemoteLsp.setState((s) => ({ docs: { ...s.docs, [uri]: { ...st, uri } } }))
}

function dropDoc(uri: string): void {
  useRemoteLsp.setState((s) => {
    if (!(uri in s.docs)) return {}
    const { [uri]: _gone, ...docs } = s.docs
    return { docs }
  })
}

/** Follows remote:diagnostics and remote:lspStatus; returns the unsubscribe. */
export function subscribeRemoteCodeEvents(): () => void {
  const offDiag = EventsOn('remote:diagnostics', (msg: { uri: string; diagnostics: Diagnostic[] | null }) => {
    if (typeof msg?.uri !== 'string' || !listeners.has(msg.uri)) return // only open documents keep any
    if (msg.diagnostics?.length) diagnostics.set(msg.uri, msg.diagnostics)
    else diagnostics.delete(msg.uri)
    listeners.get(msg.uri)?.forEach((fn) => fn())
  })
  const offStatus = EventsOn('remote:lspStatus', (st: RemoteLspStatus) => {
    useRemoteLsp.setState((s) => {
      const docs = { ...s.docs }
      for (const [uri, d] of Object.entries(docs)) {
        if (d.machine !== st.machine) continue
        if (st.state === 'disconnected') docs[uri] = { ...d, state: 'disconnected', message: st.message }
        else if (d.folder === st.folder && d.language === st.language) docs[uri] = { ...d, state: st.state, message: st.message }
      }
      return { docs }
    })
  })
  return () => {
    offDiag()
    offStatus()
  }
}

// ---- the client -------------------------------------------------------------

/** The language-server client of a remote document: the stage (c) methods only. */
export function remoteLspClient(machine: string, folder: string, path: string): LspClient | null {
  const uri = remoteUri({ machine, folder, path })
  if (!uri) return null
  const name = () => machineName(machine)
  let served = false
  let opening: Promise<void> = Promise.resolve()
  let closed = false
  let latest: string | null = null // text typed while the open was in flight
  const none = () => new Error(unservedLine(name(), useRemoteLsp.getState().docs[uri]?.message ?? ''))
  const call = async <T>(fn: () => Promise<T>): Promise<T> => {
    try {
      return await fn()
    } catch (err) {
      throw new Error(remoteErrorText(err))
    }
  }
  const locations = (res: { locations: lsp.Location[] | null; outside: number }): lsp.Location[] => {
    const list = res.locations ?? []
    if (list.length === 0 && res.outside > 0) throw new Error(outsideNotice(folder, name()))
    return list
  }
  return {
    key: uri,
    currentDiagnostics: () => remoteDiagnostics.current(uri),
    subscribeDiagnostics: (fn) => remoteDiagnostics.subscribe(uri, fn),
    open(text) {
      const run = async () => {
        try {
          const st = await RemoteWorkspaceAPI.LSPOpen(machine, folder, path, text)
          served = st.served
          if (closed) return
          setDoc(uri, { machine, folder, language: st.language, state: st.state, message: st.message, served: st.served })
        } catch (err) {
          served = false
          if (closed) return
          const msg = remoteErrorText(err)
          setDoc(uri, { machine, folder, language: '', state: isTooOld(err) ? 'unavailable' : 'failed', message: isTooOld(err) ? tooOldNotice(name()) : msg, served: false })
        }
      }
      opening = run()
      return opening
    },
    async change(text) {
      latest = text
      await opening
      if (!served || closed || latest !== text) return // a newer text follows, or nothing is open
      await call(() => RemoteWorkspaceAPI.LSPChange(machine, folder, path, text))
    },
    close() {
      closed = true
      remoteDiagnostics.clear(uri)
      dropDoc(uri)
      // An open still in flight is closed once it has been served.
      void opening.then(() => (served ? RemoteWorkspaceAPI.LSPClose(machine, folder, path) : undefined)).catch(() => undefined)
    },
    async completion(line, character) {
      if (!served) return { incomplete: false, items: [] } as unknown as lsp.CompletionList
      return call(() => RemoteWorkspaceAPI.LSPCompletion(machine, folder, path, line, character))
    },
    async hover(line, character) {
      if (!served) return ''
      return call(() => RemoteWorkspaceAPI.LSPHover(machine, folder, path, line, character))
    },
    async definition(line, character) {
      if (!served) throw none()
      return locations(await call(() => RemoteWorkspaceAPI.LSPDefinition(machine, folder, path, line, character)))
    },
    async references(line, character) {
      if (!served) throw none()
      return locations(await call(() => RemoteWorkspaceAPI.LSPReferences(machine, folder, path, line, character)))
    },
    async format(tabSize, insertSpaces) {
      if (!served) throw none()
      return call(() => RemoteWorkspaceAPI.LSPFormat(machine, folder, path, tabSize, insertSpaces))
    },
  }
}

/** Tells the machine's server a remote document was saved. */
export function remoteSaved(machine: string, folder: string, path: string): void {
  void RemoteWorkspaceAPI.LSPSaved(machine, folder, path).catch(() => undefined)
}
