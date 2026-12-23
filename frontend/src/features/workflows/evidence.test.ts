import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { checkAgainLabel, evidenceCounts, evidenceState, evidenceTargets, EVIDENCE_STATES, otherChecks, showsAtOnce, type GateCheckInfo, type GateEvidenceInfo } from './evidence'

const row = (over: Partial<GateEvidenceInfo> = {}): GateEvidenceInfo => ({
  criterion: 1, text: 'It works', state: 'checked', detail: '', claim: '', by: 'Implement', index: 2, task: 't1', step: 'test', path: '', image: false, check: '', answer: '', test: '', testing: false, testCheck: null, ...over,
})

describe('evidence at a gate', () => {
  it('counts the states in the order of the rows', () => {
    assert.equal(evidenceCounts([row(), row({ state: 'claimed' }), row({ state: 'missing' }), row({ state: 'missing' })]), '2 missing, 1 claimed by the agent, 1 checked by Flint')
    assert.equal(evidenceCounts([row({ state: 'stale' })]), '1 out of date')
  })

  it('never shows a state it does not know as checked', () => {
    for (const s of ['', 'Checked', 'verified', 'constructor', '__proto__']) assert.equal(evidenceState(s), 'missing')
    // Only one state has the colour of success.
    assert.deepEqual(Object.values(EVIDENCE_STATES).filter((s) => s.tone === 'green').map((s) => s.label), ['Checked by Flint'])
  })

  it('leads to the evidence, and to the changes unless Flint checked it', () => {
    const step = { kind: 'step', index: 2 }
    const changes = { kind: 'changes', task: 't1' }
    assert.deepEqual(evidenceTargets(row()), [step])
    assert.deepEqual(evidenceTargets(row({ state: 'stale' })), [step, changes])
    assert.deepEqual(evidenceTargets(row({ state: 'claimed' })), [step, changes])
    assert.deepEqual(evidenceTargets(row({ state: 'missing', index: -1 })), [changes])
    assert.deepEqual(evidenceTargets(row({ check: 'limit' })), [])
  })

  it('lists the checks no criterion names, and says when Flint asks first', () => {
    const check = (id: string, asks = false): GateCheckInfo => ({ id, title: id, expects: 'expects 200', file: 'a.http', state: 'missing', detail: '', answer: '', asks })
    assert.deepEqual(otherChecks([check('a'), check('b')], [row({ check: 'b' }), row()]).map((c) => c.id), ['a'])
    assert.equal(checkAgainLabel([check('a')], false), 'Check again')
    assert.equal(checkAgainLabel([check('a'), check('b', true)], false), 'Check again…')
    assert.equal(checkAgainLabel([check('a', true)], true), 'Checking…')
  })

  it('shows an image at once only when Go checked its size', () => {
    for (const p of ['a/limit.png', 'B.JPG', 'c.jpeg', 'd.gif']) assert.equal(showsAtOnce(p), true)
    for (const p of ['a.svg', 'b.webp', 'c.bmp', 'png', 'x.png.svg']) assert.equal(showsAtOnce(p), false)
  })
})
