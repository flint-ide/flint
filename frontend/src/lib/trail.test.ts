import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { EditorState } from '@codemirror/state'
import { ensureSyntaxTree } from '@codemirror/language'
import { go } from '@codemirror/lang-go'
import { Outline, buildOutline } from './outline'
import { treeSymbols } from './outlineTree'
import { addVisit, filterTrail, findPlace, placeAt, placeName, type Place } from './trail'

function open(text: string) {
  const state = EditorState.create({ doc: text, extensions: go().language })
  const tree = ensureSyntaxTree(state, state.doc.length, 5000)!
  return { state, outline: new Outline(buildOutline(state.doc, treeSymbols(state.doc, tree, 'go')), 'tree') }
}

const LOAD = ['func (s *Store) Load() {', '\ta := 1', '\tb := 2', '}', ''].join('\n')
const RUN = ['func run() {', '\tstart()', '}', ''].join('\n')
const FILE = `package p\n\nconst Max = 3\n\n${LOAD}\n${RUN}`
const at = (text: string, part: string) => text.indexOf(part)
const place = (path: string, name: string): Place => ({ path, chain: [name], below: 0, column: 0, line: 1 })

describe('the trail', () => {
  it('names a place after its function, and none outside of one', () => {
    const { state, outline } = open(FILE)
    assert.deepEqual(placeAt(state, outline, '/a.go', at(FILE, 'b := 2')), { path: '/a.go', chain: ['Store.Load'], below: 2, column: 1, line: 7 })
    assert.equal(placeAt(state, outline, '/a.go', at(FILE, 'Max')), null)
    assert.equal(placeAt(state, Outline.empty, '/a.go', at(FILE, 'b := 2')), null)
  })

  it('finds it again after edits above, inside and around it', () => {
    const before = open(FILE)
    const was = placeAt(before.state, before.outline, '/a.go', at(FILE, 'b := 2'))!
    const text = (s: string) => {
      const now = open(s)
      const pos = findPlace(now.state, now.outline, was)
      return pos < 0 ? null : now.state.doc.lineAt(pos).text.trim()
    }
    assert.equal(text(FILE), 'b := 2')
    assert.equal(text(`package p\n\n${RUN}\n// more\n\n${LOAD}`), 'b := 2')
    assert.equal(text(FILE.replace('\ta := 1\n\tb := 2\n', '')), '}') // the function got shorter: its last line
    assert.equal(text(FILE.replace('Load', 'Read')), null)
  })

  it('takes the nearest of two functions with one name', () => {
    const inits = `package p\n\nfunc init() {\n\tone()\n}\n\nfunc init() {\n\ttwo()\n}\n`
    const { state, outline } = open(inits)
    for (const part of ['one()', 'two()']) {
      const found = findPlace(state, outline, placeAt(state, outline, '/a.go', at(inits, part))!)
      assert.equal(found, at(inits, part))
    }
  })

  it('lists a function once, newest first, and forgets the oldest', () => {
    let trail: readonly Place[] = []
    for (const p of [place('/a', 'x'), place('/b', 'x'), place('/a', 'y'), { ...place('/a', 'x'), below: 4 }]) trail = addVisit(trail, p)
    assert.deepEqual(trail.map((p) => p.path + p.chain[0] + p.below), ['/ax4', '/ay0', '/bx0'])
    for (let i = 0; i < 80; i++) trail = addVisit(trail, place('/many', `f${i}`))
    assert.equal(trail.length, 50)
    assert.equal(trail[0].chain[0], 'f79')
  })

  it('shows what a function is in, unless its name says it all', () => {
    assert.equal(placeName(['run']), 'run')
    assert.equal(placeName(['Store.Load']), 'Store.Load')
    assert.equal(placeName(['OrderBook', 'submit', 'send']), 'submit.send')
    assert.equal(placeName(["describe('a')", "it('works')"]), "it('works')")
  })

  it('filters by name in order, or by file', () => {
    const rows = [{ name: 'Store.Load', file: 'db/store.go' }, { name: 'planPytest', file: 'cover/plan.go' }]
    const names = (q: string) => filterTrail(rows, q).map((r) => r.name)
    assert.deepEqual(names(' '), ['Store.Load', 'planPytest'])
    assert.deepEqual(names('slo'), ['Store.Load'])
    assert.deepEqual(names('COVER/'), ['planPytest'])
    assert.deepEqual(names('zz'), [])
  })
})
