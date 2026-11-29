import { afterEach, describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { fileTypeFor, sameFileTypes, setFileTypes, type FileType } from './fileTypes'

const table: FileType[] = [
  { language: 'go', label: 'Go', extensions: ['.go'], server: true, builtin: true },
  { language: 'ruby', label: 'Ruby', extensions: ['.rb'], filenames: ['Gemfile'], server: true, builtin: true },
  { language: 'cpp', label: 'C and C++', extensions: ['.c', '.cpp'], server: true, builtin: true, toolLanguages: { '.c': 'c' } },
  { language: 'bash', label: 'Bash', extensions: ['.sh'], filenames: ['.bashrc'], server: true, builtin: true, toolLanguages: { '.sh': 'shellscript', '.bashrc': 'shellscript' } },
  { language: 'mine', label: 'Mine', extensions: ['.ex', '.go'], filenames: ['mix.lock'], server: true },
  { language: 'elixir', label: 'Elixir', extensions: ['.ex', '.exs'], server: true },
  { language: 'lockfmt', label: 'Lock', extensions: ['.lock'], server: true },
  { language: 'nolsp', label: 'No server', extensions: ['.nl'], server: false },
]

describe('fileTypeFor', () => {
  afterEach(() => setFileTypes([]))

  it('is empty until Go answers', () => {
    assert.equal(fileTypeFor('/p/a.go'), undefined)
    setFileTypes(null)
    assert.equal(fileTypeFor('/p/a.go'), undefined)
  })

  it('names the tool language by the LSP languageId where the server language differs', () => {
    setFileTypes(table)
    assert.equal(fileTypeFor('/p/a.c')?.toolLanguage, 'c')
    assert.equal(fileTypeFor('/p/a.cpp')?.toolLanguage, 'cpp')
    assert.equal(fileTypeFor('/p/run.SH')?.toolLanguage, 'shellscript')
    assert.equal(fileTypeFor('/home/u/.bashrc')?.toolLanguage, 'shellscript')
    assert.equal(fileTypeFor('/p/a.rb')?.toolLanguage, 'ruby')
  })

  it('finds a language by extension, ignoring case', () => {
    setFileTypes(table)
    assert.deepEqual(fileTypeFor('/p/main.go'), { language: 'go', label: 'Go', server: true, toolLanguage: 'go' })
    assert.equal(fileTypeFor('/p/MAIN.GO')?.language, 'go')
    assert.equal(fileTypeFor('/p/notes.txt'), undefined)
    assert.equal(fileTypeFor('/p/.go'), undefined) // a dot file has no extension
  })

  it('matches an exact file name before an extension', () => {
    setFileTypes(table)
    assert.equal(fileTypeFor('/p/Gemfile')?.language, 'ruby')
    assert.equal(fileTypeFor('/p/mix.lock')?.language, 'mine') // not lockfmt's .lock
    assert.equal(fileTypeFor('/p/gemfile'), undefined) // names are exact
  })

  it('lets Flint’s own languages win, then list order', () => {
    setFileTypes(table)
    assert.equal(fileTypeFor('/p/a.ex')?.language, 'mine') // before elixir
    assert.equal(fileTypeFor('/p/a.exs')?.language, 'elixir')
    setFileTypes([...table].reverse())
    assert.equal(fileTypeFor('/p/a.go')?.language, 'go') // built-in beats the custom .go
    assert.equal(fileTypeFor('/p/a.ex')?.language, 'elixir')
  })

  it('reports a language without a server', () => {
    setFileTypes(table)
    assert.deepEqual(fileTypeFor('/p/a.nl'), { language: 'nolsp', label: 'No server', server: false, toolLanguage: 'nolsp' })
  })
})

describe('sameFileTypes', () => {
  it('compares tables by content', () => {
    assert.equal(sameFileTypes(table, table.map((t) => ({ ...t }))), true)
    assert.equal(sameFileTypes(null, []), true)
    assert.equal(sameFileTypes(table, table.slice(1)), false)
  })
})
