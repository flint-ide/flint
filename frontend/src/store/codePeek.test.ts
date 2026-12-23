import { beforeEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { EditorView } from '@codemirror/view'
import type { Targets } from '../lib/declaration'
import type { ClientLocation } from '../lib/lspClient'
import { remoteUri } from '../lib/remoteUri'
import { backToStep, closePeek, openPeek, openPlace, pushPeek, releaseTab, showPlace, tabOfPlace, useCodePeek } from './codePeek'
import { useEditor } from './editor'

const st = () => useEditor.getState()
const peek = () => useCodePeek.getState().peek
const loc = (path: string, line = 0): ClientLocation => ({ path, range: { start: { line, character: 2 }, end: { line, character: 5 } }, preview: '' })
const to = (symbol: string, ...paths: string[]): Targets => ({ what: 'definition', symbol, locations: paths.map((p) => loc(p)) })
const symbols = () => peek()?.steps.map((s) => s.targets.symbol)

let focused = 0
const host = { focus: () => void focused++ } as unknown as EditorView
const address = (path: string, folder = '/srv/app') => remoteUri({ machine: 'box', folder, path })!

beforeEach(() => {
  focused = 0
  useCodePeek.setState({ peek: null })
  useEditor.setState({ tabs: [], activeId: null, backStack: [], forwardStack: [], hidden: [] })
  st().openFile('/p/a.go')
})

describe('the peek', () => {
  it('goes deeper and back to where the cursor was', () => {
    openPeek(host, 7, to('A', '/p/a.go'))
    pushPeek(to('B', '/p/b.go', '/p/c.go'), 42)
    showPlace(1)
    pushPeek(to('C', '/p/d.go'), 5)
    assert.deepEqual(symbols(), ['A', 'B', 'C'])
    backToStep(1)
    assert.deepEqual([symbols(), peek()!.steps[1].index, peek()!.steps[1].head], [['A', 'B'], 1, 5])
    backToStep(-1)
    assert.deepEqual([symbols(), peek()!.steps[0].head], [['A'], 42])
  })

  it('starts another place of the list at the place, not at an old cursor', () => {
    openPeek(host, 0, to('A', '/p/a.go', '/p/b.go'))
    pushPeek(to('B', '/p/b.go'), 42)
    backToStep(0)
    showPlace(1)
    assert.deepEqual([peek()!.steps[0].index, peek()!.steps[0].head], [1, undefined])
  })

  it('is replaced by the next one', () => {
    openPeek(host, 0, to('A', '/p/a.go'))
    const { id } = peek()!
    pushPeek(to('B', '/p/b.go'), 1)
    openPeek(host, 3, to('C', '/p/c.go'))
    assert.deepEqual([symbols(), peek()!.pos, peek()!.id === id], [['C'], 3, false])
  })

  it('keeps a bounded way back', () => {
    openPeek(host, 0, to('0', '/p/a.go'))
    for (let i = 1; i <= 60; i++) pushPeek(to(`${i}`, '/p/a.go'), 0)
    assert.deepEqual([symbols()!.length, symbols()![0], symbols()!.at(-1)], [50, '11', '60'])
  })

  it('gives the focus back when it closes', () => {
    openPeek(host, 0, to('A', '/p/a.go'))
    closePeek()
    assert.deepEqual([peek(), focused], [null, 1])
  })

  it('shows a file of this computer only from one, and one on a machine only from its folder', () => {
    const mixed = to('A', '/p/b.go', address('b.go'), address('c.go', '/srv/other'))
    openPeek(host, 0, mixed)
    assert.deepEqual(peek()!.steps[0].targets.locations.map((l) => l.path), ['/p/b.go'])
    st().openRemoteFile({ machine: 'box', folder: '/srv/app', path: 'a.go' })
    openPeek(host, 0, mixed)
    assert.deepEqual(peek()!.steps[0].targets.locations.map((l) => l.path), [address('b.go')])
    closePeek()
    openPeek(host, 0, to('A', '/etc/passwd'))
    assert.equal(peek(), null)
  })
})

describe('the tab a peek reads', () => {
  it('is the one the file opens in', () => {
    st().openRemoteFile({ machine: 'box', folder: '/srv/app', path: 'a.go' })
    assert.deepEqual([tabOfPlace('/p/a.go')?.id, tabOfPlace(address('a.go'))?.id], st().tabs.map((t) => t.id))
  })

  it('goes with the peek, unless it was opened or edited meanwhile', () => {
    const [b, c, d] = ['b', 'c', 'd'].map((n) => tabOfPlace(`/p/${n}.go`)!)
    for (const tab of [b, c, d]) st().addHidden(tab)
    st().setDirty(c.id, true)
    openPlace(loc('/p/d.go', 4))
    for (const tab of [b, c, d]) releaseTab(tab.id)
    assert.deepEqual(st().tabs.map((t) => t.title).sort(), ['a.go', 'c.go', 'd.go'])
    const opened = st().tabs.find((t) => t.id === d.id)
    assert.deepEqual(opened?.kind === 'file' && [opened.reveal?.line, opened.reveal?.from, opened.reveal?.to], [5, 2, 5])
  })
})
