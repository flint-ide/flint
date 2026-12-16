import type { ChangeSpec, Text } from '@codemirror/state'

/** A changed block as the Go diff reports it: 0-based, half-open line ranges (A = HEAD, B = document). */
export interface ChangeBlock {
  fromA: number
  toA: number
  fromB: number
  toB: number
}

/** Lines of a text the way the Go diff splits them: on "\n", dropping a "\r" before it. */
export function splitBaseLines(base: string): string[] {
  return base.split('\n').map((l) => (l.endsWith('\r') ? l.slice(0, -1) : l))
}

/** The block a gutter marker on 0-based document line `line` stands for (a deletion marks the line after it). */
export function blockAtLine(blocks: ChangeBlock[], line: number, docLines: number): ChangeBlock | undefined {
  return blocks.find((b) => (b.fromB < b.toB ? line >= b.fromB && line < b.toB : Math.min(b.fromB, docLines - 1) === line))
}

/** The edit that puts the HEAD lines of `block` back into `doc`. `lineBreak` is the document's line separator. */
export function revertChange(doc: Text, base: string, block: ChangeBlock, lineBreak: string): ChangeSpec {
  const old = splitBaseLines(base).slice(block.fromA, block.toA)
  const text = old.join(lineBreak)
  if (block.fromB < block.toB) {
    const from = doc.line(block.fromB + 1).from
    const to = doc.line(block.toB).to
    if (old.length) return { from, to, insert: text }
    // Added lines with nothing to restore: drop them with one line break.
    if (block.toB < doc.lines) return { from, to: doc.line(block.toB + 1).from }
    if (block.fromB > 0) return { from: doc.line(block.fromB).to, to }
    return { from, to }
  }
  if (block.fromB < doc.lines) return { from: doc.line(block.fromB + 1).from, insert: text + lineBreak }
  return { from: doc.length, insert: lineBreak + text }
}
