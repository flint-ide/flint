import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { growth, perCall } from './growth'

// A fake clock that advances only by the steps the measured code takes.
function fakeClock() {
  let t = 0
  return { now: () => t, step: (n: number) => { t += n } }
}

describe('growth', () => {
  it('tells linear work from quadratic', () => {
    const linear = fakeClock()
    assert.equal(growth((n) => n, (n) => linear.step(n / 1000), 4000, 8, linear.now), 8)
    const quadratic = fakeClock()
    assert.equal(growth((n) => n, (n) => quadratic.step((n / 1000) ** 2), 4000, 8, quadratic.now), 64)
  })
  it('repeats cheap calls until a round is long enough', () => {
    const c = fakeClock()
    let calls = 0
    assert.equal(perCall(() => { calls++; c.step(1) }, c.now, 2, 5), 1)
    assert.equal(calls, 10)
  })
  it('drops a round that was preempted', () => {
    const c = fakeClock()
    let call = 0
    // The second round's call is interrupted for 1000 steps.
    assert.equal(perCall(() => { c.step(++call === 2 ? 1010 : 10) }, c.now, 3, 5), 10)
  })
})
