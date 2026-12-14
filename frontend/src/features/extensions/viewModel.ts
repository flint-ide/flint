// The pure part of drawing an extension's declarative view (contract 2,
// site/extensions/protocol.md ▸ view/resolve): the toolbar's state, the filter
// Flint runs itself on what it has loaded, a tree's rows with inline and lazily
// loaded children, and the menus and row buttons of actions. Go has already
// checked and cut the view model (internal/extensions/host/views.go,
// toolbar.go); nothing here talks to it. Framework-free.
import type { Action, Banner, Control, Item, Table } from '../../../bindings/flint/internal/extensions/host/models'
import type { DropdownItem } from '../../components/ui/Dropdown'
import { cellText } from '../../lib/viewTable'

// ---------- filter ----------

/** Whether text passes the toolbar's filter: case-insensitive, anywhere in the text ('' passes everything). */
export function matchesFilter(text: string, query: string): boolean {
  return query === '' || text.toLowerCase().includes(query.toLowerCase())
}

/** The table's rows whose cells' text (as drawn) passes the filter; the same table when nothing is filtered. */
export function filterTableRows(table: Table, query: string): Table {
  if (query === '') return table
  const rows = table.rows.filter((r) => table.columns.some((c, i) => matchesFilter(cellText(c, r.cells[i]), query)))
  return rows.length === table.rows.length ? table : { ...table, rows }
}

// ---------- toolbar ----------

/** The toolbar's filter control (at most one; Go leaves any other out). */
export const filterControl = (toolbar: readonly Control[] | undefined): Control | undefined => toolbar?.find((c) => c.type === 'filter')

/** A select gets a search field when it has more than 10 options. */
export const searchableSelect = (c: Control): boolean => (c.options?.length ?? 0) > 10

/**
 * The value a select, choice or text control shows: the one the user just chose
 * (shown at once, until the view is resolved again), else the extension's.
 */
export function controlValue(c: Control, chosen: Readonly<Record<string, string>>): string {
  return Object.prototype.hasOwnProperty.call(chosen, c.id) ? chosen[c.id] : (c.value ?? '')
}

/**
 * The value a text control sends when the user presses Enter, or null: only a
 * changed text, cut to its maxLength (default 256) and without control characters
 * (Go refuses anything else).
 */
export function textToSend(c: Control, draft: string, current: string): string | null {
  const text = [...draft.replace(/[\u0000-\u001f\u007f-\u009f]/g, '')].slice(0, c.maxLength || 256).join('')
  return c.disabled || text === current ? null : text
}

// ---------- banners ----------

const SEVERITIES = ['info', 'ok', 'warning', 'error'] as const
export type Severity = (typeof SEVERITIES)[number]

/** A known severity, or '' (an item without one). */
export const severityOf = (s: string | undefined): Severity | '' => ((SEVERITIES as readonly string[]).includes(s ?? '') ? (s as Severity) : '')

/** A banner's severity: info when it has none Flint knows. */
export const bannerSeverity = (b: Banner): Severity => severityOf(b.severity) || 'info'

// ---------- actions ----------

/** An item's or row's actions as menu entries: a line before a `separator` entry, `danger` drawn as destructive. */
export function actionMenu(actions: readonly Action[], choose: (id: string) => void): DropdownItem[] {
  const out: DropdownItem[] = []
  for (const a of actions) {
    if (a.separator && out.length > 0) out.push({ type: 'separator' })
    out.push({ label: a.label, ...(a.danger ? { danger: true } : {}), onSelect: () => choose(a.id) })
  }
  return out
}

/** The actions also drawn as buttons on the row: the first 2 marked inline. */
export const inlineActions = (actions: readonly Action[] | undefined): Action[] => (actions ?? []).filter((a) => a.inline).slice(0, 2)

// ---------- trees ----------

/** A lazily opened node's children: loaded, loading, or why they couldn't be. */
export type Children = { items: readonly Item[] } | { loading: true } | { error: string }

/** A node whose children come from view/resolve with parent (not sent inline). */
export const isLazy = (item: Item): boolean => !!item.hasChildren && !item.children?.length

