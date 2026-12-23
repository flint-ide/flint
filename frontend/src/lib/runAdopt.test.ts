import assert from 'node:assert/strict'
import { describe, it } from 'node:test'
import { parseRunAdoption } from './runAdopt'

describe('runs started for an agent', () => {
  it('reads a test run', () => {
    const a = parseRunAdoption({ id: 'agent-1', kind: 'tests', title: 'TestA', root: '/p', request: { lang: 'go', dirs: ['/p/pkg'], tests: ['TestA'] } })
    assert.deepEqual(a, { kind: 'tests', id: 'agent-1', title: 'TestA', root: '/p', request: { lang: 'go', dirs: ['/p/pkg'], tests: ['TestA'] } })
    const file = parseRunAdoption({ id: 'x', kind: 'tests', title: 'a.test.ts', root: '/p', request: { lang: 'js', dirs: ['/p'], file: '/p/a.test.ts', tests: [] } })
    assert.deepEqual(file?.kind === 'tests' && file.request, { lang: 'js', dirs: ['/p'], file: '/p/a.test.ts' })
    const files = parseRunAdoption({ id: 'x', kind: 'tests', title: '2 test files', root: '/p', request: { lang: 'js', dirs: ['/p'], files: ['/p/a.test.ts', '/p/b.test.ts'] } })
    assert.deepEqual(files?.kind === 'tests' && files.request, { lang: 'js', dirs: ['/p'], files: ['/p/a.test.ts', '/p/b.test.ts'] })
  })
  it('reads a run with coverage', () => {
    const request = { lang: 'py', dirs: ['/p'], related: ['/p/a.py'] }
    assert.deepEqual(parseRunAdoption({ id: 'cli-1', kind: 'tests', title: 'Coverage', root: '/p', request, coverage: true }), {
      kind: 'tests', id: 'cli-1', title: 'Coverage', root: '/p', request, coverage: true,
    })
  })
  it('reads a run configuration', () => {
    const a = parseRunAdoption({ id: 'agent-2', kind: 'config', title: 'dev', root: '/p', config: { id: 'dev', name: 'dev', type: 'npm', script: 'dev' } })
    assert.equal(a?.kind, 'config')
    assert.equal(a?.kind === 'config' && a.config.id, 'dev')
  })
  it('reads a feature’s program', () => {
    const a = parseRunAdoption({ id: 'tool-1', kind: 'tool', title: 'Dev container', root: '/p', config: { id: 'x' } })
    assert.deepEqual(a, { kind: 'tool', id: 'tool-1', title: 'Dev container', root: '/p' })
  })
  it('refuses anything else', () => {
    for (const bad of [
      { id: 'a', kind: 'tool', title: '', root: '/p' },
      null,
      'run',
      { id: '', kind: 'tests', title: 't', root: '/p', request: { lang: 'go', dirs: ['/p'] } },
      { id: 'a', kind: 'tests', title: 't', root: '/p' },
      { id: 'a', kind: 'tests', title: 't', root: '/p', request: { lang: 'ruby', dirs: ['/p'] } },
      { id: 'a', kind: 'tests', title: 't', root: '/p', request: { lang: 'go', dirs: [] } },
      { id: 'a', kind: 'tests', title: 't', root: '/p', request: { lang: 'go', dirs: [1] } },
      { id: 'a', kind: 'config', title: 't', root: '/p', config: { id: 'x' } },
      { id: 'a', kind: 'debug', title: 't', root: '/p' },
      { id: 'a', kind: 'config', title: 't', config: { id: 'x', name: 'x', type: 'go' } },
    ]) {
      assert.equal(parseRunAdoption(bad), null, JSON.stringify(bad))
    }
  })
})
