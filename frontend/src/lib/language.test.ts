import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { highlightedExtensions, highlightedNames } from './language'

// Every file type that has a built-in language server (internal/lsp/languages.go)
// gets at least comment syntax; this guards the languages added with them.
describe('built-in languages with a server', () => {
  const extensions = [
    'c', 'h', 'cc', 'cpp', 'cxx', 'hh', 'hpp', 'hxx', 'java', 'cs', 'kt', 'kts', 'rb', 'rake', 'gemspec', 'ru',
    'lua', 'swift', 'rs', 'php', 'zig', 'zon', 'sh', 'bash', 'yaml', 'yml', 'toml', 'go', 'py', 'ts', 'js',
  ]
  it('resolve a loader by extension', () => {
    const have = new Set(highlightedExtensions())
    for (const e of extensions) assert.ok(have.has(e), `no language for .${e}`)
  })
  it('resolve a loader by file name', () => {
    const have = new Set(highlightedNames())
    for (const n of ['Gemfile', 'Rakefile', '.bashrc', '.bash_profile', '.bash_aliases']) assert.ok(have.has(n), `no language for ${n}`)
  })
})
