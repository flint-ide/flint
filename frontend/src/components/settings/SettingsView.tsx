import { Suspense, useEffect, useMemo, useState } from 'react'
import type { SettingsPageRequest } from '../../store/editor'
import { useSettings } from '../../store/settings'
import { DEFAULT_SETTINGS, FONT_SIZE, LINE_HEIGHT, type FontSettings, type ThemeMode } from '../../lib/settings'
import { byOrder, useContributions } from '../../lib/contributions'
import { activeThemeId, customThemeFrom, groupThemes } from '../../lib/contributedThemes'
import { KeymapSection } from './KeymapSection'
import { AgentsSection } from './AgentsSection'
import { LanguageServersSection } from './LanguageServersSection'
import { DebuggerSection } from './DebuggerSection'
import { WatchSection } from './WatchSection'
import { WindowsSection } from './WindowsSection'
import * as SettingsAPI from '../../../bindings/flint/settingsapi'
import { showPage, type UnconfinedViewData } from '../../lib/windowsUnconfined'
import { McpServerSection } from './McpServerSection'
import { EditorAiSection } from './EditorAiSection'
import { UsageSection } from './UsageSection'
import { CISection } from './CISection'
import { AccountsSection } from './AccountsSection'
import { BackgroundTerminalsSection } from './BackgroundTerminalsSection'
import { MachinesSection } from './MachinesSection'
import { NumberField, Row, TextField } from './fields'
import { SettingsProblemBanner } from './SettingsFileNotes'
import { Select } from '../ui/Select'
import { openVSCodeImport } from '../../store/vscodeImport'
import { checkShell, formatShellArgs, parseShellArgs, shellArgsFieldValid } from '../../lib/terminalShell'
import { isMac } from '../../lib/platform'
import { Button, Segment, Switch } from '@flint-ide/ui'

type Section = 'windows' | 'appearance' | 'editor' | 'terminal' | 'machines' | 'accounts' | 'agents' | 'agentContext' | 'usage' | 'editorAi' | 'lsp' | 'debugger' | 'watch' | 'ci' | 'keymap' | 'import'

// Flint's own pages. Feature modules add theirs between them by order (lib/features.ts:
// TODO List 130, Updates 150), so keep the gaps.
const SECTIONS: { id: Section; label: string; order: number }[] = [
  { id: 'appearance', label: 'Appearance', order: 10 },
  { id: 'editor', label: 'Editor', order: 20 },
  { id: 'terminal', label: 'Terminal', order: 30 },
  { id: 'machines', label: 'Machines', order: 35 },
  { id: 'accounts', label: 'Accounts', order: 40 },
  { id: 'agents', label: 'Agents', order: 50 },
  { id: 'agentContext', label: 'Agent Context', order: 60 },
  { id: 'usage', label: 'Usage', order: 70 },
  { id: 'editorAi', label: 'AI in the Editor', order: 80 },
  { id: 'lsp', label: 'Language Servers', order: 90 },
  { id: 'debugger', label: 'Debugger', order: 95 },
  // Only Linux has something to set here (WatchSection).
  ...(isMac() ? [] : [{ id: 'watch' as const, label: 'File Watching', order: 100 }]),
  { id: 'ci', label: 'CI', order: 120 },
  { id: 'keymap', label: 'Keymap', order: 140 },
  { id: 'import', label: 'Import', order: 160 },
]

// Offered in the font pickers; any installed font can be typed instead.
const MONO_FONTS = ['JetBrains Mono', 'SF Mono', 'Menlo', 'Monaco', 'Fira Code', 'Cascadia Code', 'Source Code Pro', 'IBM Plex Mono', 'Courier New']

