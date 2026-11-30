// What each kind of editor tab gets of the features that are bound to a path on
// this computer (docs/design/remote-workspaces-files.md). It is data, so a
// later feature that forgets a remote tab gives it nothing instead of the
// wrong thing: a remote file's path is on another machine, and a language
// server, a run configuration, a terminal, a request from the HTTP client or
// a snapshot for a local agent must never act on it.

export type PathFeature =
  | 'lsp' // local language servers
  | 'run' // run configurations, test and main gutters, breakpoints
  | 'terminal' // a terminal in the file's folder
  | 'http' // the HTTP client
  | 'ai' // inline completions and inline edit (they send the text to a provider)
  | 'mcpContext' // the editor snapshot an agent can read
  | 'git' // blame, the git gutter, history, local diffs
  | 'extensions' // extension document hooks and decorations
  | 'reveal' // Reveal in Finder, Copy Path, Open in Terminal
  | 'preview' // Markdown and image previews
  | 'remoteLsp' // the language server of the machine a remote file is on (docs/design/remote-workspaces-code.md)
  | 'remoteBreakpoints' // breakpoints and stop lines of a remote debug session

const ALL: readonly PathFeature[] = ['lsp', 'run', 'terminal', 'http', 'ai', 'mcpContext', 'git', 'extensions', 'reveal', 'preview']

// A local file gets the features that act on this computer; a remote one only the two whose work
// the machine does, through the remote protocol, and never a local server or adapter.

const FEATURES: Record<string, readonly PathFeature[]> = {
  file: ALL,
  'remote-file': ['remoteLsp', 'remoteBreakpoints'],
}

/** Whether a tab of this kind gets the feature. Unknown kinds get nothing. */
export function tabHas(kind: string, feature: PathFeature): boolean {
  return FEATURES[kind]?.includes(feature) ?? false
}
