import { it } from 'node:test'
import assert from 'node:assert/strict'
import { defaultConfig, menu, statusLine, type Status } from './model'
import { coerceDevContainers, validProgram } from './settings'

const st = (over: Partial<Status> = {}): Status => ({
  configs: [{ path: '.devcontainer/devcontainer.json', name: 'Sample' }], state: 'stopped', config: '', name: '', trusted: true,
  run: '', error: '', folder: '', unmapped: '', elevated: [], changed: false, shell: '', ...over,
})
const two = [{ path: '.devcontainer/api/devcontainer.json', name: 'API' }, { path: '.devcontainer/web/devcontainer.json', name: '' }]

it('statusLine', () => {
  assert.equal(statusLine(undefined), null)
  assert.equal(statusLine(st({ configs: [] })), null)
  assert.equal(statusLine(st())?.tone, 'offer')
  assert.equal(statusLine(st({ state: 'starting' }))?.tone, 'busy')
  assert.deepEqual(statusLine(st({ error: 'no space left' })), { label: 'Dev container failed', tone: 'error', tip: 'no space left' })
  assert.match(statusLine(st({ error: 'no space left', run: 'r' }))?.tip ?? '', /run panel/)
  const running = statusLine(st({ state: 'running', name: 'Sample', elevated: ['privileged'], changed: true }))
  assert.equal(running?.label, 'Container: Sample')
  assert.match(running?.tip ?? '', /privileged[\s\S]*rebuild/)
  assert.match(statusLine(st({ state: 'running', unmapped: 'a volume' }))?.tip ?? '', /Only terminals.*a volume/)
  // A container whose configuration was deleted meanwhile can still be stopped.
  assert.equal(statusLine(st({ configs: [], state: 'running' }))?.label, 'Container: running')
})

it('menu', () => {
  const labels = (s: Status) => menu(s).map((g) => g.map((e) => (e.disabled ? `(${e.label})` : e.label)))
  assert.deepEqual(labels(st()), [['Start']])
  assert.deepEqual(labels(st({ trusted: false })), [['(Start)']])
  assert.deepEqual(labels(st({ configs: two })), [['Start API', 'Start .devcontainer/web/devcontainer.json']])
  assert.deepEqual(labels(st({ state: 'starting', run: 'r' })), [['(Start)'], ['Show Output']])
  assert.deepEqual(labels(st({ state: 'running', run: 'r' })), [['New Terminal in Container'], ['Rebuild…', 'Stop', 'Show Output']])
  assert.equal(menu(st({ state: 'running', changed: true }))[1][0].hint, 'configuration changed')
})

it('defaultConfig', () => {
  assert.equal(defaultConfig(st({ configs: two })), two[0].path)
  assert.equal(defaultConfig(st({ configs: two, config: two[1].path })), two[1].path)
  assert.equal(defaultConfig(st({ configs: two, config: 'gone' })), two[0].path)
  assert.equal(defaultConfig(st({ configs: [] })), '')
})

it('settings', () => {
  assert.deepEqual(coerceDevContainers({ cli: ' /opt/devcontainer ', docker: 'podman' }), { cli: '/opt/devcontainer', docker: 'podman' })
  assert.deepEqual(coerceDevContainers({ cli: './devcontainer', docker: 3 }), { cli: '', docker: '' })
  assert.deepEqual(coerceDevContainers(null), { cli: '', docker: '' })
  assert.equal(validProgram('--host'), false)
})
