import { Button, Card, CardContent, Checkbox } from '@flint-ide/ui'
import { useEffect, useState } from 'react'
import * as API from '../../../bindings/flint/internal/features/extensions/api'
import { errorMessage } from '../../api/backend'
import { useSettings } from '../../store/settings'
import { decorationSetEnabled, extensionEnabled, sandboxRequired, toolsOffered, withDecorationSet, withFlag, withSandboxRequired } from './settings'
import { installFromFolder, loadExtensions, restartExtension, uninstallExtension, useExtensions, type Info } from './store'
import { themeContributions, type ExtensionInfo } from './model'
import { activeThemeId, customThemeFrom } from '../../lib/contributedThemes'
import { useContributions } from '../../lib/contributions'
import type { ThemeContribution } from '../../lib/features'
import { Row } from '../../components/settings/fields'
import { BuiltinExtensions } from './BuiltinExtensions'
import { CatalogSection } from './CatalogSection'
import { IndexSection } from './IndexSection'
import { SourcesSection } from './SourcesSection'
import { originLabel } from './sourcesModel'
import { useSources } from './sourcesStore'
import { ExtensionStateBadge } from './ExtensionStateBadge'
import { installFromIndex, useIndex } from './indexStore'
import { availableUpdates } from './indexModel'

const STATE_LABELS: Record<string, string> = {
  invalid: 'Broken',
  disabled: 'Off',
  stopped: 'Not running',
  starting: 'Starting…',
  running: 'Running',
  crashed: 'Crashed (starts again when used)',
  failed: 'Stopped after repeated crashes',
}

/** Settings ▸ Extensions: what is installed, its permissions and state, and the switches. */
export function ExtensionsSection() {
  const list = useExtensions((s) => s.list)
  const loaded = useExtensions((s) => s.loaded)
  const extensions = useSettings((s) => s.settings.extensions)
  const update = useSettings((s) => s.update)
  useEffect(() => void loadExtensions(), [])
  return (
    <section>
      <h2>Extensions</h2>
      <p className="muted settings-note">
        Extensions add color themes, or are programs that add commands, panels, settings, status bar items and agent tools. Flint draws everything they
        show and checks every request against the permissions they declare. A program that declares a sandbox is confined by the operating system to
        the files and network access shown on its card; one that doesn't runs with your user's permissions. Install only ones you trust. One starts
        when you first use it and stops after five idle minutes. A theme-only extension has no program and runs no code.
      </p>
      <Row
        label="Only run sandboxed extensions"
        hint="Extensions whose program would run unconfined (no sandbox declared, or none on this system) stay installed but are not started."
      >
        <Checkbox
          checked={sandboxRequired(extensions)}
          onCheckedChange={(checked) => update((s) => ({ extensions: withSandboxRequired(s.extensions, checked) }))}
        />
      </Row>
      <div className="settings-actions">
        <Button variant="plain" onClick={() => void installFromFolder()}>Install from Folder…</Button>
        <Button variant="plain" onClick={() => void loadExtensions(true)}>Reload Installed</Button>
      </div>
      <BuiltinExtensions />
      <IndexSection />
      <CatalogSection />
      <SourcesSection />
      <h3>Installed</h3>
      {loaded && list.length === 0 && <p className="muted settings-note">No extensions installed.</p>}
      {list.map((info) => (
        <ExtensionCard key={info.id} info={info} />
      ))}
    </section>
  )
}

