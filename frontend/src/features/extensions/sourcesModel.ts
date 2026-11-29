// Pure part of Settings ▸ Extensions ▸ Sources (Go: internal/extensions/sources,
// internal/features/extensions/sources.go): the rows of a source's entries,
// the words for trust and refusals, and the form that adds a source. No
// React, no bindings: tested with node:test.
import { catalogRows, type CatalogRow, type InstalledLike } from './catalogModel'
import { sourceProblem, sourceId, MAX_SOURCES, type ExtensionSource } from './settings'

export interface SourceEntryLike {
  readonly id: string
  readonly version: string
  /** Why it can't be installed on this machine ("" when it can). */
  readonly error: string
  /** Why Flint won't install it from this source ("" when it may). */
  readonly refused: string
}

/** A source entry's row: Go's refusal wins over everything but is shown as its own status. */
export type SourceRow<E extends SourceEntryLike> = CatalogRow<E> & { readonly refused: string }

export function sourceRows<E extends SourceEntryLike>(entries: readonly E[], installed: readonly InstalledLike[]): readonly SourceRow<E>[] {
  return catalogRows(entries, installed).map((row) => ({ ...row, refused: row.entry.refused }))
}

/** What the status badge of a row says. */
export function rowStatusLabel(row: SourceRow<SourceEntryLike>): string {
  if (row.refused) return 'Refused'
  switch (row.status) {
    case 'available':
      return 'Not installed'
    case 'installed':
      return 'Installed'
    case 'update':
      return `Update available (installed ${row.installedVersion})`
    case 'newer':
      return `Newer version installed (${row.installedVersion})`
    case 'broken':
      return 'Can’t be installed here'
  }
}

/** Whether the row offers Install… / Update…: never for a refused or broken entry. */
export function canInstall(row: SourceRow<SourceEntryLike>): boolean {
  return !row.refused && (row.status === 'available' || row.status === 'update')
}

export function trustLabel(trusted: boolean): string {
  return trusted ? 'Trusted' : 'Not trusted yet'
}

/** "From Acme" for an installed extension that came from a source, "" otherwise. */
export function originLabel(origins: Readonly<Record<string, string | undefined>>, id: string): string {
  const name = origins[id]
  return name ? `From ${name}` : ''
}

/** The text of the install button. */
export function installLabel(row: SourceRow<SourceEntryLike>, version: string): string {
  return row.status === 'update' ? `Update to ${version}…` : 'Install…'
}

export interface SourceForm {
  readonly kind: 'repo' | 'index'
  readonly address: string
  readonly publicKey: string
  readonly name: string
}

/**
 * The source the form describes and where it would go, or the message to
 * show under the form. Go decides again when the setting is saved.
 */
export function sourceFromForm(form: SourceForm, current: readonly ExtensionSource[]): { source: ExtensionSource } | { error: string } {
  const address = form.address.trim()
  const name = form.name.trim()
  const source: ExtensionSource =
    form.kind === 'repo'
      ? { repo: address.replace(/\.git$/, ''), ...(name && { name }) }
      : { index: address, publicKey: form.publicKey.trim(), ...(name && { name }) }
  if (!address) return { error: form.kind === 'repo' ? 'Enter a GitHub repository, owner/repo.' : 'Enter the address of the index.' }
  const problem = sourceProblem(source)
  if (problem) return { error: problem }
  if (current.length >= MAX_SOURCES) return { error: `At most ${MAX_SOURCES} sources.` }
  if (current.some((c) => sourceId(c) === sourceId(source))) return { error: 'This source is already in the list.' }
  return { source }
}
