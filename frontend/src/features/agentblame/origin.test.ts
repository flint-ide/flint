import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { originNote, type Origin, type Origins } from './origin'
import { agentBlameSettings } from './settings'

const known = (o: Partial<Origin>): Origins => ({ since: 100, commits: { abc: { agent: 'claude', chat: 's', at: 100, ...o } } }) as Origins
const commit = (hash: string, time = 200, uncommitted = false) => ({ hash, time, uncommitted })

describe('agent blame', () => {
  it('says what Flint saw, and no more', () => {
    assert.equal(originNote(commit('abc'), known({})), '✦ Committed while claude ran a command')
    assert.equal(originNote(commit('abc'), known({ title: 'Fix it', original: '0123456789' })), '✦ Same change as 0123456, committed while claude ran a command for “Fix it”')
    const full = originNote(commit('abc'), known({ workflow: 'feature', step: 'Implement', gate: 'Review', approvedAt: 1_700_000_000, prompt: `do\n  this ${'x'.repeat(400)}` })).split('\n')
    assert.equal(full[1], 'Workflow feature, step Implement')
    assert.match(full[2], /^Approved in Flint at “Review”, \d{4}-/)
    assert.match(full[3], /^Prompt: do this x+…$/)
    assert.equal(full.length, 4)
  })

  it('admits what it does not know, only where it could be expected', () => {
    assert.match(originNote(commit('def'), known({})), /^No agent recorded/)
    assert.equal(originNote(commit('def', 99), known({})), '')
    assert.equal(originNote(commit('def'), { since: 0, commits: {} }), '')
    assert.equal(originNote(commit('def'), null), '')
    assert.equal(originNote(commit('abc', 200, true), known({})), '')
  })

  it('is on unless switched off', () => {
    assert.deepEqual(agentBlameSettings.coerce({ enabled: false }), { enabled: false })
    assert.deepEqual(agentBlameSettings.coerce('x'), { enabled: true })
  })
})
