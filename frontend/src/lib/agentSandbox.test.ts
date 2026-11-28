import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  AGENT_SANDBOX_TEXT,
  coerceSandboxMode,
  coerceWritableFolders,
  isWritableFolder,
  MAX_AGENT_WRITABLE,
  parseFolderLines,
  sandboxLines,
  sandboxTitle,
  supportLine,
  writableFoldersProblem,
} from './agentSandbox'

describe('sandboxLines', () => {
  it('says where the agent writes, what it can still read, that the network is on, and what was not granted', () => {
    const lines = sandboxLines({
      mechanism: 'Landlock (ABI 6) and seccomp',
      writes: ['the worktree', "git's objects and refs", '/tmp'],
      localSockets: false,
      gaps: ['Signals are not scoped.'],
      notes: ['the folder ~/nope is not granted: it doesn\'t exist'],
    })
    assert.deepEqual(lines, [
      "The agent runs in the operating system's sandbox (Landlock (ABI 6) and seccomp).",
      "Writes only to: the worktree, git's objects and refs, /tmp.",
      "Cannot read: keys, credentials, shell history, keychains, browser profiles, Flint's folder.",
      'Can still read: your environment variables (a token exported in your shell profile), its own login (~/.claude/.credentials.json, ~/.codex/auth.json) and your other files.',
      'Network: on (needed for the model provider). It can send anything it can read to any host.',
      'Local sockets: closed.',
      "Flint's tools that run things for the agent (tests, run configurations, HTTP and SQL requests) are refused: they would run outside the sandbox.",
      'Every action is still asked or approved by your approval policy.',
      'Not closed on this system: Signals are not scoped.',
      "Not granted: the folder ~/nope is not granted: it doesn't exist",
    ])
  })
  it('copes with what Go leaves out', () => {
    const title = sandboxTitle({ mechanism: '', writes: null, localSockets: true })
    assert.match(title, /\(sandbox\)/)
    assert.match(title, /Writes only to: nothing\./)
    assert.match(title, /Local sockets: open\./)
  })
})

describe('supportLine', () => {
  it('names the mechanism, or why there is none and what the switch then does', () => {
    assert.equal(supportLine(null), '')
    assert.equal(
      supportLine({ available: true, mechanism: 'sandbox-exec', reason: '', gaps: [], localSocketsAlwaysOpen: true }),
      'Available: sandbox-exec.',
    )
    assert.equal(
      supportLine({ available: false, mechanism: '', reason: 'this kernel has no Landlock', gaps: null, localSocketsAlwaysOpen: false }),
      AGENT_SANDBOX_TEXT.unavailable('this kernel has no Landlock'),
    )
    assert.match(AGENT_SANDBOX_TEXT.unavailable('x'), /do not start/)
  })
})

describe('writable folders', () => {
  it('takes absolute and ~/ folders in Go form', () => {
    for (const ok of ['/x', '/Users/me/.cache/go-build', '~/.npm', '/']) assert.ok(isWritableFolder(ok), ok)
    for (const bad of ['', 'rel', '~', '~/', '/a/', '/a/../b', '/a/./b', '//a', '/a\nb', '~other/x']) assert.ok(!isWritableFolder(bad), bad)
  })
  it('coerces and checks lists', () => {
    assert.deepEqual(coerceWritableFolders(['/a', 'rel', '/a', 3, '~/b']), ['/a', '~/b'])
    assert.deepEqual(coerceWritableFolders('nope'), [])
    const many = Array.from({ length: MAX_AGENT_WRITABLE + 1 }, (_, i) => `/f${i}`)
    assert.equal(coerceWritableFolders(many).length, MAX_AGENT_WRITABLE)
    assert.equal(writableFoldersProblem(many), `At most ${MAX_AGENT_WRITABLE} folders.`)
    assert.equal(writableFoldersProblem(['/a', '/a']), '/a is listed twice.')
    assert.match(writableFoldersProblem(['rel']), /rel is not an absolute/)
    assert.equal(writableFoldersProblem(parseFolderLines(' /a \n\n~/b\n')), '')
  })
})

describe('coerceSandboxMode', () => {
  it('reads missing as off and an unknown value as on, like Go', () => {
    assert.equal(coerceSandboxMode(undefined), 'off')
    assert.equal(coerceSandboxMode(''), 'off')
    assert.equal(coerceSandboxMode('off'), 'off')
    assert.equal(coerceSandboxMode('on'), 'on')
    assert.equal(coerceSandboxMode('strict'), 'on')
  })
})
