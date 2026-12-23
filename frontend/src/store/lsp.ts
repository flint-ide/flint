import { createStore } from '../lib/store'
import { EventsOn } from '../wails/runtime'
import * as LSP from '../../bindings/flint/lspapi'
import type { lsp } from '../wails/models'
import type { Targets } from '../lib/declaration'
import { currentFileTypes, fileTypeFor, sameFileTypes, setFileTypes } from '../lib/fileTypes'

// Event payload, not part of a bound method signature, so Wails doesn't generate it.
export interface Diagnostic {
  range: lsp.Range
  severity: number // 1 error, 2 warning, 3 info, 4 hint
  message: string
  source: string
}

/** Language-server state per language, for the status bar. */
interface LspState {
  statuses: Record<string, lsp.Status>
  /** Counts loads of the file-type table, so an open editor attaches its client when a language server appears. */
  fileTypesVersion: number
  /** Usages popup content: usages, implementations or several definitions (null = closed). */
  usages: Targets | null
  showTargets: (targets: Targets) => void
  closeUsages: () => void
  /** Call hierarchy: the function it starts at, in the file it was asked for in (null = closed). */
  calls: { path: string; roots: lsp.CallItem[] } | null
  showCalls: (path: string, roots: lsp.CallItem[]) => void
  closeCalls: () => void
  /** Call path: the function one end is at (null = closed). */
  callPath: { start: lsp.CallItem } | null
  showCallPath: (start: lsp.CallItem) => void
  closeCallPath: () => void
  /** Symbol picker: the outline of one file, or a search of the whole workspace (null = closed). */
  symbols: { path: string; outline: lsp.Symbol[] } | { workspace: true } | null
  showOutline: (path: string, outline: lsp.Symbol[]) => void
  showWorkspaceSymbols: () => void
  closeSymbols: () => void
}

export const useLsp = createStore<LspState>((set) => ({
  statuses: {},
  fileTypesVersion: 0,
  usages: null,
  showTargets: (usages) => set({ usages }),
  closeUsages: () => set({ usages: null }),
  calls: null,
  showCalls: (path, roots) => set({ calls: { path, roots } }),
  closeCalls: () => set({ calls: null }),
  callPath: null,
  showCallPath: (start) => set({ calls: null, callPath: { start } }),
  closeCallPath: () => set({ callPath: null }),
  symbols: null,
  showOutline: (path, outline) => set({ symbols: { path, outline } }),
  showWorkspaceSymbols: () => set({ symbols: { workspace: true } }),
  closeSymbols: () => set({ symbols: null }),
}))

// Diagnostics live outside React state: editors subscribe per file and apply them
// directly, so a chatty server doesn't re-render the whole app.
const diagnostics = new Map<string, Diagnostic[]>()
const listeners = new Map<string, Set<() => void>>()

export function currentDiagnostics(path: string): Diagnostic[] {
  return diagnostics.get(path) ?? []
}

export function onDiagnostics(path: string, fn: () => void): () => void {
  const set = listeners.get(path) ?? new Set()
  set.add(fn)
  listeners.set(path, set)
  return () => {
    set.delete(fn)
    if (set.size === 0) listeners.delete(path)
  }
}

// Editors that draw a server's answers hear when those are out of date (lib/lspDraw.ts).
interface Refresh {
  language: string
  root: string
  /** What to ask for again; '' is everything (the server just started or stopped). */
  kind: string
}
const refreshListeners = new Set<(r: Refresh) => void>()

/** Follows the server of a file: `fn` gets the kind of answers that are out of date. */
export function onRefresh(root: string, path: string, fn: (kind: string) => void): () => void {
  const listener = (r: Refresh) => {
    if (r.root === root && r.language === fileTypeFor(path)?.language) fn(r.kind)
  }
  refreshListeners.add(listener)
  return () => refreshListeners.delete(listener)
}

/** Counts errors and warnings across all files (status bar). */
export function diagnosticTotals(): { errors: number; warnings: number } {
  let errors = 0
  let warnings = 0
  for (const list of diagnostics.values()) {
    for (const d of list) {
      if (d.severity === 1) errors++
      else if (d.severity === 2) warnings++
    }
  }
  return { errors, warnings }
}

/** Asks Go for the file types in effect (Flint's own, custom servers, extensions); the editors follow fileTypesVersion. */
export function loadFileTypes(): Promise<void> {
  return LSP.FileTypes().then(
    (list) => {
      if (sameFileTypes(currentFileTypes(), list)) return // a save that changed nothing here must not reopen every document
      setFileTypes(list)
      useLsp.setState((s) => ({ fileTypesVersion: s.fileTypesVersion + 1 }))
    },
    () => undefined,
  )
}

/**
 * Why a file has no language server, and the extension of the default catalog
 * that would add one (cached on this machine, no request). Undefined while
 * unknown, and for a file that has a server.
 */
export function explainNoServer(path: string): Promise<lsp.Status | undefined> {
  return LSP.Explain(path).then(
    (st) => (st.state ? st : undefined),
    () => undefined,
  )
}

let subscribed = false
export function subscribeLspEvents(): void {
  if (subscribed) return
  subscribed = true
  void loadFileTypes()
  EventsOn('settings:changed', () => void loadFileTypes()) // a custom language server was added, changed or removed
  EventsOn('lsp:diagnostics', (msg: { path: string; diagnostics: Diagnostic[] }) => {
    if (msg.diagnostics.length) diagnostics.set(msg.path, msg.diagnostics)
    else diagnostics.delete(msg.path)
    listeners.get(msg.path)?.forEach((fn) => fn())
  })
  EventsOn('lsp:status', (st: lsp.Status) => {
    useLsp.setState((s) => ({ statuses: { ...s.statuses, [st.language]: st } }))
    if (st.state !== 'starting') refreshListeners.forEach((fn) => fn({ language: st.language, root: st.root, kind: '' }))
  })
  EventsOn('lsp:refresh', (r: Refresh) => refreshListeners.forEach((fn) => fn(r)))
}
