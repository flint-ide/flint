import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import type { ClientLocation } from './lspClient'
import { MAX_PEEK_PLACES, countOf, covers, decide, declarationTargets, implementable, nextPlace, placeRows, placesOf, type Targets } from './declaration'

const loc = (path: string, line: number, from = 0, to = from + 4): ClientLocation => ({ path, range: { start: { line, character: from }, end: { line, character: to } }, preview: `line ${line}` })
const FILE = '/p/a.go'
const symbol = (kind: number, depth: number, line: number) => ({ kind, depth, selection: loc('', line, 5, 9).range }) as never

describe('covers', () => {
  const at = (line: number, character: number) => covers(loc(FILE, 3, 5, 9), FILE, { line, character })
  it('takes the name and the place right after it', () => {
    assert.deepEqual([at(3, 4), at(3, 5), at(3, 9), at(3, 10), at(2, 6), at(4, 6)], [false, true, true, false, false, false])
  })
  it('is about one document: the same position elsewhere does not count', () => {
    assert.equal(covers(loc('/p/b.go', 3, 5, 9), FILE, { line: 3, character: 6 }), false)
    const uri = 'flint-remote://box/%2Fsrv/a.go'
    assert.equal(covers(loc(uri, 3, 5, 9), uri, { line: 3, character: 6 }), true)
  })
  it('takes the inside of a range of several lines', () => {
    const wide = { path: FILE, range: { start: { line: 1, character: 8 }, end: { line: 3, character: 2 } }, preview: '' }
    assert.equal(covers(wide, FILE, { line: 2, character: 90 }), true)
    assert.equal(covers(wide, FILE, { line: 1, character: 7 }), false)
    assert.equal(covers(wide, FILE, { line: 3, character: 3 }), false)
  })
})

describe('implementable', () => {
  // interface Store (0) { Get (1) }, class Base (2) { run (3) }, struct Disk (4) { Path (5) }, func New (6)
  const symbols = [symbol(11, 0, 0), symbol(6, 1, 1), symbol(5, 0, 2), symbol(6, 1, 3), symbol(23, 0, 4), symbol(8, 1, 5), symbol(12, 0, 6)]
  it('takes interfaces and the members of interfaces and classes', () => {
    const takes = [0, 1, 2, 3, 4, 5, 6, 7].filter((line) => implementable(symbols, { line, character: 6 }))
    assert.deepEqual(takes, [0, 1, 3])
  })
  it('takes no position off a name', () => assert.equal(implementable(symbols, { line: 0, character: 2 }), false))
})