/** The Settings tab (⌘,). Every change applies and saves right away; page: a section asked for by openSettings. */
export function SettingsView({ active, page: asked }: { active: boolean; page?: SettingsPageRequest }) {
  const [section, setSection] = useState<string>(asked?.id ?? 'appearance')
  // Every request (a new nonce) shows its page, even one the user has since left.
  useEffect(() => {
    if (asked) setSection(asked.id)
  }, [asked?.id, asked?.nonce])
  const contributed = useContributions((s) => s.settingsPages)
  // Settings ▸ Windows is listed only on Windows, as Go decides (the switches
  // for running without a sandbox: lib/windowsUnconfined.ts).
  const [unconfined, setUnconfined] = useState<UnconfinedViewData | null>(null)
  const loadUnconfined = () => {
    SettingsAPI.UnconfinedView()
      .then((v) => setUnconfined(v))
      .catch(() => {})
  }
  useEffect(loadUnconfined, [])
  const windowsPage = showPage(unconfined) ? [{ id: 'windows', label: 'Windows', order: 150 }] : []
  const pages = useMemo(() => byOrder<{ id: string; label: string; order: number }>([...SECTIONS, ...windowsPage, ...contributed]), [contributed, unconfined?.applies])
  const page = contributed.find((p) => p.id === section)
  return (
    <div className="settings-view">
      <nav className="settings-nav" aria-label="Settings sections">
        {pages.map((s) => (
          <Button key={s.id} variant={section === s.id ? 'tint' : 'ghost'} size="sm" className="settings-nav-item" aria-current={section === s.id ? 'page' : undefined} onClick={() => setSection(s.id)}>
            {s.label}
          </Button>
        ))}
      </nav>
      <div className="settings-body">
        <SettingsProblemBanner />
        {section === 'appearance' && <AppearanceSection />}
        {section === 'editor' && <EditorSection />}
        {section === 'terminal' && <TerminalSection />}
        {section === 'machines' && <MachinesSection />}
        {section === 'accounts' && <AccountsSection />}
        {section === 'agents' && <AgentsSection />}
        {section === 'agentContext' && <McpServerSection />}
        {section === 'usage' && <UsageSection />}
        {section === 'editorAi' && <EditorAiSection />}
        {section === 'lsp' && <LanguageServersSection />}
        {section === 'debugger' && <DebuggerSection />}
        {section === 'watch' && <WatchSection />}
        {section === 'windows' && unconfined && showPage(unconfined) && <WindowsSection view={unconfined} onChanged={loadUnconfined} />}
        {section === 'ci' && <CISection />}
        {section === 'keymap' && <KeymapSection active={active} />}
        {section === 'import' && <ImportSection />}
        {page && (
          <Suspense fallback={null}>
            <page.component active={active} />
          </Suspense>
        )}
      </div>
    </div>
  )
}

function AppearanceSection() {
  const mode = useSettings((s) => s.settings.theme)
  const theme = useSettings((s) => s.theme)
  const custom = useSettings((s) => s.settings.customTheme)
  const update = useSettings((s) => s.update)
  const hasCustom = Object.keys(custom.colors).length + Object.keys(custom.terminal).length > 0
  const options: { value: ThemeMode; label: string }[] = [
    { value: 'dark', label: 'Dark' },
    { value: 'light', label: 'Light' },
    { value: 'system', label: 'System' },
    ...(hasCustom || mode === 'custom' ? [{ value: 'custom' as const, label: 'Custom' }] : []),
  ]
  const hint =
    mode === 'system' ? `Follows ${isMac() ? 'macOS' : 'the system'} (now ${theme})`
    : mode === 'custom' ? `${custom.name || 'Imported theme'} on the ${custom.base} palette`
    : undefined
  return (
    <section>
      <h2>Appearance</h2>
      <Row label="Theme" hint={hint}>
        <Segment size="sm" shape="rounded" aria-label="Theme" options={options} value={mode} onValueChange={(theme) => update({ theme: theme as ThemeMode })} />
      </Row>
      <ContributedThemeRow />
    </section>
  )
}

