// The rows of the call hierarchy (components/lsp/CallsModal.tsx). A level is
// asked for when its function is opened, so the tree is what was loaded so far.
import type { lsp } from '../wails/models'

/** The callers (or calls) of one function; `items` is empty while loading and when it failed. */
export interface CallLevel {
  state: 'loading' | 'ready' | 'failed'
  items: readonly lsp.CallItem[]
  total: number
  error?: string
}

export interface CallTree {
  /** By the function's id. */
  levels: Readonly<Record<number, CallLevel | undefined>>
  open: ReadonlySet<number>
}

export const emptyCallTree: CallTree = { levels: {}, open: new Set() }

export type CallRow =
  | { type: 'call'; key: string; depth: number; item: lsp.CallItem; twisty: 'open' | 'closed' | 'none' }
  | { type: 'note'; key: string; depth: number; text: string }

/** What is visible, top to bottom. `nothing` is said under a root nothing was found for. */
export function callRows(roots: readonly lsp.CallItem[], tree: CallTree, nothing: string): CallRow[] {
  const rows: CallRow[] = []
  const add = (item: lsp.CallItem, depth: number) => {
    const level = tree.levels[item.id]
    const found = level?.state !== 'ready' || level.items.length > 0
    const open = tree.open.has(item.id)
    rows.push({ type: 'call', key: String(item.id), depth, item, twisty: !found ? 'none' : open ? 'open' : 'closed' })
    if (!open || !level) return
    const note = (text: string) => rows.push({ type: 'note', key: `${item.id}:note`, depth: depth + 1, text })
    if (level.state === 'loading') return note('Loading…')
    if (level.state === 'failed') return note(level.error || 'The language server did not answer')
    for (const child of level.items) add(child, depth + 1)
    if (level.items.length < level.total) note(`The first ${level.items.length} of ${level.total}`)
    else if (!found && depth === 0) note(nothing)
  }
  for (const root of roots) add(root, 0)
  return rows
}

export function setOpen(tree: CallTree, id: number, open: boolean): CallTree {
  const next = new Set(tree.open)
  if (open) next.add(id)
  else next.delete(id)
  return { ...tree, open: next }
}

export function setLevel(tree: CallTree, id: number, level: CallLevel): CallTree {
  return { ...tree, levels: { ...tree.levels, [id]: level } }
}

/** The row an arrow key moves to: ← goes from a function to the one it was opened under. */
export function parentRow(rows: readonly CallRow[], index: number): number {
  const depth = rows[index]?.depth ?? 0
  for (let i = index - 1; i >= 0; i--) if (rows[i].depth < depth) return i
  return index
}

/** The next function up (-1) or down (1); notes are passed over. */
export function nextCall(rows: readonly CallRow[], index: number, step: 1 | -1): number {
  for (let i = index + step; i >= 0 && i < rows.length; i += step) if (rows[i].type === 'call') return i
  return index
}

/** Where a row leads: a caller to its first call, a called function (and the root) to its declaration. */
export function callTarget(item: lsp.CallItem, outgoing: boolean): lsp.Location {
  return (!outgoing && item.sites?.[0]) || item.definition
}
