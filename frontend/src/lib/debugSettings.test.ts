import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { coerceDebug, toolStatus, validToolPath } from './debugSettings'

describe('debugSettings', () => {
  it('checks programs like Go', () => {
    for (const ok of ['', 'python3', '/usr/bin/python3', '~/js-debug/src/dapDebugServer.js']) assert.ok(validToolPath(ok), ok)
    for (const bad of ['.venv/bin/python', './node', '-c', ' python', 'a\nb', '/' + 'a'.repeat(1024)]) assert.ok(!validToolPath(bad), bad)
  })

  it('coerces untrusted JSON', () => {
    assert.deepEqual(coerceDebug({ python: './py', node: '/usr/bin/node', jsDebug: 3 }), { python: '', jsDebug: '', node: '/usr/bin/node' })
    assert.deepEqual(coerceDebug(null), { python: '', jsDebug: '', node: '' })
  })

  it('says what is used', () => {
    assert.equal(toolStatus('/w/.venv/bin/python', undefined), 'Using /w/.venv/bin/python')
    assert.equal(toolStatus('', 'node isn\'t on your PATH.'), "Not found: node isn't on your PATH.")
  })
})