describe('declarationTargets', () => {
  const at = { line: 3, character: 6 }
  const here = loc(FILE, 3, 5, 9)
  const client = (over: object) => ({ key: FILE, definition: async () => [here], references: async () => [], ...over })
  const fails = async () => {
    throw new Error('it cannot')
  }

  it('is the definition when asked elsewhere, and asks for nothing more', async () => {
    const t = await declarationTargets(client({ definition: async () => [loc(FILE, 9)], references: fails }), at, 'x')
    assert.deepEqual(t, { what: 'definition', symbol: 'x', locations: [loc(FILE, 9)] })
  })
  it('is the usages on the definition, without the definition itself', async () => {
    const t = await declarationTargets(client({ references: async () => [here, loc(FILE, 7)] }), at, 'x')
    assert.deepEqual(t, { what: 'usages', symbol: 'x', locations: [loc(FILE, 7)], implementations: [] })
  })
  it('is the usages when the place is one of several definitions (merged declarations)', async () => {
    const t = await declarationTargets(client({ definition: async () => [loc(FILE, 1), here], references: async () => [loc(FILE, 7)] }), at, 'x')
    assert.equal(t.what, 'usages')
  })
  it('adds the implementations of an interface', async () => {
    const t = await declarationTargets(client({ references: async () => [loc(FILE, 7)], documentSymbols: async () => [symbol(11, 0, 3)], implementation: async () => [here, loc(FILE, 8)] }), at, 'x')
    assert.deepEqual(placesOf(t).map((l) => l.range.start.line), [8, 7])
  })
  it('lists a place once when the server gives it as an implementation and a usage', async () => {
    const t = await declarationTargets(client({ references: async () => [loc(FILE, 8), loc(FILE, 7)], documentSymbols: async () => [symbol(11, 0, 3)], implementation: async () => [loc(FILE, 8)] }), at, 'x')
    assert.deepEqual([t.locations, t.implementations], [[loc(FILE, 7)], [loc(FILE, 8)]])
  })
  it('asks for no implementations of what nobody can implement', async () => {
    const t = await declarationTargets(client({ documentSymbols: async () => [symbol(12, 0, 3)], implementation: async () => [loc(FILE, 8)] }), at, 'x')
    assert.deepEqual(t.implementations, [])
  })
  it('keeps the usages when the server cannot give the outline or the implementations', async () => {
    for (const over of [{ documentSymbols: fails, implementation: fails }, { documentSymbols: async () => [symbol(11, 0, 3)], implementation: fails }]) {
      const t = await declarationTargets(client({ references: async () => [loc(FILE, 7)], ...over }), at, 'x')
      assert.deepEqual([t.what, t.locations.length, t.implementations], ['usages', 1, []])
    }
  })
  it('gives the implementations alone when the server has no usages to give, and its error without either', async () => {
    const t = await declarationTargets(client({ references: fails, documentSymbols: async () => [symbol(11, 0, 3)], implementation: async () => [loc(FILE, 8)] }), at, 'x')
    assert.deepEqual([t.what, t.locations.length], ['implementations', 1])
    await assert.rejects(declarationTargets(client({ references: fails }), at, 'x'), /it cannot/)
  })
})

describe('decide', () => {
  const t = (what: Targets['what'], locations: number, implementations = 0): Targets => ({
    what, symbol: 'Total', locations: Array.from({ length: locations }, (_, i) => loc(FILE, i)), implementations: Array.from({ length: implementations }, (_, i) => loc(FILE, 50 + i)),
  })
  it('goes to the only place, lists several and says when there is none', () => {
    assert.deepEqual(decide(t('usages', 1)), { go: loc(FILE, 0) })
    assert.equal(decide(t('usages', 2)), 'list')
    assert.deepEqual(decide(t('usages', 0)), { say: 'No usages found for Total' })
    assert.deepEqual(decide({ ...t('definition', 0), symbol: '' }), { say: 'No definition found' })
  })
  it('lists implementations next to usages, and an implementation of something unused', () => {
    assert.equal(decide(t('usages', 1, 1)), 'list')
    assert.equal(decide(t('usages', 0, 1)), 'list')
  })
})

describe('placeRows', () => {
  it('groups by file in sections, with places numbered as in placesOf', () => {
    const t: Targets = { what: 'usages', symbol: 'x', locations: [loc('/p/a.go', 1), loc('/p/b.go', 2), loc('/p/a.go', 3)], implementations: [loc('/p/c.go', 4)] }
    const rows = placeRows(t)
    assert.deepEqual(rows.map((r) => (r.type === 'file' ? r.path : r.type === 'place' ? r.index : r.label)), ['1 implementation', '/p/c.go', 0, '3 usages', '/p/a.go', 1, 3, '/p/b.go', 2])
    for (const r of rows) if (r.type === 'place') assert.equal(placesOf(t)[r.index].range.start.line + 1, r.line)
    assert.deepEqual([nextPlace(rows, 1, 1), nextPlace(rows, 3, 1), nextPlace(rows, 2, 1), nextPlace(rows, 0, -1)], [3, 2, 2, 0])
  })
  it('is bounded, and says so', () => {
    const rows = placeRows({ what: 'usages', symbol: 'x', locations: Array.from({ length: MAX_PEEK_PLACES + 9 }, (_, i) => loc(FILE, i)) })
    assert.equal(rows.filter((r) => r.type === 'place').length, MAX_PEEK_PLACES)
    assert.equal(rows.at(-1)?.type, 'note')
  })
  it('counts in words', () => assert.deepEqual([countOf('usages', 1), countOf('usages', 2), countOf('definition', 2)], ['1 usage', '2 usages', '2 definitions']))
})
