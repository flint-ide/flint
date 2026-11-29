// settings.json as a file the user may edit outside Flint (docs/design/settings-reload.md):
// the texts for a file that cannot be applied, a refused save and values that
// need a restart. Pure, so they are tested without the store.

/** Why settings.json cannot be applied (Go's settings.Problem). */
export interface SettingsProblem {
  key: string
  line: number
  column: number
  message: string
}

/** A value saved but read once (Go's SettingsRestart). */
export interface RestartNote {
  key: string
  when: string
}

/** The problem as Go's Problem.Error says it: key or position, then why. */
export function problemText(p: SettingsProblem): string {
  if (p.line > 0) return `line ${p.line}, column ${p.column}: ${p.message}`
  return p.key ? `${p.key}: ${p.message}` : p.message
}

/** The banner's and the toast's sentence for a file that was not applied. */
export function notAppliedText(p: SettingsProblem): string {
  return `settings.json was not applied: ${problemText(p)}. Flint keeps the previous settings.`
}

/** A save refused because settings.json changed outside Flint (ErrSettingsChanged). */
export const isSettingsConflict = (message: string): boolean => message.includes('settings-changed:')

/** A save refused because settings.json cannot be applied (errSettingsInvalid). */
export const isSettingsInvalid = (message: string): boolean => message.includes('settings-invalid:')

/** The toast after a refused save; keys are what the user changed in the tab. */
export function conflictText(keys: string[]): string {
  const what = keys.length > 0 ? `your change to ${keys.join(', ')}` : 'your change'
  return `settings.json was changed outside Flint, so ${what} was not saved. The Settings tab now shows the file; make the change again.`
}

/** The top-level keys whose values differ between two settings objects, sorted. */
export function changedKeys(a: Record<string, unknown>, b: Record<string, unknown>): string[] {
  const keys = new Set([...Object.keys(a), ...Object.keys(b)])
  return [...keys].filter((k) => !sameValue(a[k], b[k])).sort()
}

function sameValue(a: unknown, b: unknown): boolean {
  if (a === b) return true
  if (typeof a !== 'object' || typeof b !== 'object' || a === null || b === null) return false
  if (Array.isArray(a) !== Array.isArray(b)) return false
  const ka = Object.keys(a)
  const kb = Object.keys(b)
  if (ka.length !== kb.length) return false
  return ka.every((k) => Object.prototype.hasOwnProperty.call(b, k) && sameValue((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]))
}

/** The note next to a field whose value is saved but not in use yet ("" when it is in use). */
export function restartText(restart: readonly RestartNote[], key: string): string {
  const note = restart.find((r) => r.key === key)
  if (!note) return ''
  return note.when === 'after restart' ? 'Takes effect after restart' : `Takes effect ${note.when}`
}

/** The toast's addition after an external edit changed values read once. */
export function restartToast(restart: readonly RestartNote[]): string {
  return restart.map((r) => `${r.key} takes effect ${r.when}.`).join(' ')
}
