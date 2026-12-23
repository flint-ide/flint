// Which first lines stay at the top of the editor while their function or type is scrolled
// through (lib/stickyHeaders.ts draws them). Pure: heights in, lines out.
import type { Outline } from './outline'

/** A drawn line of the document (several lines when some are folded, or wrapped rows). */
export interface LineBlock {
  from: number
  to: number
  top: number
  bottom: number
}

export interface Layout {
  /** The height in the document at the top edge of the editor. */
  top: number
  /** The height of one header. */
  line: number
  blockAtHeight: (height: number) => LineBlock
  blockAt: (pos: number) => LineBlock
}

export interface StickyLine {
  /** The item in the outline. */
  index: number
  /** Where its line begins. */
  from: number
  /** Up to one line above its place (0 or less): the end of the item pushes it out. */
  shift: number
}

/**
 * Header k is the k-th scope around the text right under the headers before it, once its own
 * first line has gone up past that place, so a header appears exactly where its line was.
 */
export function stickyLines(outline: Outline, layout: Layout, max: number): StickyLine[] {
  const { top, line, blockAtHeight, blockAt } = layout
  const out: StickyLine[] = []
  for (let k = 0; k < max; k++) {
    const place = top + k * line
    if (place <= 0) break
    const scopes: { index: number; block: LineBlock; end: number }[] = []
    for (const index of outline.scopesAt(blockAtHeight(place).from)) {
      const item = outline.at(index)
      const block = blockAt(item.nameFrom)
      // A folded or one-line item is its own header; two items may share a first line.
      if (item.to <= block.to || scopes[scopes.length - 1]?.block.from === block.from) continue
      scopes.push({ index, block, end: item.to })
    }
    const next = scopes[k]
    if (!next || next.block.top >= place || out.some((o, i) => o.index !== scopes[i].index)) break
    out.push({ index: next.index, from: next.block.from, shift: Math.min(0, blockAt(next.end).bottom - place - line) })
  }
  return out
}
