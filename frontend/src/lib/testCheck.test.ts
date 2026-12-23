import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { factText, factTitle, hasTests, stillPasses, stillPassesPrompt, taskCheckNote, type TestCheckInfo } from './testCheck'

const check = (over: Partial<TestCheckInfo> = {}): TestCheckInfo => ({
  test: 'TestLimit', file: 'a_test.go', verdict: 'passes', text: 'Still passes without the change', detail: '', output: '', stale: '', ...over,
})

describe('a test without the change', () => {
  it('says first that a result is of other code', () => {
    assert.equal(factText(check()), 'Still passes without the change')
    assert.equal(factText(check({ stale: 'the code changed since' })), 'Out of date: still passes without the change')
    assert.equal(factTitle(check({ stale: 'the code changed since', detail: 'In a copy' })), 'The code changed since\nIn a copy')
    assert.equal(factTitle(check()), '')
  })

  it('offers the agent only what it can act on', () => {
    assert.equal(stillPasses(check()), true)
    for (const verdict of ['fails', 'broken', 'unknown', '', 'Passes']) assert.equal(stillPasses(check({ verdict })), false)
  })

  it('names the test, its file and what was taken out in the draft', () => {
    const p = stillPassesPrompt(check({ detail: 'In a copy of the worktree, back as before the task: a.go' }))
    assert.match(p, /^The test TestLimit in a_test\.go still passes when the change of this task is taken out \(in a copy of the worktree, back as before the task: a\.go\)\./)
    assert.match(stillPassesPrompt(check({ file: '' })), /^The test TestLimit still passes when the change of this task is taken out\. /)
  })

  it('finds the changed tests Flint can run', () => {
    for (const path of ['a_test.go', 'x/test_a.py', 'x/a_test.py', 'src/a.test.ts', 'a.spec.mjs', 'src/__tests__/a.jsx']) assert.equal(hasTests([{ path: 'a.go' }, { path }]), true, path)
    for (const path of ['a.go', 'latest.py', 'testdata/a.json', 'a_test.rb', 'conftest.py', 'src/__tests__/a.snap']) assert.equal(hasTests([{ path }]), false, path)
  })

  it('says what the rows cannot', () => {
    assert.equal(taskCheckNote({ tests: [check()], left: 0, why: '', stale: '' }), '')
    assert.equal(taskCheckNote({ tests: [check()], left: 3, why: '', stale: 'the code changed since' }), 'Out of date: the code changed since. 3 more not checked')
    assert.equal(taskCheckNote({ tests: null, left: 0, why: '', stale: '' }), 'No changed test was found')
    assert.equal(taskCheckNote({ tests: [], left: 0, why: 'only prose changed', stale: '' }), 'Could not tell whether the changed tests fail without the change: only prose changed')
  })
})
