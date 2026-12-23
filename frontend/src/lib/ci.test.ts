import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  ciNotice,
  ciState,
  ciTransition,
  coerceCI,
  DEFAULT_CI,
  failedRuns,
  nextPollMs,
  pollDelay,
  MAX_POLL_ERRORS,
} from './ci'

const counts = (c: Partial<Record<'success' | 'failure' | 'pending' | 'skipped' | 'neutral', number>>) => ({
  success: 0, failure: 0, pending: 0, skipped: 0, neutral: 0, ...c,
})

describe('ciState', () => {
  it('is none without a pull request or checks', () => {
    assert.equal(ciState(null), 'none')
    assert.equal(ciState({ pr: null, counts: counts({}) }), 'none')
    assert.equal(ciState({ pr: { number: 1 }, counts: counts({}) }), 'none')
  })
  it('fails on any failure, else pends, else passes', () => {
    const pr = { number: 1 }
    assert.equal(ciState({ pr, counts: counts({ failure: 1, pending: 2 }) }), 'failure')
    assert.equal(ciState({ pr, counts: counts({ pending: 1, success: 3 }) }), 'pending')
    assert.equal(ciState({ pr, counts: counts({ success: 3, skipped: 1 }) }), 'success')
  })
})

describe('ciTransition', () => {
  it('tells only about changes seen while following', () => {
    assert.equal(ciTransition(undefined, 'failure'), null)
    assert.equal(ciTransition('pending', 'failure'), 'failed')
    assert.equal(ciTransition('success', 'failure'), 'failed')
    assert.equal(ciTransition('failure', 'failure'), null)
    assert.equal(ciTransition('pending', 'success'), 'passed')
    assert.equal(ciTransition('failure', 'success'), 'passed')
    assert.equal(ciTransition('success', 'success'), null)
    assert.equal(ciTransition('failure', 'pending'), null)
    assert.equal(ciTransition('none', 'success'), null)
  })
})

describe('nextPollMs', () => {
  it('backs off from the interval and caps it', () => {
    assert.equal(nextPollMs(30, 0, true), 30_000)
    assert.equal(nextPollMs(30, 1, true), 45_000)
    assert.equal(nextPollMs(30, 50, true), 240_000) // 8× the interval
    assert.equal(nextPollMs(600, 50, true), 1_800_000) // never more than 30 min
  })
  it('polls half as often in the background', () => {
    assert.equal(nextPollMs(30, 0, false), 60_000)
  })
})

describe('failedRuns', () => {
  it('groups failed Actions checks by run', () => {
    const runs = failedRuns([
      { name: 'test', workflow: 'CI', state: 'failure', runId: 5, jobId: 51 },
      { name: 'lint', workflow: 'CI', state: 'failure', runId: 5, jobId: 52 },
      { name: 'docs', workflow: 'Docs', state: 'success', runId: 6, jobId: 61 },
      { name: 'ext', workflow: '', state: 'failure', runId: 0, jobId: 0 },
      { name: 'e2e', workflow: 'E2E', state: 'failure', runId: 7, jobId: 0 },
    ])
    assert.deepEqual(runs, [
      { runId: 5, jobIds: [51, 52], names: ['CI / test', 'CI / lint'] },
      { runId: 7, jobIds: [], names: ['E2E / e2e'] },
    ])
  })
})

describe('pollDelay', () => {
  const base = { pollSeconds: 30, pending: true, unchanged: 0, errors: 0, focused: true, background: true }
  it('polls only while checks run', () => {
    assert.equal(pollDelay(base), 30_000)
    assert.equal(pollDelay({ ...base, pending: false }), null)
    assert.equal(pollDelay({ ...base, focused: false, background: false }), null)
    assert.equal(pollDelay({ ...base, focused: false }), 60_000)
  })
  it('backs off on errors and stops after a few in a row', () => {
    assert.equal(pollDelay({ ...base, errors: 1 }), 67_500)
    assert.ok((pollDelay({ ...base, errors: 2 }) ?? 0) > 67_500)
    assert.equal(pollDelay({ ...base, errors: MAX_POLL_ERRORS }), null)
  })
})

describe('ciNotice', () => {
  it('names the pull request and what failed', () => {
    const pr = { number: 29, title: 'feat: rate limiting' }
    assert.deepEqual(ciNotice('failed', pr, ['CI / test', 'CI / lint']), {
      title: 'CI failed: #29 feat: rate limiting',
      body: 'CI / test, CI / lint',
    })
    assert.deepEqual(ciNotice('passed', pr, []), { title: 'CI passed: #29 feat: rate limiting', body: 'All checks passed' })
    assert.equal(ciNotice('failed', pr, ['a', 'b', 'c', 'd']).body, 'a, b, c and 1 more')
  })
})

describe('coerceCI', () => {
  it('fills defaults and clamps like Go', () => {
    assert.deepEqual(coerceCI(undefined), DEFAULT_CI)
    assert.deepEqual(coerceCI({ pollSeconds: 1, logTailLines: 1e9, logErrorLines: -4, notify: false, repairAttempts: 9 }), {
      pollSeconds: 10,
      logTailLines: 1000,
      logErrorLines: 0,
      notify: false,
      repairAttempts: 5,
    })
    assert.deepEqual(coerceCI({ pollSeconds: 'x', logErrorLines: 0 }), { ...DEFAULT_CI, logErrorLines: 0 })
  })
})
