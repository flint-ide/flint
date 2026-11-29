import { Button, Card, CardContent, Input } from '@flint-ide/ui'
import { useEffect, useState } from 'react'
import { useSettings } from '../../store/settings'
import { ExtensionStateBadge } from './ExtensionStateBadge'
import { uninstallExtension, useExtensions } from './store'
import { forgetTrust, installFromSource, loadSources, refreshSource, useSources, type SourceEntry, type SourceStatus } from './sourcesStore'
import { canInstall, installLabel, rowStatusLabel, sourceFromForm, sourceRows, trustLabel, type SourceForm, type SourceRow } from './sourcesModel'
import { formatSize } from './indexModel'
import { sentence } from './catalogModel'
import { sourceId, sourcesOf, withSources } from './settings'

function when(time: unknown): string {
  const d = new Date(typeof time === 'string' ? time : '')
  return Number.isNaN(d.getTime()) || d.getFullYear() < 2000 ? '' : d.toLocaleString()
}

/**
 * Settings ▸ Extensions ▸ Sources: catalogs you added next to Flint's own,
 * each a GitHub repository or a signed index. Flint reads one only when you
 * click Refresh; the first install from a source asks whether to trust it,
 * in a dialog the page can't answer for you, and every install is confirmed
 * as usual. An extension whose id Flint's catalog or an earlier source has
 * is shown as refused.
 */
export function SourcesSection() {
  const extensions = useSettings((s) => s.settings.extensions)
  const list = sourcesOf(extensions)
  const sources = useSources((s) => s.sources)
  // Again when the list changed (a source was added or removed).
  const key = list.map(sourceId).join('\n')
  useEffect(() => void loadSources(), [key])
  return (
    <>
      <h3>Sources</h3>
      <p className="muted settings-note">
        Extra catalogs next to Flint’s own, for example your company’s: a GitHub repository laid out like flint-ide/extensions, or a signed index built
        with <code>flint-extindex</code>. Flint reads one only when you click Refresh, runs the same checks as for its own catalog, and asks once
        whether to trust a source before installing from it. An extension whose id Flint’s catalog or a source listed above it already has can’t be
        installed from that source.
      </p>
      {sources.length === 0 && <p className="muted settings-note">No sources added.</p>}
      {sources.map((source) => (
        <SourceBlock key={source.id} source={source} />
      ))}
      <AddSource />
    </>
  )
}

function SourceBlock({ source }: { source: SourceStatus }) {
  const installed = useExtensions((s) => s.list)
  const loading = useSources((s) => s.loading.includes(source.id))
  const error = useSources((s) => s.errors[source.id])
  const update = useSettings((s) => s.update)
  const rows = sourceRows(source.entries, installed)
  const remove = () => update((s) => ({ extensions: withSources(s.extensions, sourcesOf(s.extensions).filter((x) => sourceId(x) !== source.id)) }))
  const fetched = [source.revision && `at ${source.revision}`, when(source.fetchedAt) && `downloaded ${when(source.fetchedAt)}`].filter(Boolean).join(', ')
  return (
    <Card className="extension-card"><CardContent>
      <div className="extension-head">
        <strong>{source.label}</strong>
        <span className="muted">{source.where}</span>
        <ExtensionStateBadge tone={source.trusted ? 'ok' : 'none'}>{trustLabel(source.trusted)}</ExtensionStateBadge>
        {source.fetched && fetched && <span className="muted">{fetched}</span>}
      </div>
      <div className="settings-actions">
        <Button variant="plain" disabled={loading} onClick={() => void refreshSource(source.id)}>
          {loading ? 'Fetching…' : source.fetched ? 'Refresh' : 'Fetch Extensions'}
        </Button>
        {source.trusted && (
          <Button variant="plain" onClick={() => void forgetTrust(source.id)}>
            Forget Trust
          </Button>
        )}
        <Button variant="destructive" onClick={remove}>
          Remove
        </Button>
      </div>
      {error && <p className="error">{sentence(error)}</p>}
      {source.truncated && <p className="muted extension-warning">The source has more folders than Flint reads; the rest are ignored.</p>}
      {source.fetched && rows.length === 0 && <p className="muted settings-note">This source lists no extensions.</p>}
      {rows.map((row) => (
        <SourceCard key={row.entry.key} sourceId={source.id} sourceLabel={source.label} row={row} />
      ))}
    </CardContent></Card>
  )
}

