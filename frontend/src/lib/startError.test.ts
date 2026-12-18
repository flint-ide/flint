import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { START_ERROR_MAX, startErrorText } from './startError'

describe('startErrorText', () => {
  it('keeps a one-line error whole', () => {
    assert.equal(startErrorText('claude', 'claude: not found'), 'Could not start claude: claude: not found')
  })
  it('shows the first line of a stack trace once', () => {
    const msg = 'claude: process exited: exit status 1; stderr: Error: failed to load configuration\n  at loadConfig (cli.js:10:5)\n  at main (cli.js:20:3)'
    assert.equal(startErrorText('claude', msg), 'Could not start claude: claude: process exited: exit status 1; stderr: Error: failed to load configuration…')
  })
  it('bounds a long line', () => {
    const got = startErrorText('codex', 'x'.repeat(START_ERROR_MAX + 50))
    assert.equal(got, `Could not start codex: ${'x'.repeat(START_ERROR_MAX)}…`)
  })
  it('ignores surrounding blank lines', () => {
    assert.equal(startErrorText('a', '\n  boom \n'), 'Could not start a: boom')
  })
})
