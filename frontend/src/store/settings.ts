// User settings (settings.json via SettingsAPI), applied live: the theme and editor
// fonts as attributes/variables on <html>, terminal fonts by the xterm views
// (useTerminalSettings), editors by lib/editorSetup, shortcuts by lib/commands.
//
// The last settings are cached in localStorage and applied when this module loads,
// before React's first paint, so a light theme doesn't flash dark on startup; the
// backend's copy replaces them a moment later. Sections of feature modules
// (lib/settingsSections.ts) are registered after this module loaded and are
// filled in from the same JSON then.
//
// settings.json may also be edited outside Flint: the backend applies a valid
// edit and sends settings:changed, or keeps its values and sends
// settings:problem (docs/design/settings-reload.md). A save carries the
// revision it was based on and is refused when the file changed since.
import { createStore } from '../lib/store'
import * as SettingsAPI from '../../bindings/flint/settingsapi'
import { coerceSettings, editorCssVars, resolveTheme, themeCssVars, type AppSettings, type ResolvedTheme } from '../lib/settings'
import { onSectionsChanged } from '../lib/settingsSections'
import { setKeyOverrides } from '../lib/commands'
import { errorMessage } from '../api/backend'
import { EventsOn } from '../wails/runtime'
import {
  changedKeys,
  conflictText,
  isSettingsConflict,
  isSettingsInvalid,
  notAppliedText,
  restartToast,
  type RestartNote,
  type SettingsProblem,
} from '../lib/settingsFile'
import { withoutWindows } from '../lib/windowsUnconfined'
import { showToast } from './dialog'
import { saveTab, useEditor } from './editor'

const CACHE_KEY = 'flint.settings'
const SAVE_DELAY_MS = 300 // typing a font size saves once

interface SettingsState {
  settings: AppSettings
  /** The backend's settings arrived (until then: the cached copy). */
  loaded: boolean
  /** macOS appearance, for the System theme. */
  systemDark: boolean
  /** The palette in use. */
  theme: ResolvedTheme
  /** The revision of settings.json the settings came from; a save is based on it. */
  revision: string
  /** Why settings.json on disk cannot be applied; null when it can. */
  problem: SettingsProblem | null
  /** Values saved but not in use yet (read once). */
  restart: RestartNote[]
  /** Applies a change right away and saves it shortly after. */
  update: (change: Partial<AppSettings> | ((s: AppSettings) => Partial<AppSettings>)) => void
}

const darkQuery = typeof window !== 'undefined' && window.matchMedia ? window.matchMedia('(prefers-color-scheme: dark)') : null
// The JSON the settings were last coerced from: sections registered later read their key from it.
let lastRaw: unknown = readRawCache()
const initial = coerceSettings(lastRaw)
const initialDark = darkQuery?.matches ?? true

export const useSettings = createStore<SettingsState>((set, get) => ({
  settings: initial,
  loaded: false,
  systemDark: initialDark,
  theme: resolved(initial, initialDark),
  revision: '',
  problem: null,
  restart: [],

  update: (change) => {
    const prev = get().settings
    const settings = { ...prev, ...(typeof change === 'function' ? change(prev) : change) }
    set({ settings, theme: resolved(settings, get().systemDark) })
    scheduleSave()
  },
}))

/** The palette in use for these settings. */
function resolved(s: AppSettings, systemDark: boolean): ResolvedTheme {
  return resolveTheme(s.theme, systemDark, s.customTheme.base)
}

/**
 * Takes settings the backend just saved by another path (Import from VS Code):
 * pending edits are written first by the caller (flushSettings).
 */
export function replaceSettings(saved: unknown): void {
  lastRaw = saved
  const settings = coerceSettings(saved)
  lastSaved = settings
  writeCache(settings)
  useSettings.setState((s) => ({ settings, theme: resolved(settings, s.systemDark) }))
}

/** The backend's view of settings.json (Go's SettingsView). */
interface SettingsView {
  settings: unknown
  revision: string
  problem: SettingsProblem | null
  restart: RestartNote[] | null
  origin: string
}

/** Fetches the settings from the backend (at startup, and after a refused save). */
export async function loadSettings(): Promise<void> {
  try {
    const view = (await SettingsAPI.Load()) as SettingsView
    replaceSettings(view.settings)
    useSettings.setState({ loaded: true, revision: view.revision, restart: view.restart ?? [] })
    setProblem(view.problem)
  } catch (err) {
    useSettings.setState({ loaded: true })
    showToast(`Settings not loaded: ${errorMessage(err)}`, 'error')
  }
}

// ---------- settings.json edited outside Flint ----------

// Counts the settings replaced from outside the tab, so a save queued before
// one of them is refused instead of writing over it.
let externalSeq = 0
// The last problem toasted, so each is shown once.
let lastProblemShown = ''

/** Follows settings.json edited outside Flint; returns the unsubscribe function. */
export function subscribeSettingsFile(): () => void {
  const offChanged = EventsOn('settings:changed', (view: SettingsView) => settingsChanged(view))
  const offProblem = EventsOn('settings:problem', (view: SettingsView) => setProblem(view.problem))
  return () => {
    offChanged()
    offProblem()
  }
}

