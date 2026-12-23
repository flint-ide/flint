import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { Text } from '@codemirror/state'
import { Outline, buildOutline, Kind } from './outline'
import { stickyLines, type Layout } from './stickyLines'

const LINES = [
  'class Cart {', //            0
  '  add(', //                   1
  '    item) {', //              2
  '    a()', //                  3
  '    b()', //                  4
  '  }', //                      5
  '  one() { return 1 }', //     6
  '  last() {', //               7
  '    c()', //                  8
  '  }', //                      9
  '}', //                       10
  'function next() {', //       11
  '  d()', //                   12
  '}', //                       13
  '', //                        14
]
const doc = Text.of(LINES)
const H = 10
const range = (kind: number, name: string, first: number, last: number) => {
  const at = doc.line(first + 1).from + LINES[first].indexOf(name)
  return { name, kind, from: doc.line(first + 1).from, to: doc.line(last + 1).to, nameFrom: at, nameTo: at + name.length }
}
const outline = new Outline(
  buildOutline(doc, [
    range(Kind.class, 'Cart', 0, 10), range(Kind.method, 'add', 1, 5), range(Kind.method, 'one', 6, 6), range(Kind.method, 'last', 7, 9), range(Kind.function, 'next', 11, 13),
  ]),
  'server',
)

/** Lines of 10 px; `heights` makes some taller (wrapped), `folded` hides the lines after one. */
function layout(top: number, heights: Record<number, number> = {}, folded?: [number, number]): Layout {
  const blocks: { from: number; to: number; top: number; bottom: number }[] = []
  let y = 0
  for (let i = 0; i < LINES.length; i++) {
    const last = folded?.[0] === i ? folded[1] : i
    const height = heights[i] ?? H
    blocks.push({ from: doc.line(i + 1).from, to: doc.line(last + 1).to, top: y, bottom: y + height })
    y += height
    i = last
  }
  return {
    top, line: H,
    blockAtHeight: (h) => blocks.find((b) => h < b.bottom) ?? blocks[blocks.length - 1],
    blockAt: (pos) => blocks.find((b) => pos <= b.to)!,
  }
}
const shown = (l: Layout, max = 4) => stickyLines(outline, l, max).map((s) => outline.at(s.index).name + (s.shift ? s.shift : ''))

describe('sticky lines', () => {
  it('shows nothing at the top, and a header as soon as its line moves', () => {
    assert.deepEqual(shown(layout(0)), [])
    assert.deepEqual(shown(layout(1)), ['Cart', 'add'])
    assert.deepEqual(shown(layout(-4)), []) // the editor's padding above the first line
  })

  it('stacks nested scopes and drops them at their end', () => {
    assert.deepEqual(shown(layout(25)), ['Cart', 'add'])
    assert.deepEqual(shown(layout(45)), ['Cart', 'add-5'])
    assert.deepEqual(shown(layout(55)), ['Cart']) // one() fits on its line
    assert.deepEqual(shown(layout(65)), ['Cart', 'last'])
  })

  it('is pushed out by what follows', () => {
    assert.deepEqual(shown(layout(104)), ['Cart-4'])
    assert.deepEqual(shown(layout(109)), ['Cart-9'])
    assert.deepEqual(shown(layout(110)), [])
    assert.deepEqual(shown(layout(115)), ['next'])
  })

  it('never shows more than asked for', () => {
    assert.deepEqual(shown(layout(25), 1), ['Cart'])
    assert.deepEqual(shown(layout(25), 0), [])
  })

  it('leaves a folded function to its own line', () => {
    // Lines 1 to 5 are one line on screen.
    assert.deepEqual(shown(layout(5, {}, [1, 5])), ['Cart'])
    assert.deepEqual(shown(layout(15, {}, [1, 5])), ['Cart'])
  })

  it('counts wrapped lines by their real height', () => {
    // The class line takes three rows: its header is there from the first pixel to its end.
    assert.deepEqual(shown(layout(15, { 0: 30 })), ['Cart'])
    assert.deepEqual(shown(layout(30, { 0: 30 })), ['Cart', 'add'])
  })
})
