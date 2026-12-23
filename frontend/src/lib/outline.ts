// The symbols of a file and the ones around a position: the one model behind the
// breadcrumbs, the sticky headers, Next / Previous Function and Recent Functions
// (docs/design/code-orientation.md). It is built from a language server's document
// symbols or from the editor's own syntax tree (lib/outlineTree.ts) and moves with
// the text until the next answer. Pure, so it runs under node:test.
import type { ChangeDesc, Text } from '@codemirror/state'
import { fromLsp, type LspRange } from './lspText'

/** LSP SymbolKind, the ones the outline tells apart. */
export const Kind = {
  module: 2, namespace: 3, package: 4, class: 5, method: 6, property: 7, field: 8, constructor: 9, enum: 10,
  interface: 11, function: 12, variable: 13, constant: 14, object: 19, struct: 23,
} as const

const FUNCTIONS = new Set<number>([Kind.method, Kind.constructor, Kind.function])
const CONTAINERS = new Set<number>([Kind.module, Kind.namespace, Kind.package, Kind.class, Kind.enum, Kind.interface, Kind.struct])
/** Kinds under which servers list a value that may be a function: const add = (a) => … */
const VALUES = new Set<number>([Kind.property, Kind.field, Kind.variable, Kind.constant])

/** As Go's maxSymbols: more than a person can use, and a bound on what is kept per file. */
export const MAX_ITEMS = 5000

/** A symbol as a source found it, in any order; positions are offsets of one document. */
export interface RawSymbol {
  name: string
  kind: number
  /** The type of a method declared outside it (Go's receiver). */
  owner?: string
  from: number
  to: number
  nameFrom: number
  nameTo: number
}

export interface OutlineItem extends Required<RawSymbol> {
  /** The item this one is inside of (an index into the list), or -1. */
  parent: number
  /** Something one is "in": a function, a type, a module, a declaration of several lines. */
  scope: boolean
}

export const isFunction = (item: Pick<OutlineItem, 'kind'>): boolean => FUNCTIONS.has(item.kind)

/** The name with the type of a Go method: LSPAPI.Open. */
export const fullName = (item: Pick<OutlineItem, 'name' | 'owner'>): string => (item.owner ? `${item.owner}.${item.name}` : item.name)

