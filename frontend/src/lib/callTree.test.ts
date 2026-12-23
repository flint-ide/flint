import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { lsp } from '../wails/models'
import { callRows, callTarget, emptyCallTree, nextCall, parentRow, setLevel, setOpen, type CallTree } from './callTree'

const at = (path: string, line: number): lsp.Location => ({ path, preview: '', range: { start: { line, character: 0 }, end: { line, character: 1 } } })
const fn = (id: number, sites: lsp.Location[] = []): lsp.CallItem => ({ id, name: `f${id}`, detail: '', kind: 12, definition: at('/a.go', id), sites })
const ready = (items: lsp.CallItem[], total = items.length) => ({ state: 'ready' as const, items, total })
const show = (tree: CallTree) =>
  callRows([fn(1)], tree, 'Nothing').map((r) => `${' '.repeat(r.depth)}${r.type === 'call' ? `${r.item.name} ${r.twisty}` : r.text}`)

describe('call hierarchy', () => {
  it('shows what was opened, loading, failed and cut', () => {
    assert.deepEqual(show(emptyCallTree), ['f1 closed'])
    let tree = setLevel(setOpen(emptyCallTree, 1, true), 1, { state: 'loading', items: [], total: 0 })
    assert.deepEqual(show(tree), ['f1 open', ' Loading…'])
    tree = setLevel(tree, 1, ready([fn(2), fn(3)], 9))
    assert.deepEqual(show(tree), ['f1 open', ' f2 closed', ' f3 closed', ' The first 2 of 9'])
    tree = setLevel(setOpen(tree, 3, true), 3, { state: 'failed', items: [], total: 0, error: 'gone' })
    assert.deepEqual(show(tree), ['f1 open', ' f2 closed', ' f3 open', '  gone', ' The first 2 of 9'])
    assert.deepEqual(show(setOpen(tree, 1, false)), ['f1 closed'])
  })

  it('says it only under the root when there is nothing', () => {
    let tree = setLevel(setOpen(emptyCallTree, 1, true), 1, ready([]))
    assert.deepEqual(show(tree), ['f1 none', ' Nothing'])
    tree = setLevel(setOpen(setLevel(tree, 1, ready([fn(2)])), 2, true), 2, ready([]))
    assert.deepEqual(show(tree), ['f1 open', ' f2 none'])
  })

  it('moves over notes and up to the parent', () => {
    let tree = setLevel(setOpen(emptyCallTree, 1, true), 1, ready([fn(2), fn(3)], 9))
    tree = setLevel(setOpen(tree, 2, true), 2, { state: 'loading', items: [], total: 0 })
    const rows = callRows([fn(1)], tree, '') // f1, f2, Loading…, f3, The first…
    assert.equal(nextCall(rows, 1, 1), 3)
    assert.equal(nextCall(rows, 3, -1), 1)
    assert.equal(nextCall(rows, 3, 1), 3)
    assert.equal(nextCall(rows, 0, -1), 0)
    assert.equal(parentRow(rows, 3), 0)
    assert.equal(parentRow(rows, 0), 0)
  })

  it('leads to the call of a caller and to the declaration of a called function', () => {
    const item = fn(2, [at('/b.go', 7), at('/b.go', 9)])
    assert.equal(callTarget(item, false).path, '/b.go')
    assert.equal(callTarget(item, false).range.start.line, 7)
    assert.equal(callTarget(item, true).path, '/a.go')
    assert.equal(callTarget(fn(1), false).path, '/a.go')
  })
})