function ExtensionCard({ info }: { info: Info }) {
  const extensions = useSettings((s) => s.settings.extensions)
  const update = useSettings((s) => s.update)
  const conflicts = useExtensions((s) => s.conflicts[info.id])
  const [log, setLog] = useState<string | null>(null)
  // A newer version in the signed index, once the user fetched it (IndexSection).
  const newer = useIndex((s) => availableUpdates(s.status?.entries ?? [], [info]).get(info.id))
  const updating = useIndex((s) => s.busy.includes(info.id))
  const origin = useSources((s) => originLabel(s.origins, info.id))
  const showLog = () =>
    API.Log(info.id).then(
      (text) => setLog(text || '(empty)'),
      (err: unknown) => setLog(errorMessage(err)),
    )
  const enabled = extensionEnabled(extensions, info.id)
  const broken = info.state === 'invalid'
  return (
    <Card className="extension-card"><CardContent>
      <div className="extension-head">
        <label className="extension-toggle" title={enabled ? 'Turn off' : 'Turn on'}>
          <Checkbox
            checked={enabled}
            disabled={broken}
            onCheckedChange={(checked) => update((s) => ({ extensions: withFlag(s.extensions, 'enabled', info.id, checked) }))}
          />
          <strong>{info.name}</strong>
        </label>
        {info.version && <span className="muted">{info.version}</span>}
        {info.publisher && <span className="muted">by {info.publisher}</span>}
        <span className="muted">{info.id}</span>
        {origin && <span className="muted">{origin}</span>}
        <ExtensionStateBadge tone={info.state === 'running' ? 'ok' : ['invalid', 'crashed', 'failed'].includes(info.state) ? 'bad' : 'none'}>{STATE_LABELS[info.state] ?? info.state}</ExtensionStateBadge>
      </div>
      {info.description && <p className="extension-description">{info.description}</p>}
      {info.error && <p className="error">{info.error}</p>}
      {[...info.warnings, ...(conflicts ?? [])].map((w) => (
        <p key={w} className="muted extension-warning">{w}</p>
      ))}
      {!broken && (
        <dl className="extension-facts">
          <dt>Program</dt>
          <dd>
            {info.program ? (
              <>
                <code>{info.program}</code> in <code>{info.dir}</code>
                {info.runsAtStartup ? ' (starts with Flint)' : ''}
              </>
            ) : (
              <>
                None: it only adds data and runs no code (<code>{info.dir}</code>)
              </>
            )}
          </dd>
          {info.themes.length > 0 && (
            <>
              <dt>Color themes</dt>
              <dd>
                <ExtensionThemes themes={themeContributions(info as ExtensionInfo)} />
              </dd>
            </>
          )}
          {(info.languages?.length ?? 0) > 0 && (
            <>
              <dt>Languages</dt>
              <dd>
                {info.languages.map((l) => (
                  <div key={l.id}>
                    {l.label} <span className="muted">({[...(l.extensions ?? []), ...(l.filenames ?? [])].join(', ')})</span>
                    {l.server && (
                      <div className="muted">
                        Language server: <code>{l.server.candidates.map((c) => c.join(' ')).join(' | ')}</code> (in trusted folders)
                      </div>
                    )}
                  </div>
                ))}
              </dd>
            </>
          )}
          {(info.debuggers?.length ?? 0) > 0 && (
            <>
              <dt>Debuggers</dt>
              <dd>
                {info.debuggers.map((d) => (
                  <div key={d.type}>
                    {d.label} <span className="muted">(for {(d.languages ?? []).join(', ')} files)</span>
                    {d.adapter && (
                      <div className="muted">
                        Runs the first one installed: <code>{d.adapter.candidates.map((c) => c.join(' ')).join(' | ')}</code> (in trusted folders)
                        {d.adapter.install && <> · install with <code>{d.adapter.install}</code></>}
                      </div>
                    )}
                  </div>
                ))}
              </dd>
            </>
          )}
          {(info.testRunners?.length ?? 0) > 0 && (
            <>
              <dt>Test runners</dt>
              <dd>
                {info.testRunners.map((r) => (
                  <div key={r.id}>
                    {r.label} <span className="muted">(for {(r.languages ?? []).join(', ')} files)</span>
                    <div className="muted">
                      Runs: <code>{(r.command ?? []).join(' ')}</code> (in trusted folders)
                    </div>
                  </div>
                ))}
              </dd>
            </>
          )}
          {(info.decorationSets?.length ?? 0) > 0 && (
            <>
              <dt>Editor decorations</dt>
              <dd>
                {info.decorationSets.map((set) => (
                  <label key={set.id} className="extension-decoration-set">
                    <Checkbox
                      checked={decorationSetEnabled(extensions, set.id, set.default)}
                      onCheckedChange={(checked) => update((s) => ({ extensions: withDecorationSet(s.extensions, set.id, checked, set.default) }))}
                    />{' '}
                    {set.title}{' '}
                    <span className="muted">
                      (in {set.files} files{set.unsavedText ? '; sees their text as you type, unsaved edits included' : ''})
                    </span>
                  </label>
                ))}
                <div className="muted">It starts when a matching file in a trusted folder is opened, and keeps running while one is open.</div>
              </dd>
            </>
          )}
          <dt>Permissions</dt>
          <dd>{info.permissionTexts.length ? info.permissionTexts.map((p) => <div key={p}>{p}</div>) : 'None'}</dd>
          {info.program && info.sandbox && (
            <>
              <dt>Sandbox</dt>
              <dd>
                <div className={info.sandbox.state === 'sandboxed' ? '' : 'extension-unsandboxed'}>{info.sandbox.summary}</div>
                {info.sandbox.details.map((d) => (
                  <div key={d} className="muted">{d}</div>
                ))}
              </dd>
            </>
          )}
          {info.agentTools.length > 0 && (
            <>
              <dt>Agent tools</dt>
              <dd>
                <label>
                  <Checkbox
                    checked={toolsOffered(extensions, info.id)}
                    onCheckedChange={(checked) => update((s) => ({ extensions: withFlag(s.extensions, 'agentTools', info.id, checked) }))}
                  />{' '}
                  Offer to agents (in trusted folders, when Settings ▸ Agent Context is on)
                </label>
                {info.agentTools.map((t) => (
                  <div key={t.name} className="muted">
                    <code>{t.agentName || t.name}</code> {t.acts ? <strong>Acts (Flint asks you before each call). </strong> : 'Read-only. '}
                    {t.description}
                  </div>
                ))}
              </dd>
            </>
          )}
        </dl>
      )}
      <div className="settings-actions">
        {newer && (
          <Button variant="plain" disabled={updating} onClick={() => void installFromIndex(info.id)}>
            {updating ? 'Downloading…' : `Update to ${newer}…`}
          </Button>
        )}
        <Button variant="plain" onClick={() => (log === null ? void showLog() : setLog(null))}>{log === null ? 'Show Log' : 'Hide Log'}</Button>
        {log !== null && <Button variant="plain" onClick={() => void showLog()}>Refresh Log</Button>}
        {(info.state === 'failed' || info.state === 'crashed') && <Button variant="plain" onClick={() => void restartExtension(info.id)}>Restart</Button>}
        <Button variant="destructive" onClick={() => void uninstallExtension(info.id)}>Uninstall…</Button>
      </div>
      {log !== null && <pre className="extension-log">{log}</pre>}
    </CardContent></Card>
  )
}

const SWATCHES = ['--bg-editor', '--fg', '--accent', '--syn-keyword', '--syn-string']

/** One button per theme: choosing it makes it the custom theme (Settings ▸ Appearance). */
function ExtensionThemes({ themes }: { themes: readonly ThemeContribution[] }) {
  const all = useContributions((s) => s.themes)
  const active = useSettings((s) => activeThemeId(s.settings, all))
  const update = useSettings((s) => s.update)
  return (
    <div className="extension-themes">
      {themes.map((t) => (
        <Button key={t.id} variant={active === t.id ? 'primary' : 'plain'} aria-pressed={active === t.id} onClick={() => update({ theme: 'custom', customTheme: customThemeFrom(t) })}>
          <span className="theme-swatches" aria-hidden="true">
            {SWATCHES.filter((v) => t.colors[v]).map((v) => (
              <span key={v} className="theme-swatch" style={{ background: t.colors[v] }} />
            ))}
          </span>
          {active === t.id ? `${t.label} (in use)` : `Use ${t.label}`}
        </Button>
      ))}
    </div>
  )
}