// `= (a, b) =>`, `: async function`, `= x =>` after a name: the value is a function.
const FUNCTION_VALUE = /^[!?]?\s*(?::[^=;{]+?)?\s*[=:]\s*(?:async\s+)?(?:function\b|func\b|(?:<[^>()]*>\s*)?\((?:[^()]|\([^()]*\))*\)\s*(?::[^=;]+?)?=>|[\w$]+\s*=>)/
const VALUE_LOOKAHEAD = 300

/** A server's document symbols as raw ones: without its names for anonymous functions, with Go's receivers apart. */
export function serverSymbols(doc: Text, symbols: readonly { name: string; kind: number; range: LspRange; selection: LspRange }[]): RawSymbol[] {
  const out: RawSymbol[] = []
  for (const s of symbols) {
    const name = s.name.replace(/^\([gs]et\) /, '')
    // tsserver: "<function>", "useEffect() callback" and, for tests and routes, "it('adds') callback".
    const callback = /^(.*) callback$/s.exec(name)
    if (/^<.*>$/s.test(name) || (callback && !/\(['"`]/.test(callback[1]))) continue
    const receiver = /^\(\*?([^)]+)\)\.(.+)$/.exec(name) // gopls: "(*LSPAPI).Open"
    const nameFrom = fromLsp(doc, s.selection.start)
    const raw = {
      name: callback?.[1] ?? receiver?.[2] ?? name,
      kind: s.kind,
      owner: receiver?.[1].replace(/\[.*$/, '') ?? '',
      from: fromLsp(doc, s.range.start),
      to: fromLsp(doc, s.range.end),
      // The "name" of a callback is the whole callback: it begins where the call does.
      nameFrom: callback ? fromLsp(doc, { line: s.range.start.line, character: indentOf(doc, s.range.start.line) }) : nameFrom,
      nameTo: callback ? nameFrom : fromLsp(doc, s.selection.end),
    }
    if (VALUES.has(raw.kind) && FUNCTION_VALUE.test(doc.sliceString(raw.nameTo, Math.min(raw.to, raw.nameTo + VALUE_LOOKAHEAD)))) {
      raw.kind = raw.kind === Kind.property || raw.kind === Kind.field ? Kind.method : Kind.function
    }
    out.push(raw)
  }
  return out
}

function indentOf(doc: Text, line: number): number {
  return line < doc.lines ? /^\s*/.exec(doc.line(line + 1).text)![0].length : 0
}

/**
 * Raw symbols as the outline: in document order, nested by their ranges. An item starts
 * where its line does (its `export` and its indentation belong to it), and a value that
 * only wraps a function of the same name (const Foo = memo(function Foo…)) is that function.
 */
export function buildOutline(doc: Text, raw: readonly RawSymbol[]): OutlineItem[] {
  const sorted = raw
    .filter((s) => s.name && s.to > s.from)
    .sort((a, b) => a.from - b.from || b.to - a.to)
    .slice(0, MAX_ITEMS)
  const items: OutlineItem[] = []
  const open: number[] = [] // the items around the current one, outermost first
  let closed = 0 // where the last item that ended before this one did
  for (const s of sorted) {
    while (open.length && items[open[open.length - 1]].to <= s.from) closed = Math.max(closed, items[open.pop()!].to)
    const parent = open.length ? open[open.length - 1] : -1
    const around = parent < 0 ? null : items[parent]
    if (around && around.name === s.name && VALUES.has(around.kind) && FUNCTIONS.has(s.kind)) {
      Object.assign(around, { kind: s.kind, scope: true })
      continue
    }
    const line = doc.lineAt(s.from)
    const from = line.from >= closed && (!around || around.from < line.from) ? line.from : s.from
    const to = around ? Math.min(s.to, around.to) : s.to
    const inFunction = open.some((i) => FUNCTIONS.has(items[i].kind))
    const scope = FUNCTIONS.has(s.kind) || CONTAINERS.has(s.kind) || (!inFunction && to > line.to)
    const nameFrom = Math.max(from, Math.min(s.nameFrom, to))
    items.push({ name: s.name, kind: s.kind, owner: s.owner ?? '', from, to, nameFrom, nameTo: Math.max(nameFrom, Math.min(s.nameTo, to)), parent, scope })
    open.push(items.length - 1)
  }
  return items
}

/** The items around a position, outermost first. */
function chainAt(items: readonly OutlineItem[], pos: number): number[] {
  let lo = 0
  let hi = items.length
  while (lo < hi) {
    const mid = (lo + hi) >> 1
    if (items[mid].from <= pos) lo = mid + 1
    else hi = mid
  }
  const chain: number[] = []
  // Whatever is around pos is around the last item that starts before it, or is that item.
  for (let i = lo - 1; i >= 0; i = items[i].parent) if (items[i].to >= pos) chain.unshift(i)
  return chain
}

/**
 * An outline of a document that has since been edited: the edits are kept as one change,
 * and only what is asked for is moved through it, so an edit costs nothing here however
 * many symbols there are.
 */
export class Outline {
  private moved: readonly OutlineItem[] | null = null

  constructor(
    private readonly items: readonly OutlineItem[],
    /** Where it comes from; a server's answer wins over the syntax tree. */
    readonly source: 'server' | 'tree' | 'none',
    /** False while the syntax tree has not reached the end of the file. */
    readonly complete = true,
    private readonly changes: ChangeDesc | null = null,
  ) {}

  static readonly empty = new Outline([], 'none')

  get size(): number {
    return this.items.length
  }

  edited(changes: ChangeDesc): Outline {
    return this.items.length ? new Outline(this.items, this.source, this.complete, this.changes ? this.changes.composeDesc(changes) : changes) : this
  }

  /** Every item at its place in the document as it is now. */
  all(): readonly OutlineItem[] {
    this.moved ??= this.changes ? this.items.map((_, i) => this.at(i)) : this.items
    return this.moved
  }

  at(i: number): OutlineItem {
    const item = this.items[i]
    const c = this.changes
    if (!c) return item
    return { ...item, from: c.mapPos(item.from, -1), to: c.mapPos(item.to, 1), nameFrom: c.mapPos(item.nameFrom, -1), nameTo: c.mapPos(item.nameTo, 1) }
  }

  /** The functions, types and other scopes around a position (indexes), outermost first. */
  scopesAt(pos: number): number[] {
    const then = this.changes ? this.changes.invertedDesc.mapPos(pos, -1) : pos
    return chainAt(this.items, then).filter((i) => this.items[i].scope)
  }

  /** The innermost function around a position, else the innermost other scope; -1 for none. */
  placeAt(pos: number): number {
    const scopes = this.scopesAt(pos)
    return scopes.findLast((i) => isFunction(this.items[i])) ?? scopes[scopes.length - 1] ?? -1
  }

  /** The type of a Go method, when this file declares it; -1 otherwise. */
  ownerOf(i: number): number {
    const { owner } = this.items[i]
    return owner ? this.items.findIndex((x) => x.parent < 0 && !x.owner && x.name === owner) : -1
  }

  /**
   * What is next to an item: the methods of the same type for a Go method, else everything with the
   * same parent. Inside a function only other functions and types: its variables are not places to go.
   */
  siblings(i: number): number[] {
    const { parent, owner } = this.items[i]
    const inFunction = parent >= 0 && isFunction(this.items[parent])
    return this.where((x) => x.parent === parent && (!owner || x.owner === owner) && (!inFunction || x.scope))
  }

  /** Everything that is not inside something else. */
  topLevel(): number[] {
    return this.where((x) => x.parent < 0)
  }

  /** The function after (1) or before (-1) a position; before one's name comes first the function one is in. -1 for none. */
  nextFunction(pos: number, step: 1 | -1): number {
    const all = this.all()
    if (step === 1) return all.findIndex((x) => isFunction(x) && x.nameFrom > pos)
    return all.findLastIndex((x) => isFunction(x) && x.nameFrom < pos)
  }

  private where(keep: (x: OutlineItem) => boolean): number[] {
    return this.items.flatMap((x, i) => (keep(x) ? [i] : []))
  }
}

export interface Crumb {
  label: string
  /** The item it stands for; -1 for a Go type declared in another file and for "nothing here". */
  index: number
}

/** Shown when the cursor is in no symbol: opens the list of everything in the file. */
export const NOWHERE = '…'

/** More would not fit; the innermost ones say where the cursor is. */
const MAX_CRUMBS = 6

/** The breadcrumbs of a position, outermost first; empty for a file without symbols. */
export function crumbsAt(outline: Outline, pos: number): Crumb[] {
  const crumbs = outline.scopesAt(pos).flatMap((i): Crumb[] => {
    const { name, owner } = outline.at(i)
    return owner ? [{ label: owner, index: outline.ownerOf(i) }, { label: name, index: i }] : [{ label: name, index: i }]
  })
  if (crumbs.length) return crumbs.slice(-MAX_CRUMBS)
  return outline.size ? [{ label: NOWHERE, index: -1 }] : []
}

/** What a breadcrumb's list offers. */
export const crumbSiblings = (outline: Outline, crumb: Crumb): number[] => (crumb.index < 0 ? outline.topLevel() : outline.siblings(crumb.index))
