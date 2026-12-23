import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { basename, dirname, folderName, isAbsolute, isWithin, joinPath, relativeTo, resolvePath, slashed } from './paths'

describe('paths', () => {
  it('knows absolute paths of every system', () => {
    for (const p of ['/', '/a', 'C:\\', 'c:/a', '\\\\srv\\share']) assert.equal(isAbsolute(p), true, p)
    for (const p of ['', 'a/b', 'C:', 'C:a', '\\a', '~/a', 'https://x']) assert.equal(isAbsolute(p), false, p)
  })

  it('splits a path by its own separators', () => {
    const cases: [string, string, string][] = [
      ['/p/src/a.go', '/p/src', 'a.go'],
      ['/a.go', '/', 'a.go'],
      ['/p/a\\b.go', '/p', 'a\\b.go'], // a legal name outside Windows
      ['C:\\p\\src\\a.go', 'C:\\p\\src', 'a.go'],
      ['C:/p/src/a.go', 'C:/p/src', 'a.go'],
      ['C:\\a.go', 'C:\\', 'a.go'],
      ['C:\\', 'C:\\', ''],
      ['\\\\srv\\share\\a.go', '\\\\srv\\share', 'a.go'],
    ]
    for (const [p, dir, base] of cases) assert.deepEqual([dirname(p), basename(p)], [dir, base], p)
    assert.equal(basename('src/a.go'), 'a.go')
    assert.equal(basename('a.go'), 'a.go')
  })

  it('names folders', () => {
    const cases = { '/w/api': 'api', '/w/api/': 'api', '/': '/', 'C:\\w\\api': 'api', 'C:\\w\\api\\': 'api', 'C:\\': 'C:\\' }
    for (const [p, want] of Object.entries(cases)) assert.equal(folderName(p), want, p)
  })

  it('joins a relative path the way Go writes the result', () => {
    assert.equal(joinPath('/p', 'src/a.go'), '/p/src/a.go')
    assert.equal(joinPath('/', 'a.go'), '/a.go')
    assert.equal(joinPath('/p', 'a\\b.go'), '/p/a\\b.go')
    assert.equal(joinPath('C:\\p', 'src/a.go'), 'C:\\p\\src\\a.go')
    assert.equal(joinPath('C:\\', 'a.go'), 'C:\\a.go')
    assert.equal(joinPath('\\\\srv\\share', 'a/b'), '\\\\srv\\share\\a\\b')
  })

  it('decides what is inside a folder', () => {
    const inside: [string, string][] = [['/p', '/p'], ['/p', '/p/a'], ['/', '/a'], ['C:\\p', 'C:\\p\\a'], ['C:\\p', 'c:/P/a'], ['C:\\', 'C:\\a'], ['\\\\srv\\s', '\\\\SRV\\s\\a']]
    for (const [base, p] of inside) assert.equal(isWithin(base, p), true, `${p} in ${base}`)
    const outside: [string, string][] = [['/p', '/pq'], ['/p', '/P/a'], ['/p/a', '/p'], ['C:\\p', 'C:\\pq'], ['C:\\p', 'D:\\p\\a'], ['/p', 'C:\\p']]
    for (const [base, p] of outside) assert.equal(isWithin(base, p), false, `${p} in ${base}`)
  })

  it('makes a path relative, with "/" between names', () => {
    assert.equal(relativeTo('/p', '/p/src/a.go'), 'src/a.go')
    assert.equal(relativeTo('/p', '/p'), '')
    assert.equal(relativeTo('/', '/a'), 'a')
    assert.equal(relativeTo('/p', '/q/a'), null)
    assert.equal(relativeTo('C:\\p', 'C:\\p\\src\\a.go'), 'src/a.go')
    assert.equal(relativeTo('C:\\p', 'c:\\P\\a.go'), 'a.go')
    assert.equal(relativeTo('C:\\', 'C:\\a.go'), 'a.go')
    assert.equal(relativeTo('C:\\p', 'D:\\p\\a.go'), null)
    for (const rel of ['a.go', 'src/deep/a.go']) assert.equal(relativeTo('C:\\p', joinPath('C:\\p', rel)), rel)
  })

  it('resolves a path against a folder', () => {
    const cases: [string, string, string][] = [
      ['/p', './src/../a.go', '/p/a.go'],
      ['/p', 'b/c.go', '/p/b/c.go'],
      ['/p', '../../../x', '/x'],
      ['/p', '/etc/hosts', '/etc/hosts'],
      ['C:\\p', '.\\a.go', 'C:\\p\\a.go'],
      ['C:\\p', '../b/c.go', 'C:\\b\\c.go'],
      ['C:\\p', '..\\..\\..', 'C:\\'],
      ['C:\\p', 'D:\\x', 'D:\\x'],
      ['C:\\p', '.', 'C:\\p'],
      ['\\\\srv\\share\\a', '..\\..\\..\\b', '\\\\srv\\share\\b'],
    ]
    for (const [base, rel, want] of cases) assert.equal(resolvePath(base, rel), want, `${rel} against ${base}`)
  })

  it('shows Windows paths to rules written with "/"', () => {
    assert.equal(slashed('C:\\p\\.git\\HEAD'), 'C:/p/.git/HEAD')
    assert.equal(slashed('/p/a\\b'), '/p/a\\b')
  })
})
