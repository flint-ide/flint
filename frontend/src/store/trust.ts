import { createStore } from '../lib/store'
import * as Workspace from '../../bindings/flint/workspaceapi'
import { errorMessage } from '../api/backend'
import { showToast } from './dialog'
import { folderTrust, SANDBOXED_TRUST_NOTE } from '../lib/folderTrust'

interface TrustState {
  /** Workspace folder → trusted; missing while unknown. */
  trusted: Readonly<Record<string, boolean>>
  /** Workspace folder → a sandboxed agent task wrote it (never trusted with Trust Folder). */
  sandboxed: Readonly<Record<string, boolean>>
  /** Banners closed for this run (the folder stays restricted). */
  dismissed: ReadonlySet<string>
}

export const useTrust = createStore<TrustState>(() => ({ trusted: {}, sandboxed: {}, dismissed: new Set() }))

/** Asks Go which of the open folders are trusted (Restricted Mode is enforced there). */
export async function refreshTrust(roots: readonly string[]): Promise<void> {
  const entries = await Promise.all(roots.map(async (r) => [r, folderTrust(await Workspace.FolderTrust(r).catch(() => null))] as const))
  useTrust.setState({
    trusted: Object.fromEntries(entries.map(([r, t]) => [r, t.trusted])),
    sandboxed: Object.fromEntries(entries.map(([r, t]) => [r, t.sandboxed])),
  })
}

export async function trustFolder(root: string): Promise<void> {
  // Go refuses it anyway; say why in the window's words rather than the command line's.
  if (useTrust.getState().sandboxed[root]) {
    showToast(SANDBOXED_TRUST_NOTE, 'error')
    return
  }
  try {
    await Workspace.TrustFolder(root)
    useTrust.setState((s) => ({ trusted: { ...s.trusted, [root]: true } }))
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}

export async function untrustFolder(root: string): Promise<void> {
  try {
    await Workspace.UntrustFolder(root)
    useTrust.setState((s) => ({ trusted: { ...s.trusted, [root]: false } }))
    showToast('Restricted Mode is back on for this folder (running language servers stop on restart)')
  } catch (err) {
    showToast(errorMessage(err), 'error')
  }
}

export function dismissTrustBanner(root: string): void {
  useTrust.setState((s) => ({ dismissed: new Set(s.dismissed).add(root) }))
}