/** Color themes from extensions: choosing one makes it the custom theme. Hidden when there are none. */
function ContributedThemeRow() {
  const themes = useContributions((s) => s.themes)
  const active = useSettings((s) => activeThemeId(s.settings, themes))
  const update = useSettings((s) => s.update)
  if (themes.length === 0) return null
  const choose = (id: string) => {
    const t = themes.find((x) => x.id === id)
    if (t) update({ theme: 'custom', customTheme: customThemeFrom(t) })
  }
  return (
    <Row label="Color theme" hint="From your extensions (Settings ▸ Extensions). Chosen, it becomes the Custom theme, terminal colors included.">
      <Select
        value={active}
        placeholder="Choose a theme…"
        searchable={themes.length > 12}
        title="Color theme"
        options={groupThemes(themes).flatMap((g) => g.themes.map((t) => ({ value: t.id, label: t.label, hint: t.base, group: g.group })))}
        onChange={choose}
      />
    </Row>
  )
}

function EditorSection() {
  const editor = useSettings((s) => s.settings.editor)
  const autoSave = useSettings((s) => s.settings.autoSave)
  const update = useSettings((s) => s.update)
  return (
    <section>
      <h2>Editor</h2>
      <FontRows font={editor} defaults={DEFAULT_SETTINGS.editor} onChange={(f) => update({ editor: { ...editor, ...f } })} />
      <pre className="settings-preview editor-preview">{`func greet(name string) string {\n\treturn "Hello, " + name // 0O 1lI {}[]\n}`}</pre>
      <h3>Saving</h3>
      <Row label="Save files when Flint loses focus" hint="Modified files are written when you switch to another app.">
        <Switch checked={autoSave} onCheckedChange={(checked) => update({ autoSave: checked })} />
      </Row>
      <Row label="Format on save" hint="The file's language server formats it before each save (gofmt through gopls, rustfmt through rust-analyzer, …). Files without a formatter are saved as they are.">
        <Switch checked={editor.formatOnSave} onCheckedChange={(checked) => update({ editor: { ...editor, formatOnSave: checked } })} />
      </Row>
      <Row label="Organize imports on save" hint="The language server sorts the file's imports, adds missing ones and removes unused ones before each save, where it offers that.">
        <Switch checked={editor.organizeImportsOnSave} onCheckedChange={(checked) => update({ editor: { ...editor, organizeImportsOnSave: checked } })} />
      </Row>
      <h3>Finding your way</h3>
      <Row label="Breadcrumbs" hint="The type and function the cursor is in, in a line above the file. Click one to go to another next to it.">
        <Switch checked={editor.breadcrumbs} onCheckedChange={(checked) => update({ editor: { ...editor, breadcrumbs: checked } })} />
      </Row>
      <Row label="Sticky headers" hint="While you scroll through a long function or type, its first line stays at the top. Click it to go there.">
        <Switch checked={editor.stickyHeaders} onCheckedChange={(checked) => update({ editor: { ...editor, stickyHeaders: checked } })} />
      </Row>
      <h3>In the text</h3>
      <Row label="Semantic highlighting" hint="The language server refines the syntax colors: a type, a function or a package is colored as one wherever it is used.">
        <Switch checked={editor.semanticHighlighting} onCheckedChange={(checked) => update({ editor: { ...editor, semanticHighlighting: checked } })} />
      </Row>
      <Row label="Inlay hints" hint="The language server's hints inside the lines: parameter names at arguments, and the types of variables that don't state one.">
        <Switch checked={editor.inlayHints} onCheckedChange={(checked) => update({ editor: { ...editor, inlayHints: checked } })} />
      </Row>
      <Row label="Code lenses" hint="What the language server offers for a line, shown after it: run go generate, 3 references.">
        <Switch checked={editor.codeLens} onCheckedChange={(checked) => update({ editor: { ...editor, codeLens: checked } })} />
      </Row>
      <h3>Keys</h3>
      <Row label="Vim mode" hint={`Vim key bindings in every editor; :w saves, :q closes the tab. ${isMac() ? "A focused Vim editor keeps Vim's ⌃ keys (⌃R redo, not Run)" : 'A focused Vim editor keeps Ctrl+R, Ctrl+D, Ctrl+U, Ctrl+V, Ctrl+A, Ctrl+X and Ctrl+['}; other Flint shortcuts keep working.`}>
        <Switch checked={editor.vimMode} onCheckedChange={(checked) => update({ editor: { ...editor, vimMode: checked } })} />
      </Row>
    </section>
  )
}

