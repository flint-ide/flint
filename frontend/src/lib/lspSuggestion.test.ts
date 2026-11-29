import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { extensionCardId, suggestionOf } from './lspSuggestion'

describe('suggestionOf', () => {
  it('turns an offer into the message and the action', () => {
    const s = suggestionOf({
      state: 'unavailable',
      message: 'Install the C and C++ extension (flint.cpp) for completion and go to definition',
      extension: 'flint.cpp',
      extensionName: 'C and C++',
    })
    assert.deepEqual(s, {
      extension: 'flint.cpp',
      name: 'C and C++',
      message: 'Install the C and C++ extension (flint.cpp) for completion and go to definition',
      label: 'Get C and C++',
      action: 'Open C and C++ in Extensions',
    })
  })

  it('has none for the generic message (no cached catalog, or nothing listed for the file type)', () => {
    const generic = 'Flint has no language server for this file type. Install an extension that adds one (Settings ▸ Extensions ▸ Repository), or add a server in Settings ▸ Language Servers ▸ Custom language servers'
    assert.equal(suggestionOf({ state: 'unavailable', message: generic }), undefined)
    assert.equal(suggestionOf({ state: 'unavailable', message: generic, extension: '' }), undefined)
    assert.equal(suggestionOf(undefined), undefined)
    assert.equal(suggestionOf(null), undefined)
    assert.equal(suggestionOf({}), undefined) // the zero status of a file that has a server
  })

  it('falls back on the id when Go sends no name or message', () => {
    const s = suggestionOf({ extension: 'flint.ruby' })
    assert.equal(s?.name, 'flint.ruby')
    assert.equal(s?.message, 'Install the flint.ruby extension (flint.ruby) for completion and go to definition')
  })
})

describe('extensionCardId', () => {
  it('gives an element id for an extension id', () => {
    assert.equal(extensionCardId('flint.cpp'), 'extension-flint-cpp')
    assert.equal(extensionCardId('a_b-c.d'), 'extension-a_b-c-d')
  })
})
