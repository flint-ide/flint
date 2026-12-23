import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { applyNodes, countTests, emptyTree, failedNodes, nodeRequest, rerunFailedRequest, statusOf, type TestNode } from './runTree'

const go = (id: string, status: TestNode['status'], extra: Partial<TestNode> = {}): TestNode => ({
  id,
  name: id.split('/').pop()!,
  kind: 'test',
  status,
  dir: '/p/calc',
  ...extra,
})

describe('runTree', () => {
  const tree = applyNodes(emptyTree, [
    go('calc', 'running', { kind: 'package' }),
    go('calc::TestA', 'running', { parent: 'calc', test: 'TestA' }),
    go('calc::TestA/one', 'failed', { parent: 'calc::TestA', test: 'TestA/one' }),
    go('calc::TestA/two', 'passed', { parent: 'calc::TestA', test: 'TestA/two' }),
    go('calc::TestB', 'skipped', { parent: 'calc', test: 'TestB' }),
    go('calc::TestA', 'failed', { parent: 'calc', test: 'TestA' }),
    go('calc', 'failed', { kind: 'package' }),
  ])

  it('keeps arrival order and replaces updated nodes', () => {
    assert.deepEqual(tree.children[''], ['calc'])
    assert.deepEqual(tree.children['calc'], ['calc::TestA', 'calc::TestB'])
    assert.equal(tree.nodes['calc::TestA'].status, 'failed')
  })

  it('does not mutate the previous tree', () => {
    const next = applyNodes(tree, [go('calc::TestC', 'passed', { parent: 'calc', test: 'TestC' })])
    assert.equal(tree.children['calc'].length, 2)
    assert.equal(next.children['calc'].length, 3)
  })

  it('counts leaf tests only', () => {
    assert.deepEqual(countTests(tree), { passed: 1, failed: 1, skipped: 1, running: 0, total: 3 })
  })

  it('reports the innermost failures and reruns them', () => {
    assert.deepEqual(failedNodes(tree).map((n) => n.id), ['calc::TestA/one'])
    assert.deepEqual(rerunFailedRequest(tree, { lang: 'go', dirs: ['/p'] }), { lang: 'go', dirs: ['/p/calc'], tests: ['TestA/one'] })
  })

  it('reruns a whole package after a build failure', () => {
    const broken = applyNodes(emptyTree, [go('x', 'failed', { kind: 'package', dir: '/p/x' })])
    assert.deepEqual(rerunFailedRequest(broken, { lang: 'go', dirs: ['/p/x'] }), { lang: 'go', dirs: ['/p/x'], tests: [] })
    assert.equal(rerunFailedRequest(emptyTree, { lang: 'go', dirs: ['/p'] }), null)
  })

  it('keeps the file of a JS run', () => {
    const js = applyNodes(emptyTree, [{ id: 's › t', name: 't', kind: 'test', status: 'failed', test: 's t', dir: '/p/web' }])
    const last = { lang: 'js' as const, dirs: ['/p/web/src'], file: '/p/web/src/a.test.ts' }
    assert.deepEqual(rerunFailedRequest(js, last), { ...last, tests: ['s t'] })
    assert.deepEqual(nodeRequest(js.nodes['s › t'], last), { ...last, tests: ['s t'] })
    assert.deepEqual(rerunFailedRequest(js, { ...last, related: ['/p/a.ts'] }), { ...last, tests: ['s t'] })
  })

  it('reruns pytest tests by name and test files as a whole', () => {
    const last = { lang: 'py' as const, dirs: ['/p'], related: ['/p/a.py'] }
    const test = 'tests/test_a.py::test_b[1]'
    const py = applyNodes(emptyTree, [
      { id: 'f', name: 'tests/test_a.py', kind: 'package', status: 'failed', file: '/p/tests/test_a.py' },
      { id: 't', parent: 'f', name: 'test_b[1]', kind: 'test', status: 'failed', test, file: '/p/tests/test_a.py' },
    ])
    assert.deepEqual(rerunFailedRequest(py, last), { lang: 'py', dirs: ['/p'], tests: [test] })
    assert.deepEqual(nodeRequest(py.nodes.t, last), { lang: 'py', dirs: ['/p'], tests: [test] })
    assert.deepEqual(nodeRequest(py.nodes.f, last), { lang: 'py', dirs: ['/p'], file: '/p/tests/test_a.py', tests: [] })
  })

  it('limits a rerun to the files the runner named', () => {
    const inFile = (file: string, id: string, status: TestNode['status']): TestNode => ({ id: `${file}/${id}`, name: id, kind: 'test', test: id, file, status, dir: '/w' })
    const tree = applyNodes(emptyTree, [inFile('/w/a.test.ts', 'adds', 'failed'), inFile('/w/b.test.ts', 'adds', 'passed')])
    const last = { lang: 'js' as const, dirs: ['/w'] }
    assert.deepEqual(rerunFailedRequest(tree, last), { lang: 'js', dirs: ['/w'], file: '/w/a.test.ts', tests: ['adds'] })
    const two = applyNodes(tree, [inFile('/w/b.test.ts', 'adds', 'failed')])
    assert.deepEqual(rerunFailedRequest(two, { ...last, file: '/w/c.test.ts' }), { lang: 'js', dirs: ['/w'], files: ['/w/a.test.ts', '/w/b.test.ts'], tests: ['adds'] })
    assert.deepEqual(nodeRequest(tree.nodes['/w/b.test.ts/adds'], last), { lang: 'js', dirs: ['/w'], file: '/w/b.test.ts', tests: ['adds'] })
    assert.equal(statusOf(tree, '/w/a.test.ts', 'adds'), 'failed')
    assert.equal(statusOf(tree, '/w/b.test.ts', 'adds'), 'passed')
    assert.equal(statusOf(tree, '/w/c.test.ts', 'adds'), undefined)
  })

  it('finds a test status for a file in its package', () => {
    assert.equal(statusOf(tree, '/p/calc/calc_test.go', 'TestA/one'), 'failed')
    assert.equal(statusOf(tree, '/p/other/x_test.go', 'TestA/one'), undefined)
    assert.equal(statusOf(tree, '/p/calc/calc_test.go', 'TestZ'), undefined)
  })

  it('applies a batch of many siblings in one pass, matching one-by-one updates', () => {
    const batch = Array.from({ length: 1000 }, (_, i) => go(`calc::T${i}`, 'passed', { parent: 'calc', test: `T${i}` }))
    const base = applyNodes(emptyTree, [go('calc', 'running', { kind: 'package' })])
    const once = applyNodes(base, batch)
    const stepwise = batch.reduce((t, n) => applyNodes(t, [n]), base)
    assert.deepEqual(once, stepwise)
    assert.equal(once.children['calc'].length, 1000)
    assert.equal(base.children['calc'], undefined) // previous tree untouched
    // Updating existing nodes in a later batch keeps their position.
    const updated = applyNodes(once, [go('calc::T5', 'failed', { parent: 'calc', test: 'T5' }), go('calc::T1000', 'passed', { parent: 'calc', test: 'T1000' })])
    assert.equal(updated.children['calc'][5], 'calc::T5')
    assert.equal(updated.children['calc'].at(-1), 'calc::T1000')
    assert.equal(once.children['calc'].length, 1000)
    assert.equal(updated.nodes['calc::T5'].status, 'failed')
  })

  it('keeps statusOf in step with each new tree and prefers the first matching node', () => {
    const t1 = applyNodes(emptyTree, [
      go('a::TestX', 'running', { test: 'TestX', dir: '/p/a' }),
      go('root::TestX', 'passed', { test: 'TestX', dir: '/p' }),
    ])
    assert.equal(statusOf(t1, '/p/a/x_test.go', 'TestX'), 'running') // first match in arrival order
    assert.equal(statusOf(t1, '/p/b/x_test.go', 'TestX'), 'passed') // /p contains /p/b
    const t2 = applyNodes(t1, [go('a::TestX', 'failed', { test: 'TestX', dir: '/p/a' })])
    assert.equal(statusOf(t2, '/p/a/x_test.go', 'TestX'), 'failed')
    assert.equal(statusOf(t1, '/p/a/x_test.go', 'TestX'), 'running') // old tree's index unchanged
    const noDir = applyNodes(emptyTree, [{ id: 'j', name: 'j', kind: 'test', status: 'skipped', test: 's j' }])
    assert.equal(statusOf(noDir, '/anywhere/a.test.ts', 's j'), 'skipped')
  })
})