/**
 * Records the nodes seen for the first time, open when the extension said
 * `expanded`. Once an id is known, the user's choice (or the first answer) wins
 * across refreshes. Returns open itself when nothing is new.
 */
export function noteSeen(open: Readonly<Record<string, boolean>>, items: readonly Item[]): Readonly<Record<string, boolean>> {
  let out: Record<string, boolean> | null = null
  const walk = (list: readonly Item[]) => {
    for (const it of list) {
      if (!it.hasChildren) continue
      if (!Object.prototype.hasOwnProperty.call(out ?? open, it.id)) {
        out ??= { ...open }
        out[it.id] = !!it.expanded
      }
      if (it.children) walk(it.children)
    }
  }
  walk(items)
  return out ?? open
}

/** Whether a node is open: the user's choice or the first answer's `expanded`. */
export const isOpen = (item: Item, open: Readonly<Record<string, boolean>>): boolean =>
  Object.prototype.hasOwnProperty.call(open, item.id) ? open[item.id] : !!item.expanded

export type TreeLine =
  | { kind: 'item'; key: string; item: Item; depth: number; twisty?: 'open' | 'closed' | 'none'; open: boolean }
  | { kind: 'loading'; key: string; depth: number }
  | { kind: 'error'; key: string; depth: number; text: string }

export interface TreeInput {
  items: readonly Item[]
  /** A tree (twisties, children) or a flat list. */
  tree: boolean
  open: Readonly<Record<string, boolean>>
  /** Lazily loaded children by node id. */
  children: Readonly<Record<string, Children>>
  /** The toolbar filter's text; '' shows everything. */
  query: string
}

/**
 * The rows to draw, depth first. Inline children are drawn under an open node;
 * a lazy one's come from children (or a Loading…/error row). With a filter, an
 * item is shown when it or a loaded descendant matches its label, and the
 * ancestors of a match are shown open (without changing what the user opened);
 * children not loaded yet aren't searched.
 */
export function treeLines({ items, tree, open, children, query }: TreeInput): TreeLine[] {
  const loaded = (it: Item): readonly Item[] => {
    if (it.children?.length) return it.children
    const c = isLazy(it) ? children[it.id] : undefined
    return c && 'items' in c ? c.items : []
  }
  // Whether something at or below the item matches, memoized per answer.
  const hit = new Map<Item, boolean>()
  const below = (it: Item): boolean => tree && loaded(it).some(shown)
  const shown = (it: Item): boolean => {
    let v = hit.get(it)
    if (v === undefined) {
      hit.set(it, false) // a cycle (an id repeated in a lazy answer) ends here
      v = matchesFilter(it.label, query) || below(it)
      hit.set(it, v)
    }
    return v
  }
  const lines: TreeLine[] = []
  const walk = (list: readonly Item[], depth: number, parent: string) => {
    for (const it of list) {
      if (query !== '' && !shown(it)) continue
      const key = `${parent}/${it.id}`
      const expandable = tree && !!it.hasChildren
      const opened = expandable && ((query !== '' && below(it)) || isOpen(it, open))
      lines.push({ kind: 'item', key, item: it, depth, twisty: tree ? (expandable ? (opened ? 'open' : 'closed') : 'none') : undefined, open: opened })
      if (!opened) continue
      if (!isLazy(it)) {
        walk(it.children ?? [], depth + 1, key)
        continue
      }
      const c = children[it.id]
      if (!c || 'loading' in c) lines.push({ kind: 'loading', key: `${key}\n…`, depth: depth + 1 })
      else if ('error' in c) lines.push({ kind: 'error', key: `${key}\n!`, depth: depth + 1, text: c.error })
      else walk(c.items, depth + 1, key)
    }
  }
  walk(items, 0, '')
  return lines
}

/** The open lazy nodes among the lines whose children were never asked for. */
export function lazyToLoad(lines: readonly TreeLine[], children: Readonly<Record<string, Children>>): string[] {
  return lines.flatMap((l) => (l.kind === 'item' && l.open && isLazy(l.item) && !children[l.item.id] ? [l.item.id] : []))
}
