// Extension sources (ExtensionsAPI.Sources): extra catalogs next to Flint's
// own. Go reads, clones or downloads one only from refreshSource (a user
// action) and asks the user once, natively, before installing from a source
// that isn't trusted yet. Nothing here grants trust.
import { createStore } from '../../lib/store'
import * as API from '../../../bindings/flint/internal/features/extensions/api'
import type { SourceEntry, SourceStatus } from '../../../bindings/flint/internal/features/extensions/models'
import { errorMessage } from '../../api/backend'
import { showToast } from '../../store/dialog'
import { loadExtensions } from './store'
import { sentence } from './catalogModel'

export type { SourceEntry, SourceStatus }

interface SourcesState {
  sources: readonly SourceStatus[]
  /** Installed extension id → name of the source it came from. */
  origins: Readonly<Record<string, string | undefined>>
  /** Identities being cloned or downloaded. */
  loading: readonly string[]
  /** Error of the last refresh by identity. */
  errors: Readonly<Record<string, string>>
  /** "<source id>\n<entry key>" being installed. */
  busy: readonly string[]
}

export const useSources = createStore<SourcesState>(() => ({ sources: [], origins: {}, loading: [], errors: {}, busy: [] }))

/** Reads what Go has on disk (no request). */
export async function loadSources(): Promise<void> {
  try {
    const [sources, origins] = await Promise.all([API.Sources(), API.SourceOrigins()])
    useSources.setState({ sources, origins })
  } catch (err) {
    showToast(`Couldn't read the extension sources. ${sentence(errorMessage(err))}`, 'error')
  }
}

/** Clones or downloads one source (a user action). */
export async function refreshSource(id: string): Promise<boolean> {
  if (useSources.getState().loading.includes(id)) return false
  useSources.setState((s) => ({ loading: [...s.loading, id] }))
  try {
    await API.RefreshSource(id)
    useSources.setState((s) => ({ errors: { ...s.errors, [id]: '' } }))
    return true
  } catch (err) {
    useSources.setState((s) => ({ errors: { ...s.errors, [id]: errorMessage(err) } }))
    return false
  } finally {
    useSources.setState((s) => ({ loading: s.loading.filter((l) => l !== id) }))
    await loadSources()
  }
}

/** "Refresh Extension Sources". */
export async function refreshAllSources(): Promise<void> {
  await loadSources()
  const ids = useSources.getState().sources.map((s) => s.id)
  if (ids.length === 0) {
    showToast('No extension sources: add one in Settings ▸ Extensions.')
    return
  }
  const results = await Promise.all(ids.map(refreshSource))
  showToast(results.every(Boolean) ? 'Extension sources refreshed' : 'Some extension sources could not be refreshed. See Settings ▸ Extensions.', results.every(Boolean) ? 'info' : 'error')
}

/** Go checks, asks about trust the first time, builds or downloads, confirms and installs. */
export async function installFromSource(id: string, key: string): Promise<void> {
  const token = `${id}\n${key}`
  if (useSources.getState().busy.includes(token)) return
  useSources.setState((s) => ({ busy: [...s.busy, token] }))
  try {
    const info = await API.InstallFromSource(id, key)
    if (!info) return // cancelled in a dialog
    showToast(`Installed ${info.name} ${info.version}`)
    await loadExtensions()
  } catch (err) {
    showToast(`Not installed. ${sentence(errorMessage(err))}`, 'error')
  } finally {
    useSources.setState((s) => ({ busy: s.busy.filter((b) => b !== token) }))
    await loadSources()
  }
}

/** Takes the trust back; the next install asks again. */
export async function forgetTrust(id: string): Promise<void> {
  try {
    await API.ForgetSourceTrust(id)
  } catch (err) {
    showToast(`Couldn't forget the trust. ${sentence(errorMessage(err))}`, 'error')
  }
  await loadSources()
}