/** New settings applied by the backend (exported for tests). */
export function settingsChanged(view: SettingsView): void {
  const restart = view.restart ?? []
  if (view.origin === 'ui') {
    // This tab's own save: its result brings the revision.
    useSettings.setState({ restart, problem: null })
    lastProblemShown = ''
    return
  }
  // A pending edit is not dropped: its save is refused and names what it changed.
  if (saveTimer !== undefined) return
  externalSeq++
  const before = useSettings.getState().restart
  replaceSettings(view.settings)
  useSettings.setState({ revision: view.revision, restart, problem: null })
  lastProblemShown = ''
  const later = restart.filter((r) => !before.some((b) => b.key === r.key))
  if (view.origin === 'file' && later.length > 0) showToast(restartToast(later), 'info')
}

/** The problem of settings.json on disk; toasted once per distinct problem. */
function setProblem(problem: SettingsProblem | null): void {
  useSettings.setState({ problem })
  if (!problem) return
  const text = notAppliedText(problem)
  if (text !== lastProblemShown) {
    lastProblemShown = text
    showToast(text, 'error')
  }
}

/** settings.json's path, for "Open settings.json". */
export const settingsFilePath = (): Promise<string> => SettingsAPI.FilePath()

// ---------- saving ----------

let lastSaved: AppSettings = initial
let saveTimer: ReturnType<typeof setTimeout> | undefined
let saving: Promise<void> = Promise.resolve()

function scheduleSave(): void {
  clearTimeout(saveTimer)
  saveTimer = setTimeout(() => void flushSettings(), SAVE_DELAY_MS)
}

/** Writes pending changes now (quitting). */
export function flushSettings(): Promise<void> {
  if (saveTimer === undefined) return saving
  clearTimeout(saveTimer)
  saveTimer = undefined
  const next = useSettings.getState().settings
  const seq = externalSeq
  saving = saving.then(async () => {
    try {
      if (seq !== externalSeq) throw new Error('settings-changed: replaced while this save waited')
      // The Windows switches change only through AllowUnconfined: never sent.
      const view = (await SettingsAPI.Save(withoutWindows(next) as unknown as Parameters<typeof SettingsAPI.Save>[0], useSettings.getState().revision)) as SettingsView
      lastSaved = next
      writeCache(next)
      useSettings.setState({ revision: view.revision, restart: view.restart ?? [], problem: null })
    } catch (err) {
      const message = errorMessage(err)
      if (isSettingsConflict(message)) {
        // Edited outside Flint since the tab loaded: show the file, say what was not saved.
        const keys = changedKeys(next as unknown as Record<string, unknown>, lastSaved as unknown as Record<string, unknown>)
        await loadSettings()
        showToast(conflictText(keys), 'error')
        return
      }
      const problem = useSettings.getState().problem
      showToast(isSettingsInvalid(message) && problem ? `${notAppliedText(problem)} Fix the file first.` : `Settings not saved: ${message}`, 'error')
      // Back to what is on disk, unless the user changed something meanwhile.
      if (useSettings.getState().settings === next) {
        useSettings.setState((s) => ({ settings: lastSaved, theme: resolved(lastSaved, s.systemDark) }))
      }
    }
  })
  return saving
}

function readRawCache(): unknown {
  try {
    const raw = localStorage.getItem(CACHE_KEY)
    return raw ? JSON.parse(raw) : {}
  } catch {
    return {}
  }
}

function writeCache(s: AppSettings): void {
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify(s))
  } catch {
    // Storage blocked: the next start just paints with defaults first.
  }
}

// ---------- applying ----------

// Custom theme variables set on :root, removed again when the theme changes.
let customVars: string[] = []

function applyToDocument(s: AppSettings, theme: ResolvedTheme): void {
  const root = document.documentElement
  root.dataset.theme = theme
  root.classList.toggle('dark', theme === 'dark') // WunderUI's dark tokens (ui/css/wunderui.css)
  for (const [name, value] of Object.entries(editorCssVars(s))) root.style.setProperty(name, value)
  const custom = themeCssVars(s)
  for (const name of customVars) if (!(name in custom)) root.style.removeProperty(name)
  for (const [name, value] of Object.entries(custom)) root.style.setProperty(name, value)
  customVars = Object.keys(custom)
}

// Newly registered sections get their values from the last JSON; keys already in the state stay.
onSectionsChanged(() => {
  const prev = useSettings.getState().settings
  const settings = { ...coerceSettings(lastRaw), ...prev }
  if (lastSaved === prev) lastSaved = settings
  useSettings.setState({ settings })
})

if (typeof document !== 'undefined') {
  applyToDocument(initial, useSettings.getState().theme)
  setKeyOverrides(initial.keymap)
  useSettings.subscribe((s, prev) => {
    if (s.settings !== prev.settings || s.theme !== prev.theme) applyToDocument(s.settings, s.theme)
    if (s.settings.keymap !== prev.settings.keymap) setKeyOverrides(s.settings.keymap)
  })
  // NSApp's appearance drives prefers-color-scheme: the system's in System mode.
  darkQuery?.addEventListener('change', (e) =>
    useSettings.setState((s) => ({ systemDark: e.matches, theme: resolved(s.settings, e.matches) })),
  )
}

/** Saves modified files when the window loses focus, if the setting is on. */
export function subscribeAutoSave(): () => void {
  const onBlur = () => {
    if (!useSettings.getState().settings.autoSave) return
    for (const tab of useEditor.getState().tabs) {
      if ((tab.kind === 'file' || tab.kind === 'remote-file') && tab.dirty) void saveTab(tab.id)
    }
  }
  window.addEventListener('blur', onBlur)
  return () => window.removeEventListener('blur', onBlur)
}
