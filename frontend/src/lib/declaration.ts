// What Go to Declaration and the peek show for a position: where the symbol is
// defined or, asked on the definition itself, who uses it and what implements
// it. The server's answers decide (is one of the definitions the place asked
// about?), never the text (docs/design/code-navigation-peek.md).
import type { ClientLocation, LspClient } from './lspClient'
import type { LspPosition } from './lspText'

/** The places a navigation command found. */
export interface Targets {
  what: 'definition' | 'usages' | 'implementations' | 'type definition'
  /** The name asked about, '' when the cursor was on none. */
  symbol: string
  locations: ClientLocation[]
  /** Usages of an interface or a method that others implement: those implementations. */
  implementations?: ClientLocation[]
}

/** Every place of the targets, in the order they are listed. */
export const placesOf = (t: Targets): ClientLocation[] => [...(t.implementations ?? []), ...t.locations]

/** Whether a location is the name at a position of the document `key` (the cursor may stand right after the name). */
export function covers(loc: ClientLocation, key: string, at: LspPosition): boolean {
  if (loc.path !== key) return false
  const { start, end } = loc.range
  if (at.line < start.line || at.line > end.line) return false
  return (at.line > start.line || at.character >= start.character) && (at.line < end.line || at.character <= end.character)
}

const CLASS = 5
const INTERFACE = 11

/**
 * Whether others can implement the symbol declared at a position: an interface
 * (a Rust trait), or a member of one or of a class. Asked first because servers
 * answer "implementations" of anything: gopls names the interfaces a concrete
 * type satisfies, TypeScript the declaration itself.
 */
export function implementable(symbols: readonly { kind: number; depth: number; selection: ClientLocation['range'] }[], at: LspPosition): boolean {
  const i = symbols.findIndex((s) => covers({ path: '', range: s.selection, preview: '' }, '', at))
  if (i < 0) return false
  if (symbols[i].kind === INTERFACE) return true
  const parent = symbols.slice(0, i).findLast((s) => s.depth < symbols[i].depth)
  return parent?.kind === INTERFACE || parent?.kind === CLASS
}

type Asked = Pick<LspClient, 'key' | 'definition' | 'references' | 'implementation' | 'documentSymbols'>

/**
 * The declaration of the symbol at a position or, when that is the position
 * itself, its usages. Implementations are extra there: a server that has none
 * to give, or fails to, does not hide the usages.
 */
export async function declarationTargets(client: Asked, at: LspPosition, symbol: string): Promise<Targets> {
  const definitions = await client.definition(at.line, at.character)
  if (!definitions.some((l) => covers(l, client.key, at))) return { what: 'definition', symbol, locations: definitions }
  const elsewhere = (found: ClientLocation[]) => found.filter((l) => !covers(l, client.key, at))
  const [usages, implementations] = await Promise.all([
    client.references(at.line, at.character).then(elsewhere, (err: unknown) => ({ err })),
    implementationsAt(client, at).then(elsewhere, () => []),
  ])
  if (Array.isArray(usages)) {
    // TypeScript counts a method that implements another as a usage of it too: each place is listed once.
    const locations = usages.filter((u) => !implementations.some((l) => l.path === u.path && covers(l, u.path, u.range.start)))
    return { what: 'usages', symbol, locations, implementations }
  }
  if (implementations.length) return { what: 'implementations', symbol, locations: implementations }
  throw usages.err
}

async function implementationsAt(client: Asked, at: LspPosition): Promise<ClientLocation[]> {
  if (!client.implementation || !client.documentSymbols) return []
  if (!implementable(await client.documentSymbols(), at)) return []
  return client.implementation(at.line, at.character)
}

/** What to do with what was found: say there is nothing, go to the only place, or list them. */
export function decide(t: Targets): { say: string } | { go: ClientLocation } | 'list' {
  const places = placesOf(t)
  if (places.length === 0) return { say: `No ${t.what} found${t.symbol ? ` for ${t.symbol}` : ''}` }
  // The only implementation of something nobody uses is listed: going there would look like a usage.
  if (places.length === 1 && t.locations.length === 1) return { go: places[0] }
  return 'list'
}

/** "12 usages", "1 definition". */
export function countOf(what: Targets['what'], n: number): string {
  const one = what.replace(/s$/, '')
  return `${n} ${n === 1 ? one : `${one}s`}`
}

export type PlaceRow =
  | { type: 'section' | 'note'; key: string; label: string }
  | { type: 'file'; key: string; path: string }
  /** index: the place's in placesOf. */
  | { type: 'place'; key: string; index: number; line: number; preview: string }

/** The places a peek lists at most; Find Usages has no such limit. */
export const MAX_PEEK_PLACES = 500

/** The places as rows grouped by file, in sections when there are both implementations and usages. */
export function placeRows(t: Targets): PlaceRow[] {
  const rows: PlaceRow[] = []
  const add = (what: Targets['what'], places: readonly ClientLocation[], first: number) => {
    if (!places.length) return
    rows.push({ type: 'section', key: what, label: countOf(what, places.length) })
    const byFile = new Map<string, number[]>()
    places.forEach((l, i) => {
      if (first + i >= MAX_PEEK_PLACES) return
      const file = byFile.get(l.path)
      if (file) file.push(i)
      else byFile.set(l.path, [i])
    })
    for (const [path, indexes] of byFile) {
      rows.push({ type: 'file', key: `${what}:${path}`, path })
      for (const i of indexes) rows.push({ type: 'place', key: `${first + i}`, index: first + i, line: places[i].range.start.line + 1, preview: places[i].preview })
    }
  }
  const implementations = t.implementations ?? []
  add('implementations', implementations, 0)
  add(t.what, t.locations, implementations.length)
  if (placesOf(t).length > MAX_PEEK_PLACES) rows.push({ type: 'note', key: 'more', label: `The first ${MAX_PEEK_PLACES}; Find Usages lists them all` })
  return rows
}

/** The place an arrow key moves to: the next one down the rows (files keep their places together, so not the next index). */
export function nextPlace(rows: readonly PlaceRow[], index: number, step: 1 | -1): number {
  const order = rows.flatMap((r) => (r.type === 'place' ? [r.index] : []))
  const at = order.indexOf(index)
  return order[Math.min(Math.max(at + step, 0), order.length - 1)] ?? index
}
