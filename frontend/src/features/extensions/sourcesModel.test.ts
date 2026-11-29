import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { canInstall, installLabel, originLabel, rowStatusLabel, sourceFromForm, sourceRows, trustLabel, type SourceForm } from './sourcesModel'
import { coerceExtensions, sourceId, sourceProblem, sourcesOf, withSources, type ExtensionSource } from './settings'

const KEY = 'A'.repeat(43) + '='
const entry = (id: string, version: string, extra: { error?: string; refused?: string } = {}) => ({ id, version, error: extra.error ?? '', refused: extra.refused ?? '' })

describe('source rows', () => {
  const rows = sourceRows(
    [entry('acme.a', '1.0.0'), entry('acme.b', '2.0.0'), entry('acme.c', '1.0.0', { refused: 'acme.c is also in Flint’s catalog' }), entry('acme.d', '1.0.0', { error: 'no build' })],
    [{ id: 'acme.b', version: '1.0.0' }, { id: 'acme.c', version: '1.0.0' }],
  )
  it('labels each status, refused first', () => {
    assert.deepEqual(rows.map((r) => rowStatusLabel(r)), ['Not installed', 'Update available (installed 1.0.0)', 'Refused', 'Can’t be installed here'])
  })
  it('offers Install only for what may be installed from this source', () => {
    assert.deepEqual(rows.map(canInstall), [true, true, false, false])
    assert.equal(installLabel(rows[1], '2.0.0'), 'Update to 2.0.0…')
    assert.equal(installLabel(rows[0], '1.0.0'), 'Install…')
  })
  it('words trust and origin', () => {
    assert.equal(trustLabel(true), 'Trusted')
    assert.equal(trustLabel(false), 'Not trusted yet')
    assert.equal(originLabel({ 'acme.a': 'Acme' }, 'acme.a'), 'From Acme')
    assert.equal(originLabel({ 'acme.a': 'Acme' }, 'flint.git'), '')
  })
})

describe('validating sources', () => {
  const cases: [string, ExtensionSource, string][] = [
    ['repo', { repo: 'acme/flint-extensions' }, ''],
    ['repo .git', { repo: 'acme/x.git' }, ''],
    ['index', { index: 'https://ext.acme.dev/v3/index.json', publicKey: KEY, name: 'Acme' }, ''],
    ['neither', {}, 'exactly one'],
    ['both', { repo: 'a/b', index: 'https://x.dev/i.json', publicKey: KEY }, 'exactly one'],
    ['url as repo', { repo: 'https://github.com/a/b' }, 'owner/repo'],
    ['ssh', { repo: 'git@github.com:a/b' }, 'not a GitHub'],
    ['owner dash', { repo: '-a/b' }, 'not a GitHub'],
    ['repo dotdot', { repo: 'a/..' }, 'not a GitHub'],
    ['key with repo', { repo: 'a/b', publicKey: KEY }, 'public key'],
    ['http', { index: 'http://x.dev/i.json', publicKey: KEY }, 'https://'],
    ['loopback http', { index: 'http://127.0.0.1/i.json', publicKey: KEY }, 'https://'],
    ['file', { index: 'file:///etc/passwd', publicKey: KEY }, 'https://'],
    ['credentials', { index: 'https://u:p@x.dev/i.json', publicKey: KEY }, 'user name'],
    ['query', { index: 'https://x.dev/i.json?token=1', publicKey: KEY }, 'query'],
    ['fragment', { index: 'https://x.dev/i.json#x', publicKey: KEY }, 'fragment'],
    ['no key', { index: 'https://x.dev/i.json' }, 'public key'],
    ['bad key', { index: 'https://x.dev/i.json', publicKey: 'abc' }, 'public key'],
    ['control name', { repo: 'a/b', name: 'x\ny' }, 'control'],
    ['long name', { repo: 'a/b', name: 'n'.repeat(61) }, 'longer'],
  ]
  for (const [name, source, want] of cases) {
    it(name, () => {
      const got = sourceProblem(source)
      if (want === '') assert.equal(got, '')
      else assert.ok(got.includes(want), `${got} should include ${want}`)
    })
  }
})

describe('the sources setting', () => {
  it('keeps valid, distinct entries like Go and trims names', () => {
    const got = sourcesOf({ sources: [{ repo: 'acme/x.git', name: ' Acme ' }, { repo: 'ACME/x' }, { repo: 'bad' }, 5, { index: 'http://x.dev/i', publicKey: KEY }, { repo: 'b/c' }] })
    assert.deepEqual(got, [{ repo: 'acme/x', name: 'Acme' }, { repo: 'b/c' }])
  })
  it('keeps at most 20', () => {
    const many = Array.from({ length: 25 }, (_, i) => ({ repo: `acme/r${i}` }))
    assert.equal(sourcesOf({ sources: many }).length, 20)
  })
  it('is coerced with the section, and absent when empty', () => {
    assert.deepEqual(coerceExtensions({ sources: [{ repo: 'a/b' }] }), { sources: [{ repo: 'a/b' }] })
    assert.deepEqual(coerceExtensions({ sources: 'nope' }), {})
    assert.deepEqual(withSources({ sources: [{ repo: 'a/b' }], 'acme.jira': { a: 1 } }, []), { 'acme.jira': { a: 1 } })
  })
  it('names a source like Go', () => {
    assert.equal(sourceId({ repo: 'Acme/X.git' }), 'repo:acme/x')
    assert.equal(sourceId({ index: 'https://Ext.Acme.dev/i.json', publicKey: KEY }), 'index:https://ext.acme.dev/i.json')
    assert.equal(sourceId({ index: 'https://ext.acme.dev', publicKey: KEY }), 'index:https://ext.acme.dev')
    assert.equal(sourceId({ index: 'https://Ext.acme.dev:443/index.json', publicKey: KEY }), 'index:https://ext.acme.dev:443/index.json')
  })
})

describe('the add-source form', () => {
  const form = (p: Partial<SourceForm>): SourceForm => ({ kind: 'repo', address: '', publicKey: '', name: '', ...p })
  it('builds a repo or an index source', () => {
    assert.deepEqual(sourceFromForm(form({ address: ' acme/x.git ', name: ' Acme ' }), []), { source: { repo: 'acme/x', name: 'Acme' } })
    assert.deepEqual(sourceFromForm(form({ kind: 'index', address: 'https://x.dev/i.json', publicKey: KEY }), []), { source: { index: 'https://x.dev/i.json', publicKey: KEY } })
  })
  it('explains what is wrong', () => {
    const errorOf = (f: SourceForm, cur: readonly ExtensionSource[] = []) => ('error' in sourceFromForm(f, cur) ? (sourceFromForm(f, cur) as { error: string }).error : '')
    assert.match(errorOf(form({})), /Enter a GitHub repository/)
    assert.match(errorOf(form({ kind: 'index' })), /Enter the address/)
    assert.match(errorOf(form({ address: 'https://github.com/a/b' })), /owner\/repo/)
    assert.match(errorOf(form({ kind: 'index', address: 'http://x.dev/i.json', publicKey: KEY })), /https/)
    assert.match(errorOf(form({ address: 'acme/x' }), [{ repo: 'ACME/x' }]), /already/)
    assert.match(errorOf(form({ address: 'a/b' }), Array.from({ length: 20 }, (_, i) => ({ repo: `a/r${i}` }))), /At most 20/)
  })
})