function SourceCard({ sourceId: id, sourceLabel, row }: { sourceId: string; sourceLabel: string; row: SourceRow<SourceEntry> }) {
  const { entry } = row
  const busy = useSources((s) => s.busy.includes(`${id}\n${entry.key}`))
  const size = formatSize(entry.size)
  return (
    <Card className="extension-card"><CardContent>
      <div className="extension-head">
        <strong>{entry.name}</strong>
        <span className="muted">{entry.version}</span>
        {entry.publisher && <span className="muted">by {entry.publisher}</span>}
        <span className="muted">{entry.id}</span>
        <span className="muted">From {sourceLabel}</span>
        {size && <span className="muted">{size}</span>}
        <ExtensionStateBadge tone={row.refused || row.status === 'broken' ? 'bad' : row.status === 'installed' ? 'ok' : 'none'}>{rowStatusLabel(row)}</ExtensionStateBadge>
      </div>
      {entry.description && <p className="extension-description">{entry.description}</p>}
      {row.refused && <p className="error">{sentence(row.refused)}</p>}
      {entry.error && <p className="error">{sentence(entry.error)}</p>}
      {entry.program && (
        <p className="muted extension-warning">Permissions: {entry.permissionTexts.length ? entry.permissionTexts.join('; ') : 'none'}</p>
      )}
      <div className="settings-actions">
        {canInstall(row) && (
          <Button variant="plain" disabled={busy} onClick={() => void installFromSource(id, entry.key)}>
            {busy ? 'Working…' : installLabel(row, entry.version)}
          </Button>
        )}
        {(row.status === 'installed' || row.status === 'update' || row.status === 'newer') && !row.refused && (
          <Button variant="destructive" disabled={busy} onClick={() => void uninstallExtension(entry.id)}>
            Uninstall…
          </Button>
        )}
      </div>
    </CardContent></Card>
  )
}

function AddSource() {
  const extensions = useSettings((s) => s.settings.extensions)
  const update = useSettings((s) => s.update)
  const [open, setOpen] = useState(false)
  const [form, setForm] = useState<SourceForm>({ kind: 'repo', address: '', publicKey: '', name: '' })
  const [error, setError] = useState('')
  if (!open) {
    return (
      <div className="settings-actions">
        <Button variant="plain" onClick={() => setOpen(true)}>
          Add Source…
        </Button>
      </div>
    )
  }
  const set = (patch: Partial<SourceForm>) => {
    setForm((f) => ({ ...f, ...patch }))
    setError('')
  }
  const save = () => {
    const r = sourceFromForm(form, sourcesOf(extensions))
    if ('error' in r) return setError(r.error)
    update((s) => ({ extensions: withSources(s.extensions, [...sourcesOf(s.extensions), r.source]) }))
    setForm({ kind: 'repo', address: '', publicKey: '', name: '' })
    setOpen(false)
  }
  return (
    <Card className="extension-card"><CardContent>
      <div className="settings-row">
        <div className="settings-label">
          <span>Kind</span>
        </div>
        <div className="settings-control">
          <select aria-label="Kind of source" value={form.kind} onChange={(e) => set({ kind: e.target.value as SourceForm['kind'] })}>
            <option value="repo">GitHub repository</option>
            <option value="index">Signed index</option>
          </select>
        </div>
      </div>
      <div className="settings-row">
        <div className="settings-label">
          <span>{form.kind === 'repo' ? 'Repository' : 'Index address'}</span>
          <span className="muted">{form.kind === 'repo' ? 'owner/repo on github.com, one folder per extension.' : 'The https address of the index.json that flint-extindex built.'}</span>
        </div>
        <div className="settings-control">
          <Input aria-label="Address" value={form.address} placeholder={form.kind === 'repo' ? 'acme/flint-extensions' : 'https://extensions.acme.dev/index.json'} onChange={(e) => set({ address: e.target.value })} />
        </div>
      </div>
      {form.kind === 'index' && (
        <div className="settings-row">
          <div className="settings-label">
            <span>Public key</span>
            <span className="muted">The Ed25519 key (base64) the index is signed with: flint-extindex keygen prints it.</span>
          </div>
          <div className="settings-control">
            <Input aria-label="Public key" value={form.publicKey} onChange={(e) => set({ publicKey: e.target.value })} />
          </div>
        </div>
      )}
      <div className="settings-row">
        <div className="settings-label">
          <span>Name</span>
          <span className="muted">Optional: how Flint calls this source.</span>
        </div>
        <div className="settings-control">
          <Input aria-label="Name" value={form.name} onChange={(e) => set({ name: e.target.value })} />
        </div>
      </div>
      {error && <p className="error">{error}</p>}
      <div className="settings-actions">
        <Button variant="plain" onClick={save}>
          Add
        </Button>
        <Button variant="plain" onClick={() => setOpen(false)}>
          Cancel
        </Button>
      </div>
    </CardContent></Card>
  )
}
