// What the editor's language-server features need of a server, so the same
// extension (lib/lsp.ts) works for a local file and for a remote one
// (docs/design/remote-workspaces-code.md): a local client wraps LSPAPI, a
// remote one wraps RemoteWorkspaceAPI. A client that lacks a method gets no
// key, menu entry or completion source for it: a remote tab offers no rename
// or code action, because the machine's server is not asked for them yet.
import type { lsp } from '../wails/models'
import type { Diagnostic } from '../store/lsp'

/** A Location of a client: a local absolute path, or a flint-remote:// address. */
export type ClientLocation = lsp.Location

export interface LspClient {
  /** The key of this document's diagnostics (a path, or a remote address). */
  readonly key: string
  /** The local file's absolute path; absent for a remote document (no local agent acts on it). */
  readonly localPath?: string
  /** The document's current diagnostics, and a subscription to their changes (the editor applies them as marks). */
  currentDiagnostics(): Diagnostic[]
  subscribeDiagnostics(fn: () => void): () => void
  open(text: string): void | Promise<unknown>
  change(text: string): Promise<unknown>
  close(): void | Promise<unknown>
  completion(line: number, character: number): Promise<lsp.CompletionList>
  hover(line: number, character: number): Promise<string>
  definition(line: number, character: number): Promise<ClientLocation[]>
  references(line: number, character: number): Promise<ClientLocation[]>
  format(tabSize: number, insertSpaces: boolean): Promise<lsp.TextEdit[]>
  /** Opens a location in the editor; false when the client cannot (a foreign address). */
  navigate?(loc: ClientLocation): boolean
  // The features of the local server that are not relayed from a machine yet.
  implementation?(line: number, character: number): Promise<ClientLocation[]>
  typeDefinition?(line: number, character: number): Promise<ClientLocation[]>
  prepareRename?(line: number, character: number): Promise<lsp.RenameTarget>
  rename?(line: number, character: number, name: string): Promise<lsp.WorkspaceEdit>
  codeActions?(range: lsp.Range, only: string[]): Promise<lsp.CodeAction[]>
  applyCodeAction?(id: number): Promise<lsp.WorkspaceEdit>
  organizeImports?(): Promise<lsp.WorkspaceEdit>
  signatureHelp?(line: number, character: number): Promise<lsp.SignatureHelp>
  signatureTriggers?(): Promise<string[]>
  documentSymbols?(): Promise<lsp.Symbol[]>
  callHierarchy?(line: number, character: number): Promise<lsp.CallItem[]>
  /** The document's symbols for the breadcrumbs and sticky headers (lib/outlineField.ts); null means the server offers none. */
  outline?(): Promise<lsp.Symbol[] | null>
  // What the editor draws by itself for the visible lines (lib/lspDraw.ts); null means the server offers none.
  inlayHints?(range: lsp.Range): Promise<lsp.InlayHint[] | null>
  inlayHintTooltip?(id: number): Promise<string>
  codeLenses?(range: lsp.Range): Promise<lsp.CodeLens[] | null>
  codeLensUsages?(id: number): Promise<ClientLocation[]>
  runCodeLens?(id: number): Promise<lsp.LensResult>
  semanticTokens?(range: lsp.Range): Promise<lsp.SemanticTokens | null>
  /** Hears that answers of a kind (all kinds: '') are out of date although the document is the same. */
  subscribeRefresh?(fn: (kind: string) => void): () => void
}

/** Which optional features a client has: the editor adds a key or a menu entry for those only. */
export function lspFeatures(c: LspClient): Record<'implementation' | 'typeDefinition' | 'rename' | 'codeActions' | 'organizeImports' | 'signatureHelp' | 'documentSymbols' | 'callHierarchy', boolean> {
  return {
    implementation: !!c.implementation,
    typeDefinition: !!c.typeDefinition,
    rename: !!c.prepareRename && !!c.rename,
    codeActions: !!c.codeActions && !!c.applyCodeAction,
    organizeImports: !!c.organizeImports,
    signatureHelp: !!c.signatureHelp,
    documentSymbols: !!c.documentSymbols,
    callHierarchy: !!c.callHierarchy,
  }
}

/**
 * The client of a second view of a document whose editor already keeps the server in step: it opens and closes nothing,
 * and `flush` sends the editor's edits. `draws` is false while that editor is shown too: a server answers what an editor
 * draws by itself (hints, colors) once per document, and two views would cancel each other's requests.
 */
export function secondClient(c: LspClient, flush: () => Promise<unknown>, draws: boolean): LspClient {
  return { ...c, open: () => undefined, close: () => undefined, change: flush, ...(draws ? {} : { inlayHints: undefined, codeLenses: undefined, semanticTokens: undefined }) }
}
