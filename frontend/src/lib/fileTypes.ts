// The file types Flint knows a language for (Go: lsp.FileTypes): Flint's own
// languages, the user's custom language servers and the extensions' languages.
// Go decides which language owns a file type; this table only mirrors that
// answer, so the editor attaches the language-server client to every file
// whose language has a server.

export interface FileType {
  readonly language: string
  readonly label: string
  /** Lower-case with the dot. */
  readonly extensions?: readonly string[] | null
  /** Exact file names. */
  readonly filenames?: readonly string[] | null
  /** A language server exists for the language. */
  readonly server: boolean
  /** One of Flint's own languages, which win over the others. */
  readonly builtin?: boolean
  /** Extension or file name to the id extension tools know it by, where that isn't `language`. */
  readonly toolLanguages?: { readonly [key: string]: string | undefined } | null
}

export interface FileKind {
  readonly language: string
  readonly label: string
  readonly server: boolean
  /** The id an extension's debugger, test runner and decorations use ("c" for C files in "cpp"). */
  readonly toolLanguage: string
}

let table: readonly FileType[] = []

/** Replaces the table (an empty one until Go answers). */
export function setFileTypes(list: readonly FileType[] | null | undefined): void {
  table = list ?? []
}

/** Whether two answers from Go describe the same table. */
export function sameFileTypes(a: readonly FileType[] | null | undefined, b: readonly FileType[] | null | undefined): boolean {
  return JSON.stringify(a ?? []) === JSON.stringify(b ?? [])
}

/** The table in use (for comparing with a new answer). */
export const currentFileTypes = (): readonly FileType[] => table

function find(list: readonly FileType[], base: string, ext: string): FileType | undefined {
  return (
    list.find((t) => t.filenames?.includes(base)) ??
    (ext ? list.find((t) => t.extensions?.includes(ext)) : undefined)
  )
}

/**
 * The language of a path with the same precedence as Go: Flint's own
 * languages first, then the rest in list order; within a group an exact file
 * name before an extension, and extensions regardless of case.
 */
export function fileTypeFor(path: string): FileKind | undefined {
  const base = path.slice(path.lastIndexOf('/') + 1)
  const dot = base.lastIndexOf('.')
  const ext = dot > 0 ? base.slice(dot).toLowerCase() : ''
  const hit =
    find(table.filter((t) => t.builtin), base, ext) ?? find(table.filter((t) => !t.builtin), base, ext)
  if (!hit) return undefined
  const tool = hit.toolLanguages?.[base] ?? hit.toolLanguages?.[ext]
  return { language: hit.language, label: hit.label, server: hit.server, toolLanguage: tool ?? hit.language }
}
