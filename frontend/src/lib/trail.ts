// The trail: the functions the user went to or worked in, newest first ("Recent
// Functions"). A place is kept by the function's name and the cursor's place inside it,
// not by a line of the file, so edits above it (here, by an agent, on disk) don't move
// it to another function. Pure; store/editor.ts keeps the list beside Back and Forward.
import type { EditorState } from '@codemirror/state'
import { subsequence } from './lspText'
import { fullName, type Outline } from './outline'

export interface Place {
  path: string
  /** The names from the outermost type or function to the one the place is in. */
  chain: readonly string[]
  /** The cursor: lines below the line of the name, and the column. */
  below: number
  column: number
  /** 1-based line at the last visit: tells functions of one name apart, and is the fallback for one that is gone. */
  line: number
}

/** The user event of a selection that went somewhere (a definition, a search result), unlike a cursor that moved. */
export const JUMP = 'select.jump'

const TRAIL_LIMIT = 50

/** Adds a visit on top; a function that is already listed moves there. */
export function addVisit(trail: readonly Place[], place: Place): readonly Place[] {
  return [place, ...trail.filter((p) => !samePlace(p, place))].slice(0, TRAIL_LIMIT)
}

export const samePlace = (a: Place, b: Place): boolean => a.path === b.path && a.chain.length === b.chain.length && a.chain.every((name, i) => name === b.chain[i])

/** The names around an item, outermost first, down to its own. */
function chainOf(outline: Outline, index: number): string[] {
  const chain: string[] = []
  for (let i = index; i >= 0; i = outline.at(i).parent) chain.unshift(fullName(outline.at(i)))
  return chain
}

/** The function (or type) around a position as a place; null outside of all of them. */
export function placeAt(state: EditorState, outline: Outline, path: string, pos: number): Place | null {
  const index = outline.placeAt(pos)
  if (index < 0) return null
  const line = state.doc.lineAt(pos)
  return {
    path,
    chain: chainOf(outline, index),
    below: line.number - state.doc.lineAt(outline.at(index).nameFrom).number,
    column: pos - line.from,
    line: line.number,
  }
}

/** Where a place is in the document now; -1 when its function is not in the outline. */
export function findPlace(state: EditorState, outline: Outline, place: Place): number {
  const { doc } = state
  const name = place.chain[place.chain.length - 1]
  let best = -1
  let distance = Infinity
  outline.all().forEach((item, i) => {
    if (fullName(item) !== name || chainOf(outline, i).join('\n') !== place.chain.join('\n')) return
    const away = Math.abs(doc.lineAt(item.nameFrom).number + place.below - place.line)
    if (away < distance) [best, distance] = [i, away]
  })
  if (best < 0) return -1
  const item = outline.at(best)
  const first = doc.lineAt(item.nameFrom).number
  const line = doc.line(Math.max(doc.lineAt(item.from).number, Math.min(first + place.below, doc.lineAt(item.to).number)))
  return Math.min(line.from + place.column, line.to)
}

/** The name to list a place by, with what it is in: Store.load. A test's or a route's title says enough alone. */
export function placeName(chain: readonly string[]): string {
  const name = chain[chain.length - 1]
  return name.includes('(') ? name : chain.slice(-2).join('.')
}

/** Rows whose name has the query's characters in order, or whose file contains it. */
export function filterTrail<T extends { name: string; file: string }>(rows: readonly T[], query: string): T[] {
  const q = query.trim().toLowerCase()
  if (!q) return rows.slice()
  return rows.filter((r) => subsequence(r.name.toLowerCase(), q) || r.file.toLowerCase().includes(q))
}
