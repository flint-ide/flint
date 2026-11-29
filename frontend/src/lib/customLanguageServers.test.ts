import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  coerceCustomLanguageServers, EMPTY_CUSTOM_SERVER, formatLines, parseLines, withEntry, withoutEntry, type CustomLanguageServer,
} from './customLanguageServers'

const a: CustomLanguageServer = { ...EMPTY_CUSTOM_SERVER, language: 'a', extensions: ['.a'], command: 'a-ls' }
const b: CustomLanguageServer = { ...EMPTY_CUSTOM_SERVER, language: 'b', extensions: ['.b'], command: 'b-ls' }

describe('custom language server list helpers', () => {
  it('changes one entry without touching the list', () => {
    const list = [a, b]
    const next = withEntry(list, 1, { command: '/opt/b' })
    assert.equal(next[1].command, '/opt/b')
    assert.equal(next[0], a)
    assert.equal(list[1].command, 'b-ls')
    assert.deepEqual(withEntry(list, 5, { command: 'x' }), list)
  })
  it('removes one entry', () => {
    assert.deepEqual(withoutEntry([a, b], 0), [b])
    assert.deepEqual(withoutEntry([a, b], 9), [a, b])
  })
  it('parses and formats one-per-line fields', () => {
    assert.deepEqual(parseLines(' .ex \n\n.exs\n  \n'), ['.ex', '.exs'])
    assert.deepEqual(parseLines(''), [])
    assert.equal(formatLines(['.ex', '.exs']), '.ex\n.exs')
    assert.equal(formatLines(null), '')
    assert.deepEqual(parseLines(formatLines(['--stdio', '-v'])), ['--stdio', '-v'])
  })
})

describe('coerceCustomLanguageServers', () => {
  it('is empty for anything but a list', () => {
    for (const v of [undefined, null, 3, 'x', {}, [3, 'x', null]]) assert.deepEqual(coerceCustomLanguageServers(v), [])
  })
  it('keeps what it can read and drops wrong types', () => {
    const got = coerceCustomLanguageServers([
      { language: 'elixir', label: 4, extensions: ['.ex', 7], filenames: 'x', command: 'els', args: ['--stdio', null] },
      { language: 'nocommand' },
      { command: 'noid' },
    ])
    assert.deepEqual(got, [{ language: 'elixir', label: '', languageId: '', extensions: ['.ex'], filenames: [], command: 'els', args: ['--stdio'] }])
  })
})
