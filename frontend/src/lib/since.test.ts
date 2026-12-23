import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { createLooks, LEAVE_AFTER_MS, sinceHint, sinceLabel, sinceText, type Since } from './since'

const since = (over: Partial<Since>): Since => ({
  from: Date.parse('2026-12-01T10:00:00Z'), turns: 0, steps: [], fileCount: 0, files: [], added: 0, deleted: 0, uncounted: false,
  tests: { runs: 0, failed: false, names: [] }, questions: 0, tokens: 0, costUsd: 0, estimated: false, ...over,
})

describe('sinceText', () => {
  const cases: [string, Partial<Since>, string][] = [
    ['a chat', { turns: 2, fileCount: 5, added: 120, deleted: 8, tests: { runs: 3, failed: true, names: ['TestLimit'] }, questions: 1, tokens: 9000, costUsd: 0.42 },
      '1 question waiting for you · 2 turns · 5 files changed +120 −8 · 3 test runs, the last one failed (TestLimit) · $0.420'],
    ['one of each', { turns: 1, fileCount: 1, tests: { runs: 1, failed: false, names: [] }, costUsd: 0.05, estimated: true }, '1 turn · 1 file changed · a test run passed · ~$0.050'],
    ['a run', { steps: [{ title: 'Plan', failed: false }, { title: 'Build', failed: false }, { title: 'Test', failed: true }] }, 'done: Plan, Build · failed: Test'],
    ['tokens when no cost is known', { turns: 1, tokens: 12300 }, '1 turn · 12k tokens'],
  ]
  for (const [name, over, want] of cases) it(name, () => assert.equal(sinceText(since(over)), want))

  it('says when, and which files', () => {
    const s = since({ fileCount: 3, uncounted: true, files: [{ path: 'a.go', added: 2, deleted: 1, counted: true }, { path: 'b.png', added: 0, deleted: 0, counted: false }] })
    assert.equal(sinceLabel(s, Date.parse('2026-12-01T10:12:30Z')), 'Since you last looked, 12m ago')
    assert.match(sinceHint(s), /^a\.go \+2 −1\nb\.png\n…and 1 more file\nFiles that changed/)
    assert.equal(sinceHint(since({ turns: 1 })), 'Counted by Flint; no agent was asked.')
  })
})

describe('createLooks', () => {
  const setup = () => {
    const log: string[] = []
    let timers: { fn: () => void; ms: number }[] = []
    const looks = createLooks(
      { left: (t) => log.push(`left ${t}`), back: (t) => log.push(`back ${t}`) },
      { set: (fn, ms) => { const t = { fn, ms }; timers.push(t); return t }, clear: (t) => { timers = timers.filter((x) => x !== t) } },
    )
    const wait = () => { const due = timers; timers = []; due.forEach((t) => { assert.equal(t.ms, LEAVE_AFTER_MS); t.fn() }) }
    return { log, looks, wait }
  }

  it('tells when a tab is left and when the user is back', () => {
    const { log, looks, wait } = setup()
    looks.look('a')
    looks.look('a')
    looks.look('b')
    wait()
    looks.look('')
    wait()
    looks.look('a')
    assert.deepEqual(log, ['back a', 'back b', 'left a', 'left b', 'back a'])
  })

  it('a short look elsewhere is not leaving', () => {
    const { log, looks, wait } = setup()
    looks.look('a')
    looks.look('b')
    looks.look('a')
    wait()
    assert.deepEqual(log, ['back a', 'back b', 'left b'])
  })
})
