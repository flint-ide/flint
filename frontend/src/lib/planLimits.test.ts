import { it as test } from 'node:test'
import assert from 'node:assert/strict'
import { clock, planAge, planLine, planOf, planResets, planUsed, tightest, type PlanWindow } from './planLimits'

const now = new Date(2026, 10, 2, 10, 0)
const at = (hours: number): number => now.getTime() / 1000 + hours * 3600
const w = (over: Partial<PlanWindow>): PlanWindow => ({
  engine: 'claude', name: '5-hour', used: 42, resetsAt: at(4), reportedAt: at(0), reached: false, low: false, over: false, ...over,
})

test('a window says only what was reported', () => {
  assert.equal(planUsed(w({})), '42% used')
  assert.equal(planUsed(w({ used: 100, reached: true })), 'used up')
  assert.equal(planUsed(w({ used: null })), 'nearly used up')
  assert.equal(planUsed(w({ over: true })), 'not reported since it started again')
  assert.equal(planResets(w({}), now), `resets ${clock(at(4), now)}`)
  assert.equal(planResets(w({ resetsAt: 0 }), now), '')
  assert.equal(planResets(w({ over: true }), now), '')
})

test('a line gives the time of the report, with the day when it is another one', () => {
  assert.equal(planLine(w({}), now), `5-hour window: 42% used, resets ${clock(at(4), now)} (reported ${clock(at(0), now)})`)
  assert.equal(planLine(w({ over: true }), now), '5-hour window: not reported since it started again')
  assert.ok(clock(at(72), now).length > clock(at(4), now).length)
})

test('ages', () => {
  for (const [hours, want] of [[0, 'just now'], [-0.05, '3 min ago'], [-5.5, '5 h ago'], [-50, '2 days ago']] as const) {
    assert.equal(planAge(w({ reportedAt: at(hours) }), now), want)
  }
})

test('the tightest low window of an engine is named', () => {
  const list = [w({ low: true, used: 85 }), w({ name: 'weekly', low: true, used: 91 }), w({ engine: 'codex', low: true, used: 99 }), w({ name: 'x' })]
  assert.equal(tightest(planOf(list, 'claude'))?.name, 'weekly')
  assert.equal(tightest([w({ low: true, used: null, reached: true, name: 'full' }), ...list])?.name, 'full')
  assert.equal(tightest(planOf(list, 'gemini')), undefined)
  assert.equal(tightest([w({})]), undefined)
})
