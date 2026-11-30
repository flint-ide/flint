import assert from 'node:assert/strict'
import { it } from 'node:test'
import { breakpointsFor, sourceOpener, syncTarget } from './debugTargets'
import { remoteUri } from './remoteUri'

const a = remoteUri({ machine: 'box', folder: '/srv/p', path: 'app.py' })!
const sub = remoteUri({ machine: 'box', folder: '/srv/p', path: 'src/x.py' })!
const otherFolder = remoteUri({ machine: 'box', folder: '/srv/q', path: 'app.py' })!
const otherMachine = remoteUri({ machine: 'lab', folder: '/srv/p', path: 'app.py' })!
const map = { '/home/me/app.py': [1], [a]: [3], [sub]: [4], [otherFolder]: [5], [otherMachine]: [6], 'relative.py': [7], 'flint-remote://box/%2Fsrv%2Fp/../x': [8] }

it('a local session gets only the local absolute paths', () => {
  assert.deepEqual(breakpointsFor(map, {}), { '/home/me/app.py': [1] })
})

it('a remote session gets only the addresses of its own machine and folder', () => {
  assert.deepEqual(breakpointsFor(map, { remote: { machine: 'box', folder: '/srv/p' } }), { [a]: [3], [sub]: [4] })
  assert.deepEqual(breakpointsFor(map, { remote: { machine: 'lab', folder: '/srv/p' } }), { [otherMachine]: [6] })
  assert.deepEqual(breakpointsFor(map, { remote: { machine: 'box', folder: '/nowhere' } }), {})
})

it('a remote session never gets the folder itself or a malformed address', () => {
  const folderOnly = remoteUri({ machine: 'box', folder: '/srv/p', path: '' })!
  assert.deepEqual(breakpointsFor({ [folderOnly]: [1] }, { remote: { machine: 'box', folder: '/srv/p' } }), {})
})

it('sourceOpener opens remote addresses as remote files and local paths as local ones', () => {
  assert.deepEqual(sourceOpener(a), { kind: 'remote', address: { machine: 'box', folder: '/srv/p', path: 'app.py' } })
  assert.deepEqual(sourceOpener('/home/me/app.py'), { kind: 'local', path: '/home/me/app.py' })
})

it('sourceOpener refuses what is malformed or foreign', () => {
  for (const p of [undefined, null, '', 'relative.py', 'file:///etc/passwd', 'flint-remote://box', 'flint-remote://box/%2Fsrv%2Fp/../x', 'flint-remote://box/%2Fsrv%2Fp/.git/config', 'FLINT-REMOTE://box/%2Fsrv%2Fp/a', 'C:x', '/a\0b', 'http://x/y']) {
    assert.equal(sourceOpener(p), null, String(p))
  }
  assert.equal(sourceOpener(remoteUri({ machine: 'box', folder: '/srv/p', path: '' })!), null)
})

it('a toggled breakpoint goes to the running session of its own kind only', () => {
  const remote = { status: 'paused', remote: { machine: 'box', folder: '/srv/p' } }
  const local = { status: 'running' }
  assert.equal(syncTarget(a, remote), true)
  assert.equal(syncTarget(otherFolder, remote), false)
  assert.equal(syncTarget(otherMachine, remote), false)
  assert.equal(syncTarget('/home/me/app.py', remote), false)
  assert.equal(syncTarget('/home/me/app.py', local), true)
  assert.equal(syncTarget(a, local), false)
})

it('a toggled breakpoint is not synced to a session that has not started or has ended', () => {
  assert.equal(syncTarget('/x.py', null), false)
  assert.equal(syncTarget('/x.py', { status: 'starting' }), false)
  assert.equal(syncTarget('/x.py', { status: 'ended' }), false)
  assert.equal(syncTarget(a, { status: 'ended', remote: { machine: 'box', folder: '/srv/p' } }), false)
})

it('a local session keeps Windows drive and UNC paths, a remote one never does', () => {
  const win = { 'C:\\proj\\a.go': [1], 'd:/proj/b.go': [2], '\\\\srv\\share\\c.go': [3], 'C:rel.go': [4] }
  assert.deepEqual(breakpointsFor(win, {}), { 'C:\\proj\\a.go': [1], 'd:/proj/b.go': [2], '\\\\srv\\share\\c.go': [3] })
  assert.deepEqual(breakpointsFor(win, { remote: { machine: 'box', folder: '/srv/p' } }), {})
  assert.deepEqual(sourceOpener('C:\\proj\\a.go'), { kind: 'local', path: 'C:\\proj\\a.go' })
  assert.deepEqual(sourceOpener('\\\\srv\\share\\c.go'), { kind: 'local', path: '\\\\srv\\share\\c.go' })
  assert.equal(syncTarget('C:\\proj\\a.go', { status: 'running' }), true)
  assert.equal(syncTarget('C:\\proj\\a.go', { status: 'running', remote: { machine: 'box', folder: '/srv/p' } }), false)
})
