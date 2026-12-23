import * as LSP from '../../bindings/flint/lspapi'
import { onDiagnostics, currentDiagnostics, onRefresh } from '../store/lsp'
import type { LspClient } from './lspClient'

/** The client of a file on this computer: LSPAPI, with every method (the local language server does it all). */
export function localLspClient(root: string, path: string): LspClient {
  return {
    key: path,
    localPath: path,
    currentDiagnostics: () => currentDiagnostics(path),
    subscribeDiagnostics: (fn) => onDiagnostics(path, fn),
    open: (text) => LSP.Open(root, path, text),
    change: (text) => LSP.Change(path, text),
    close: () => LSP.Close(path),
    completion: (l, c) => LSP.Completion(path, l, c),
    hover: (l, c) => LSP.Hover(path, l, c),
    definition: (l, c) => LSP.Definition(path, l, c),
    references: (l, c) => LSP.References(path, l, c),
    format: (tabSize, insertSpaces) => LSP.Format(path, tabSize, insertSpaces),
    implementation: (l, c) => LSP.Implementation(path, l, c),
    typeDefinition: (l, c) => LSP.TypeDefinition(path, l, c),
    prepareRename: (l, c) => LSP.PrepareRename(path, l, c),
    rename: (l, c, name) => LSP.Rename(path, l, c, name),
    codeActions: (range, only) => LSP.CodeActions(path, range, only),
    applyCodeAction: (id) => LSP.ApplyCodeAction(path, id),
    organizeImports: () => LSP.OrganizeImports(path),
    signatureHelp: (l, c) => LSP.SignatureHelp(path, l, c),
    signatureTriggers: () => LSP.SignatureTriggers(path),
    documentSymbols: () => LSP.DocumentSymbols(path),
    outline: () => LSP.Outline(path),
    callHierarchy: (l, c) => LSP.CallHierarchy(path, l, c),
    inlayHints: (range) => LSP.InlayHints(path, range),
    inlayHintTooltip: (id) => LSP.InlayHintTooltip(path, id),
    codeLenses: (range) => LSP.CodeLenses(path, range),
    codeLensUsages: (id) => LSP.CodeLensUsages(path, id),
    runCodeLens: (id) => LSP.RunCodeLens(path, id),
    semanticTokens: (range) => LSP.SemanticTokens(path, range),
    subscribeRefresh: (fn) => onRefresh(root, path, fn),
  }
}
