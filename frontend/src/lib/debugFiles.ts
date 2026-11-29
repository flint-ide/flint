// Which files Flint's own debuggers handle (Go: Delve, Python: debugpy,
// JavaScript and TypeScript: js-debug; Go: internal/dap PythonFiles and
// JSFiles), and the debugger's words in the UI. Pure, so it is testable.
import { testLang } from './testFiles'

export type BuiltinDebugger = 'dlv' | 'debugpy' | 'js-debug'

const PYTHON = ['.py']
const JS = ['.js', '.jsx', '.mjs', '.cjs', '.ts', '.tsx', '.mts', '.cts']

const extOf = (path: string) => {
  const base = path.slice(path.lastIndexOf('/') + 1)
  const dot = base.lastIndexOf('.')
  return dot > 0 ? base.slice(dot).toLowerCase() : ''
}

/** The built-in debugger of a file, by its extension. */
export function builtinDebugger(path: string): BuiltinDebugger | null {
  const ext = extOf(path)
  if (ext === '.go') return 'dlv'
  if (PYTHON.includes(ext)) return 'debugpy'
  if (JS.includes(ext)) return 'js-debug'
  return null
}

/** pytest's default test file names (Debug File runs them under pytest). */
export function isPytestFile(path: string): boolean {
  return /^(test_.*|.*_test)\.py$/.test(path.slice(path.lastIndexOf('/') + 1))
}

/** Breakpoints go in files a debugger handles: built-in, or an enabled extension's. */
export function canSetBreakpoints(path: string, extensionDebugger: boolean): boolean {
  return builtinDebugger(path) !== null || extensionDebugger
}

/** "Debug File" (palette, file tree, ▶ menu): Python, JavaScript and TypeScript
 * files, and files an extension debugs. Go is debugged through configurations and tests. */
export function canDebugFile(path: string, extensionDebugger: boolean): boolean {
  const builtin = builtinDebugger(path)
  return extensionDebugger || (builtin !== null && builtin !== 'dlv')
}

/** Test files whose tests the debugger runs: Go and JavaScript (node:test, jest, vitest). */
export function canDebugTests(path: string): boolean {
  return testLang(path) !== null
}

export const DEBUGGER_LABELS: Record<BuiltinDebugger, string> = { dlv: 'Delve', debugpy: 'debugpy', 'js-debug': 'js-debug' }

/** The debug console's first line. */
export function startLine(name: string, debuggerId: string | null | undefined): string {
  if (debuggerId === 'debugpy' || debuggerId === 'js-debug') return `Starting ${name} with ${debuggerId}…`
  return `Building and starting ${name}…`
}

/** Configuration types that debug before their capabilities load (Go decides: runconfig.DebugTargetOf). */
export function debuggableType(type: string): boolean {
  return type === 'go' || type === 'python' || type === 'npm'
}

export const NOT_DEBUGGABLE_HINT = 'Debugging needs a Go, Python, npm or node configuration'

export function notDebuggable(name: string): string {
  return `${name} can't be debugged: only Go, Python, npm and node configurations can.`
}

/** The debugger of a configuration being edited: by its type, or (for a
 * command, whose line decides) what Go reported for it as saved. */
export function formDebugger(type: string, savedType: string, savedDebugger: string | undefined): string {
  switch (type) {
    case 'go':
      return 'dlv'
    case 'python':
      return 'debugpy'
    case 'npm':
      return 'js-debug'
    case 'command':
      return savedType === 'command' ? (savedDebugger ?? '') : ''
  }
  return ''
}

/** Under the run configuration editor: which debugger a configuration uses. */
export function debuggerNote(debuggerId: string | null | undefined): string {
  switch (debuggerId) {
    case 'dlv':
      return 'Debugging uses Delve (dlv).'
    case 'debugpy':
      return 'Debugging uses debugpy with the interpreter from Settings ▸ Debugger, or the folder’s .venv.'
    case 'js-debug':
      return 'Debugging uses js-debug (Settings ▸ Debugger).'
  }
  return 'This configuration can’t be debugged: only Go, Python, npm and node configurations can.'
}
