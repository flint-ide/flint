import assert from 'node:assert/strict'
import { it } from 'node:test'
import { rootOf } from './workspaceRoots'
import { addressName, checkRemotePath, isRemoteUri, remoteUri, toAddress } from './remoteUri'

it('checkRemotePath accepts relative paths', () => {
  for (const p of ['', 'a', 'a/b.go', 'dir with space/é ü.txt', '日本語/ファイル', '.github/ci.yml', 'a/.gitignore']) {
    assert.equal(checkRemotePath(p), null, p)
  }
  assert.equal(checkRemotePath('a'.repeat(255)), null)
  assert.equal(checkRemotePath(Array(128).fill('a').join('/')), null)
})

it('checkRemotePath refuses what the daemon refuses', () => {
  const bad = [
    '/etc/passwd', '../x', 'a/../../x', 'a/./b', 'a//b', 'a/', 'C:\\x', 'c:/x', '\\\\server\\share', '//server/share', 'a\\b',
    '.git/config', 'x/.GIT/hooks/pre-commit', '.Git', 'a\0b', 'a\x07b', 'a\nb', 'a\u202eb', 'a\u2066b', 'a\u2028b',
    'a'.repeat(256), Array(129).fill('a').join('/'), 'abcdefgh/'.repeat(600), '..', '.',
  ]
  for (const p of bad) assert.notEqual(checkRemotePath(p), null, JSON.stringify(p))
})

it('a remote URI round-trips', () => {
  for (const a of [
    { machine: 'box', folder: '/srv/app', path: 'src/main.go' },
    { machine: 'b-2_x', folder: '/home/me/my project', path: 'a b/c#d?e%f.txt' },
    { machine: 'box', folder: '/srv/app', path: '' },
    { machine: 'box', folder: '/srv/ü', path: 'ünï/cödé ✓.txt' },
  ]) {
    const uri = remoteUri(a)
    assert.ok(uri, JSON.stringify(a))
    assert.ok(isRemoteUri(uri))
    assert.deepEqual(toAddress(uri), a)
  }
})

it('remoteUri refuses bad addresses', () => {
  assert.equal(remoteUri({ machine: 'bad machine', folder: '/srv', path: 'a' }), null)
  assert.equal(remoteUri({ machine: 'box', folder: 'relative', path: 'a' }), null)
  assert.equal(remoteUri({ machine: 'box', folder: '/srv', path: '../a' }), null)
  assert.equal(remoteUri({ machine: 'box', folder: '/srv', path: '.git/config' }), null)
})

it('toAddress refuses malformed URIs', () => {
  for (const s of [
    'file:///etc/passwd', '/etc/passwd', 'flint-remote://', 'flint-remote://box', 'flint-remote://box/%2Fsrv/..',
    'flint-remote://box/%2Fsrv/a/../b', 'flint-remote://box/%2Fsrv/%2E%2E/x', 'flint-remote://box/%2Fsrv/a//b', 'flint-remote://box/%2Fsrv/%E0%A4%A',
    'flint-remote://box/srv/a', 'flint-remote://bad machine/%2Fsrv/a', 'flint-remote://box/%2Fsrv/.git/config', 'flint-remote://box/%2Fsrv/a%5Cb',
    'flint-remote://box/%2Fsrv/a%00b', 'flint-remote://box/%2Fsrv/a/', 'FLINT-REMOTE://box/%2Fsrv/a',
  ]) {
    assert.equal(toAddress(s), null, s)
  }
})

it('a remote URI is never inside a local root', () => {
  const uri = remoteUri({ machine: 'box', folder: '/srv/app', path: 'main.go' }) as string
  assert.equal(rootOf(['/srv/app', '/home/me/project', '/'], uri), null)
  assert.equal(rootOf(['/home/me/project'], uri), null)
})

it('addressName', () => {
  assert.equal(addressName({ machine: 'box', folder: '/srv/app', path: 'src/main.go' }), 'main.go')
  assert.equal(addressName({ machine: 'box', folder: '/srv/app', path: '' }), 'app')
})
