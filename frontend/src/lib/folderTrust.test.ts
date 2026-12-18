import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { folderTrust } from './folderTrust'

describe('folderTrust', () => {
  it('reads both flags', () => {
    assert.deepEqual(folderTrust({ trusted: true, sandboxed: false }), { trusted: true, sandboxed: false })
    assert.deepEqual(folderTrust({ trusted: false, sandboxed: true }), { trusted: false, sandboxed: true })
  })
  it('is restricted for anything unexpected', () => {
    for (const v of [null, undefined, true, 'yes', {}, { trusted: 'true' }]) {
      assert.deepEqual(folderTrust(v), { trusted: false, sandboxed: false }, String(v))
    }
  })
})
