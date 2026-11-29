// A file no language serves: the language-server status message, and the
// extension Flint suggests for it. Go decides (lsp.Explain reads the default
// extensions catalog already cached on this machine, never the network); this
// file only turns its answer into what the status bar shows and does. The
// suggestion never installs anything: its action opens the extension in
// Settings ▸ Extensions, where the normal install flow asks for permission.

/** What lsp.Explain returns (lsp.Status). */
export interface ExplainedStatus {
  readonly state?: string
  readonly message?: string
  /** Id of the extension that adds a language for this file, such as "flint.cpp". */
  readonly extension?: string
  readonly extensionName?: string
}

export interface ExtensionSuggestion {
  /** The extension to open in Settings ▸ Extensions. */
  readonly extension: string
  readonly name: string
  /** "Install the C and C++ extension (flint.cpp) for completion and go to definition". */
  readonly message: string
  /** The status bar item's text. */
  readonly label: string
  /** The action's text. */
  readonly action: string
}

/** The suggestion in a status, or undefined when Go found none (no cached catalog, or no extension for the file type). */
export function suggestionOf(status: ExplainedStatus | null | undefined): ExtensionSuggestion | undefined {
  const id = status?.extension
  if (!id) return undefined
  const name = status.extensionName || id
  return {
    extension: id,
    name,
    message: status.message || `Install the ${name} extension (${id}) for completion and go to definition`,
    label: `Get ${name}`,
    action: `Open ${name} in Extensions`,
  }
}

/** The element id of an extension's card in Settings ▸ Extensions, which scrolls into view when it is asked for. */
export function extensionCardId(id: string): string {
  return `extension-${id.replace(/[^A-Za-z0-9_-]/g, '-')}`
}
