import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { canKeepGreen, repairIsOn, repairLine, type CIRepairView } from './ciRepair'

const loop = (r: Partial<CIRepairView>): CIRepairView => ({ state: 'watching', reason: '', green: false, tries: 0, limit: 3, autoPush: false, ...r })

describe('repairLine', () => {
  it('says what the loop does in one line', () => {
    assert.equal(repairLine(loop({})).text, 'Keeping CI green')
    assert.equal(repairLine(loop({ tries: 1 })).text, 'Keeping CI green')
    assert.equal(repairLine(loop({ state: 'working', tries: 1 })).text, 'Repairing CI · try 1 of 3')
    assert.match(repairLine(loop({ tries: 1 })).title, /1 of 3 tries used/)
    assert.match(repairLine(loop({ autoPush: true })).title, /without asking/)
    assert.match(repairLine(loop({ state: 'working' })).title, /asks you before each push/)
  })
  it('asks for the push only when a commit waits', () => {
    const waits = repairLine(loop({ state: 'push', tries: 2 }))
    assert.deepEqual([waits.text, waits.push, waits.end], ['CI fix ready', true, 'Stop'])
    assert.equal(repairLine(loop({ state: 'push', reason: 'a.env seems to hold a credential' })).text, 'CI fix ready · a.env seems to hold a credential')
    assert.equal(repairLine(loop({ state: 'working' })).push, false)
  })
  it('tells why it stopped, and is then only dismissed', () => {
    const l = repairLine(loop({ state: 'stopped', reason: 'the same failure came back', tries: 1 }))
    assert.deepEqual([l.text, l.end], ['CI repair stopped: the same failure came back', 'Dismiss'])
    assert.match(l.title, /after try 1 of 3/)
    assert.equal(repairLine(loop({ state: 'stopped', green: true, tries: 1 })).text, 'CI repair done')
  })
})

describe('canKeepGreen', () => {
  it('offers it for an open pull request that is not green, once', () => {
    assert.equal(canKeepGreen(null, 'OPEN', 'failure'), true)
    assert.equal(canKeepGreen(undefined, 'OPEN', 'pending'), true)
    assert.equal(canKeepGreen(loop({ state: 'stopped' }), 'OPEN', 'failure'), true)
    assert.equal(canKeepGreen(loop({}), 'OPEN', 'failure'), false)
    assert.equal(canKeepGreen(null, 'OPEN', 'success'), false)
    assert.equal(canKeepGreen(null, 'MERGED', 'failure'), false)
    assert.equal(canKeepGreen(null, undefined, undefined), false)
  })
  it('counts a loop that waits for the push as on', () => {
    assert.equal(repairIsOn(loop({ state: 'push' })), true)
    assert.equal(repairIsOn(loop({ state: 'stopped' })), false)
    assert.equal(repairIsOn(null), false)
  })
})
