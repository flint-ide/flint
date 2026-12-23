import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { inRiskOrder, placesToLook, riskNotes, riskSections, unmeasuredLabel, type RiskFile } from './riskOrder'

const file = (path: string, section: string, over: Partial<RiskFile> = {}): RiskFile => ({
  path, section, group: section === 'Mechanical' ? 'mechanical' : 'look', reasons: [], why: '', tests: { state: 'none' }, hunks: [], ...over,
})
const paths = (...p: string[]) => p.map((path) => ({ path }))

describe('riskSections', () => {
  const order = [file('b.go', 'Not run by tests'), file('c.go', 'Sensitive'), file('d.go', 'Sensitive'), file('a.go', 'Mechanical')]
  it('follows the order of Go', () => {
    assert.deepEqual(
      riskSections(paths('a.go', 'b.go', 'c.go', 'd.go'), order).map((s) => [s.title, s.mechanical, s.files.map((f) => f.path)]),
      [['Not run by tests', false, ['b.go']], ['Sensitive', false, ['c.go', 'd.go']], ['Mechanical', true, ['a.go']]],
    )
  })
  it('never loses a file the order lacks, and lists none that is gone', () => {
    const got = riskSections(paths('a.go', 'new.go', 'b.go'), order)
    assert.deepEqual(got.map((s) => [s.title, s.files.length]), [['Not run by tests', 1], ['Changed just now', 1], ['Mechanical', 1]])
    assert.deepEqual(riskSections(paths('x', 'y'), []).map((s) => s.files.length), [2])
    assert.deepEqual(inRiskOrder(paths('a.go', 'new.go', 'c.go'), order).map((f) => f.path), ['c.go', 'new.go', 'a.go'])
  })
  it('has no section without files', () => assert.deepEqual(riskSections([], order), []))
})

describe('the reasons', () => {
  it('names what to look at, and the whole sentence', () => {
    const r = file('a.go', 'Not run by tests', { reasons: [{ kind: 'untested', text: 'no test ran line 4' }, { kind: 'api', text: 'changes exported A' }], why: 'all of it' })
    assert.deepEqual(riskNotes([r]).get('a.go'), { look: 'no test ran line 4; changes exported A', why: 'all of it' })
  })
  it('says when tests were not measured', () => {
    const t = (state: string) => file(state, 'x', { tests: { state } })
    for (const [states, want] of [
      [['none'], ''],
      [['measured', 'partial'], ''],
      [['unknown', 'none'], 'Tests not measured'],
      [['unknown', 'measured'], '1 file not measured'],
      [['unknown', 'unknown', 'partial'], '2 files not measured'],
    ] as const) assert.equal(unmeasuredLabel(states.map(t)), want, states.join())
  })
})

describe('placesToLook', () => {
  const reason = [{ text: 'no test ran line 9' }]
  const order = [file('a.go', 'x', { hunks: [{ from: 9, lines: 1, deleted: 0, reasons: reason }, { from: 3, lines: 2, deleted: 1, reasons: [] }, { from: 20, lines: 0, deleted: 2, reasons: [{ text: 'removes exported B' }] }] })]
  const shown = [{ fromA: 2, toA: 3, fromB: 2, toB: 4 }, { fromA: 7, toA: 7, fromB: 8, toB: 9 }, { fromA: 18, toA: 20, fromB: 19, toB: 19 }]
  it('lists the blocks with a reason', () => {
    assert.deepEqual(placesToLook(order, 'a.go', shown), [{ line: 9, text: 'no test ran line 9' }, { line: 20, text: 'removes exported B' }])
  })
  it('drops a block the diff no longer has', () => {
    assert.deepEqual(placesToLook(order, 'a.go', shown.slice(0, 1)), [])
    assert.deepEqual(placesToLook(order, 'b.go', shown), [])
    assert.deepEqual(placesToLook(undefined, 'a.go', shown), [])
  })
})
