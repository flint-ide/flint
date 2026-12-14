import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { Action, Control, Item, Table } from '../../../bindings/flint/internal/extensions/host/models'
import {
  actionMenu, bannerSeverity, controlValue, filterControl, filterTableRows, inlineActions, isLazy, lazyToLoad, matchesFilter, noteSeen,
  searchableSelect, severityOf, textToSend, treeLines, type Children, type TreeLine,
} from './viewModel'

const item = (id: string, more: Partial<Item> = {}): Item => ({ id, label: id, ...more })
const show = (lines: readonly TreeLine[]) =>
  lines.map((l) => `${'  '.repeat(l.depth)}${l.kind === 'item' ? `${l.item.label}${l.twisty === 'open' ? ' ▾' : l.twisty === 'closed' ? ' ▸' : ''}` : l.kind === 'loading' ? 'Loading…' : `! ${l.text}`}`)

// The protocol's example: a namespace with inline children, one of them lazy.
const payments = item('payments', {
  expanded: true,
  hasChildren: true,
  severity: 'error',
  badge: '1 problem',
  children: [item('payments/api', { label: 'api', hasChildren: true }), item('payments/worker', { label: 'worker', severity: 'ok' })],
})
const billing = item('billing', { hasChildren: true, children: [item('billing/cron', { label: 'cron' })] })
const tree = [payments, billing, item('loose')]

describe('the toolbar filter', () => {
  it('matches case-insensitively anywhere in the text', () => {
    assert.ok(matchesFilter('CrashLoopBackOff', 'loopback'))
    assert.ok(matchesFilter('anything', ''))
    assert.ok(!matchesFilter('api', 'worker'))
  })

  it('filters a table by the text of its cells as drawn', () => {
    const table: Table = {
      columns: [{ id: 'key', title: 'Key', type: 'text', align: 'start' }, { id: 'points', title: 'Points', type: 'number', align: 'end' }],
      rows: [{ id: 'a', cells: ['ABC-1', 1234] }, { id: 'b', cells: ['XYZ-2', 5] }],
    }
    assert.equal(filterTableRows(table, ''), table)
    assert.deepEqual(filterTableRows(table, 'abc').rows.map((r) => r.id), ['a'])
    assert.deepEqual(filterTableRows(table, '1,234').rows.map((r) => r.id), ['a'], 'a number as the cell shows it')
    assert.deepEqual(filterTableRows(table, 'nope').rows, [])
  })
})

describe('toolbar state', () => {
  const select: Control = { id: 'context', type: 'select', label: 'Context', value: 'prod', options: [{ value: 'prod', label: 'prod' }, { value: 'dev', label: 'dev' }] }
  const text: Control = { id: 'ns', type: 'text', label: 'Namespace', value: 'default', maxLength: 8 }

  it('shows the value the user chose until the next answer, else the extension’s', () => {
    assert.equal(controlValue(select, {}), 'prod')
    assert.equal(controlValue(select, { context: 'dev' }), 'dev')
    assert.equal(controlValue(select, { other: 'x' }), 'prod')
    assert.equal(controlValue({ ...select, value: undefined }, {}), '')
  })

  it('finds the filter and gives a select of more than 10 options a search field', () => {
    assert.equal(filterControl([select, { id: 'f', type: 'filter', label: 'Filter' }])?.id, 'f')
    assert.equal(filterControl([select]), undefined)
    assert.equal(filterControl(undefined), undefined)
    const many = (n: number) => ({ ...select, options: Array.from({ length: n }, (_, i) => ({ value: `v${i}`, label: `v${i}` })) })
    assert.equal(searchableSelect(many(10)), false)
    assert.equal(searchableSelect(many(11)), true)
  })

  it('sends a changed text within its length, without control characters', () => {
    assert.equal(textToSend(text, 'default', 'default'), null)
    assert.equal(textToSend(text, 'payments-and-more', 'default'), 'payments')
    assert.equal(textToSend(text, 'a\tb', 'default'), 'ab')
    assert.equal(textToSend({ ...text, maxLength: undefined }, 'x'.repeat(300), '')?.length, 256)
    assert.equal(textToSend({ ...text, disabled: true }, 'other', 'default'), null)
  })
})

describe('banners and severities', () => {
  it('know the four severities and default a banner to info', () => {
    assert.deepEqual(['info', 'ok', 'warning', 'error', 'fatal', '', undefined].map(severityOf), ['info', 'ok', 'warning', 'error', '', '', ''])
    assert.equal(bannerSeverity({ severity: 'error', text: 'Unauthorized' }), 'error')
    assert.equal(bannerSeverity({ severity: 'loud', text: 'x' }), 'info')
  })
})

