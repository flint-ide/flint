import assert from 'node:assert/strict'
import { it } from 'node:test'
import { debugAction, debugStartLine, debugTitle, isTooOld, locationAddress, lspStatusLine, outsideNotice, remoteErrorText, unservedLine } from './remoteCode'
import { remoteUri } from './remoteUri'

const uri = (machine: string, folder: string, path: string) => remoteUri({ machine, folder, path })!

it('error prefixes are dropped, whoever wrapped the error', () => {
  assert.equal(remoteErrorText(new Error('remote-refused: On Box: Restricted Mode')), 'On Box: Restricted Mode')
  assert.equal(remoteErrorText({ message: 'remote-busy: Flint on Box is busy: try again' }), 'Flint on Box is busy: try again')
  assert.equal(remoteErrorText('plain'), 'plain')
  assert.equal(isTooOld(new Error('remote-too-old: Flint on Box is too old')), true)
  assert.equal(isTooOld(new Error('other')), false)
})

it('the status line says what the machine said', () => {
  const st = (state: string, message = '') => ({ machine: 'box', folder: '/srv/p', language: 'python', state, message })
  assert.equal(lspStatusLine('Build box', st('ready')), 'Python on Build box: ready')
  assert.equal(lspStatusLine('Build box', st('starting')), 'Python on Build box: starting…')
  assert.equal(lspStatusLine('Build box', st('unavailable', 'On Build box: install it with pipx')), 'Python not installed on Build box: install it with pipx')
  assert.equal(
    lspStatusLine('Build box', st('restricted', "On Build box: Restricted Mode: the language server isn't started")),
    "Restricted Mode on Build box: Restricted Mode: the language server isn't started",
  )
  assert.equal(lspStatusLine('Build box', st('disconnected')), 'Python on Build box: not connected')
  assert.equal(lspStatusLine('Build box', st('failed', 'On Build box: server exited')), 'Python on Build box: server exited')
  assert.equal(unservedLine('Build box', ''), 'No language server on Build box for this file')
  assert.equal(unservedLine('Build box', 'On Build box: Install the X extension'), 'No language server on Build box: Install the X extension')
})

it('only an address of the tab’s own machine and folder may be opened', () => {
  const own = uri('box', '/srv/p', 'src/a.go')
  assert.deepEqual(locationAddress(own, 'box', '/srv/p'), { machine: 'box', folder: '/srv/p', path: 'src/a.go' })
  for (const p of [uri('lab', '/srv/p', 'a.go'), uri('box', '/srv/q', 'a.go'), uri('box', '/srv/p', ''), '/home/me/a.go', 'file:///etc/passwd', 'flint-remote://box/%2Fsrv%2Fp/../x', '']) {
    assert.equal(locationAddress(p, 'box', '/srv/p'), null, p)
  }
})

it('the sentences name the machine', () => {
  assert.equal(outsideNotice('/srv/p', 'Build box'), 'The definition is outside /srv/p on Build box, which a remote workspace does not open')
  assert.equal(debugTitle('app', 'Build box'), 'Debug app on Build box')
  assert.equal(debugStartLine('app', 'Build box', 'debugpy'), 'Starting app on Build box with debugpy…')
  assert.equal(debugStartLine('app', 'Build box', 'dlv'), 'Building and starting app on Build box…')
})

it('a configuration with no adapter shows why it cannot be debugged', () => {
  const base = { id: 'a', name: 'a', type: 'make', detected: false, debug: '', why: '' }
  assert.deepEqual(debugAction({ ...base, debug: 'dlv' }), { enabled: true })
  assert.equal(debugAction(base).enabled, false)
  assert.equal((debugAction({ ...base, why: 'only X' }) as { why: string }).why, 'only X')
})
