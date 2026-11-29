// Custom language servers ("customLanguageServers" in settings.json; Go:
// internal/settings/customlanguages.go). Go validates every value; these
// helpers shape what Settings edits.

export interface CustomLanguageServer {
  /** Id such as 'elixir'. */
  language: string
  /** Name for messages; '' uses the id capitalized. */
  label: string
  /** LSP languageId; '' uses the id. */
  languageId: string
  /** File types with the dot ('.ex'). */
  extensions: string[]
  /** Exact file names ('mix.lock'). */
  filenames: string[]
  /** A command on the login PATH or an absolute path. */
  command: string
  args: string[]
}

/** The verdict on one entry (Go: settings.CustomLanguageCheck). */
export interface CustomLanguageCheck {
  error: string
  note: string
}

/** Same limit as Go's settings (MaxCustomLanguageServers). */
export const MAX_CUSTOM_LANGUAGE_SERVERS = 16

export const EMPTY_CUSTOM_SERVER: CustomLanguageServer = Object.freeze({
  language: '',
  label: '',
  languageId: '',
  extensions: Object.freeze([]) as unknown as string[],
  filenames: Object.freeze([]) as unknown as string[],
  command: '',
  args: Object.freeze([]) as unknown as string[],
})

const isObject = (v: unknown): v is Record<string, unknown> => typeof v === 'object' && v !== null && !Array.isArray(v)
const str = (v: unknown): string => (typeof v === 'string' ? v : '')
const strings = (v: unknown): string[] => (Array.isArray(v) ? v.filter((a): a is string => typeof a === 'string') : [])

/** Custom language servers from untrusted JSON: wrong types are dropped, and entries without an id or command with them. */
export function coerceCustomLanguageServers(v: unknown): CustomLanguageServer[] {
  if (!Array.isArray(v)) return []
  return v.filter(isObject).flatMap((c): CustomLanguageServer[] => {
    const entry = {
      language: str(c.language),
      label: str(c.label),
      languageId: str(c.languageId),
      extensions: strings(c.extensions),
      filenames: strings(c.filenames),
      command: str(c.command),
      args: strings(c.args),
    }
    return entry.language && entry.command ? [entry] : []
  })
}

/** The list with entry i changed. */
export function withEntry(list: readonly CustomLanguageServer[], i: number, change: Partial<CustomLanguageServer>): CustomLanguageServer[] {
  return list.map((c, j) => (j === i ? { ...c, ...change } : c))
}

/** The list without entry i. */
export function withoutEntry(list: readonly CustomLanguageServer[], i: number): CustomLanguageServer[] {
  return list.filter((_, j) => j !== i)
}

/** A one-per-line field as a list: trimmed, empty lines dropped. */
export function parseLines(text: string): string[] {
  return text.split('\n').map((l) => l.trim()).filter(Boolean)
}

/** A list as a one-per-line field. */
export function formatLines(list: readonly string[] | null | undefined): string {
  return (list ?? []).join('\n')
}