function ImportSection() {
  return (
    <section>
      <h2>Import</h2>
      <p className="muted settings-note">
        Bring your fonts, auto-save, keyboard shortcuts, color theme and Vim extension over from Visual Studio Code, Cursor or VSCodium. You see
        everything that would change, and what is skipped and why, before anything is saved.
      </p>
      <div className="settings-actions">
        <Button variant="plain" onClick={() => void openVSCodeImport()}>Import from VS Code…</Button>
      </div>
    </section>
  )
}

function TerminalSection() {
  const terminal = useSettings((s) => s.settings.terminal)
  const update = useSettings((s) => s.update)
  return (
    <section>
      <h2>Terminal</h2>
      <FontRows font={terminal} defaults={DEFAULT_SETTINGS.terminal} onChange={(f) => update({ terminal: { ...terminal, ...f } })} />
      <p className="muted settings-note">Applies to terminals and run consoles (one point smaller there).</p>
      <Row label="Shell" hint="The program new terminals start: a path or a name such as pwsh. Automatic: your login shell, or PowerShell on Windows.">
        <TextField
          value={terminal.shell}
          placeholder="Automatic"
          valid={(v) => checkShell(v.trim()) === ''}
          onCommit={(v) => update({ terminal: { ...terminal, shell: v.trim(), shellArgs: v.trim() ? terminal.shellArgs : [] } })}
        />
      </Row>
      <Row label="Arguments" hint="Empty: the usual ones for that shell (-l, -NoLogo). Needs a shell.">
        <TextField
          value={formatShellArgs(terminal.shellArgs)}
          placeholder="Default"
          valid={(v) => shellArgsFieldValid(terminal.shell, v)}
          onCommit={(v) => update({ terminal: { ...terminal, shellArgs: parseShellArgs(v) } })}
        />
      </Row>
      <p className="muted settings-note">Applies to terminals opened from now on.</p>
      <BackgroundTerminalsSection />
    </section>
  )
}

/** Family, size and line height of a monospace font. */
function FontRows({ font, defaults, onChange }: { font: FontSettings; defaults: FontSettings; onChange: (f: FontSettings) => void }) {
  const isDefault = font.fontFamily === defaults.fontFamily && font.fontSize === defaults.fontSize && font.lineHeight === defaults.lineHeight
  return (
    <>
      <Row label="Font family" hint="A CSS font list; the first installed font is used.">
        <TextField
          value={font.fontFamily}
          list="settings-mono-fonts"
          valid={(v) => v.trim() !== '' && !/[;{}<>\\]/.test(v)}
          onCommit={(v) => onChange({ ...font, fontFamily: v.trim() })}
        />
        <datalist id="settings-mono-fonts">
          {MONO_FONTS.map((f) => <option key={f} value={f} />)}
        </datalist>
      </Row>
      <Row label="Font size">
        <NumberField value={font.fontSize} min={FONT_SIZE.min} max={FONT_SIZE.max} step={1} suffix="px" onCommit={(v) => onChange({ ...font, fontSize: Math.round(v) })} />
      </Row>
      <Row label="Line height">
        <NumberField value={font.lineHeight} min={LINE_HEIGHT.min} max={LINE_HEIGHT.max} step={0.05} onCommit={(v) => onChange({ ...font, lineHeight: Math.round(v * 100) / 100 })} />
      </Row>
      <div className="settings-actions">
        <Button variant="plain"
          disabled={isDefault}
          onClick={() => onChange({ fontFamily: defaults.fontFamily, fontSize: defaults.fontSize, lineHeight: defaults.lineHeight })}
        >
          Reset to Defaults
        </Button>
      </div>
    </>
  )
}
