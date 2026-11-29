import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { checkShell, checkShellArgs, formatShellArgs, parseShellArgs, shellArgsFieldValid } from './terminalShell'
import { coerceSettings, DEFAULT_SETTINGS } from './settings'

describe('terminal shell setting', () => {
  it('accepts a name, an absolute path of either system, or nothing', () => {
    for (const ok of ['', 'pwsh', 'bash', '/usr/bin/fish', 'C:\\Program Files\\Git\\bin\\bash.exe', 'C:/msys64/usr/bin/zsh.exe', '\\\\host\\share\\sh.exe']) {
      assert.equal(checkShell(ok), '', ok)
    }
  })

  it('refuses relative paths, odd names and line breaks', () => {
    for (const bad of ['bin/sh', '.\\sh.exe', 'my shell', 'sh;rm', '/bin/sh\n', '/' + 'a'.repeat(1024)]) {
      assert.notEqual(checkShell(bad), '', bad)
    }
  })

  it('bounds the arguments', () => {
    assert.equal(checkShellArgs(['-l', '-i']), '')
    assert.notEqual(checkShellArgs(new Array(17).fill('x')), '')
    assert.notEqual(checkShellArgs(['a\nb']), '')
    assert.notEqual(checkShellArgs(['a'.repeat(257)]), '')
  })

  it('splits and joins the arguments field', () => {
    assert.deepEqual(parseShellArgs('-NoLogo  -Command "echo hi"'), ['-NoLogo', '-Command', 'echo hi'])
    assert.deepEqual(parseShellArgs(''), [])
    assert.equal(formatShellArgs(['-NoLogo', '-Command', 'echo hi']), '-NoLogo -Command "echo hi"')
    assert.deepEqual(parseShellArgs(formatShellArgs(['--rcfile', 'my file', ''])), ['--rcfile', 'my file', ''])
  })

  it('reads an old terminal object, and drops what Go would drop', () => {
    const old = coerceSettings({ terminal: { fontFamily: 'Menlo', fontSize: 14, lineHeight: 1.3 } })
    assert.equal(old.terminal.fontFamily, 'Menlo')
    assert.equal(old.terminal.shell, '')
    assert.deepEqual(old.terminal.shellArgs, [])
    const ok = coerceSettings({ terminal: { shell: 'pwsh', shellArgs: ['-NoLogo'] } })
    assert.equal(ok.terminal.shell, 'pwsh')
    assert.deepEqual(ok.terminal.shellArgs, ['-NoLogo'])
    const bad = coerceSettings({ terminal: { shell: 'rm -rf', shellArgs: ['x'] } })
    assert.equal(bad.terminal.shell, '')
    assert.deepEqual(bad.terminal.shellArgs, [])
    assert.deepEqual(DEFAULT_SETTINGS.terminal.shellArgs, [])
  })
})

describe('terminal arguments field', () => {
  it('is valid when empty, and otherwise needs a shell', () => {
    assert.equal(shellArgsFieldValid('', ''), true)
    assert.equal(shellArgsFieldValid('', '   '), true)
    assert.equal(shellArgsFieldValid('', '-l'), false)
    assert.equal(shellArgsFieldValid('pwsh', '-NoLogo'), true)
    assert.equal(shellArgsFieldValid('pwsh', 'a'.repeat(257)), false)
  })
})