describe('actions', () => {
  const actions: Action[] = [
    { id: 'logs', label: 'Logs', inline: true },
    { id: 'describe', label: 'Describe', inline: true },
    { id: 'shell', label: 'Shell', inline: true },
    { id: 'restart', label: 'Restart', separator: true, danger: true },
  ]

  it('become menu entries with a line before a separator entry and destructive ones marked', () => {
    const chosen: string[] = []
    const menu = actionMenu(actions, (id) => chosen.push(id))
    assert.deepEqual(
      menu.map((m) => (m.type === 'separator' ? '—' : `${m.label}${'danger' in m && m.danger ? ' (danger)' : ''}`)),
      ['Logs', 'Describe', 'Shell', '—', 'Restart (danger)'],
    )
    const last = menu[menu.length - 1]
    if (last.type !== 'separator' && last.type !== 'section') last.onSelect({ altKey: false, metaKey: false })
    assert.deepEqual(chosen, ['restart'])
    // A separator on the first entry draws no line.
    assert.deepEqual(actionMenu([{ id: 'a', label: 'A', separator: true }], () => {}).map((m) => m.type ?? 'item'), ['item'])
  })

  it('show at most the first 2 inline ones on the row', () => {
    assert.deepEqual(inlineActions(actions).map((a) => a.id), ['logs', 'describe'])
    assert.deepEqual(inlineActions(undefined), [])
  })
})

describe('tree rows', () => {
  it('open a node the first time its id is seen as `expanded` says, then keep the user’s choice', () => {
    const first = noteSeen({}, tree)
    assert.deepEqual(first, { payments: true, 'payments/api': false, billing: false })
    assert.equal(noteSeen(first, tree), first, 'nothing new: the same object')
    // The user closed payments; a refresh that says expanded again doesn't reopen it.
    const closed = { ...first, payments: false }
    assert.equal(noteSeen(closed, tree).payments, false)
  })

  it('draw inline children under open nodes and a lazy node’s children once loaded', () => {
    const open = { ...noteSeen({}, tree), 'payments/api': true }
    const none: Record<string, Children> = {}
    let lines = treeLines({ items: tree, tree: true, open, children: none, query: '' })
    assert.deepEqual(show(lines), ['payments ▾', '  api ▾', '    Loading…', '  worker', 'billing ▸', 'loose'])
    assert.deepEqual(lazyToLoad(lines, none), ['payments/api'])
    assert.ok(isLazy(payments.children![0]) && !isLazy(payments) && !isLazy(item('leaf')))

    const loaded: Record<string, Children> = { 'payments/api': { items: [item('pod-1'), item('pod-2')] } }
    lines = treeLines({ items: tree, tree: true, open, children: loaded, query: '' })
    assert.deepEqual(show(lines), ['payments ▾', '  api ▾', '    pod-1', '    pod-2', '  worker', 'billing ▸', 'loose'])
    assert.deepEqual(lazyToLoad(lines, loaded), [])
    assert.deepEqual(show(treeLines({ items: tree, tree: true, open, children: { 'payments/api': { error: 'timed out' } }, query: '' })).slice(0, 3), ['payments ▾', '  api ▾', '    ! timed out'])
    // Keys are paths, so an id that repeats in a lazy answer still has its own row.
    assert.equal(lines[2].key, '/payments/payments/api/pod-1')
  })

  it('show a match, its loaded ancestors open, and nothing else while filtering', () => {
    const open = noteSeen({}, tree) // billing is closed, payments/api not loaded
    const children: Record<string, Children> = { 'payments/api': { items: [item('pod-crash')] } }
    assert.deepEqual(show(treeLines({ items: tree, tree: true, open, children, query: 'CRON' })), ['billing ▾', '  cron'])
    assert.deepEqual(show(treeLines({ items: tree, tree: true, open, children, query: 'crash' })), ['payments ▾', '  api ▾', '    pod-crash'])
    // Children not loaded aren't searched.
    assert.deepEqual(show(treeLines({ items: tree, tree: true, open, children: {}, query: 'crash' })), [])
    // A matching node keeps its own open state; children that don't match are hidden.
    assert.deepEqual(show(treeLines({ items: tree, tree: true, open, children: {}, query: 'pay' })), ['payments ▾'])
  })

  it('draw a list flat, without twisties or children', () => {
    const lines = treeLines({ items: [item('a'), item('b', { hasChildren: true })], tree: false, open: {}, children: {}, query: '' })
    assert.deepEqual(lines.map((l) => (l.kind === 'item' ? [l.item.id, l.twisty, l.open] : [])), [['a', undefined, false], ['b', undefined, false]])
    assert.deepEqual(show(treeLines({ items: [item('alpha'), item('beta')], tree: false, open: {}, children: {}, query: 'ET' })), ['beta'])
  })
})
