import assert from 'node:assert/strict'
import { it } from 'node:test'
import { tabHas, type PathFeature } from './editorKinds'
import { editorContext } from './editorContext'

const features: PathFeature[] = ['lsp', 'run', 'terminal', 'http', 'ai', 'mcpContext', 'git', 'extensions', 'reveal', 'preview']

it('a remote file gets no path-bound feature', () => {
  for (const f of features) assert.equal(tabHas('remote-file', f), false, f)
})

it('a local file gets all of them', () => {
  for (const f of features) assert.equal(tabHas('file', f), true, f)
})

it('an unknown kind gets nothing', () => {
  for (const f of features) assert.equal(tabHas('something-new', f), false, f)
})

it('the snapshot for agents ignores a remote tab', () => {
  const tabs = [
    { id: 'file:/a.go', kind: 'file', path: '/a.go', dirty: false },
    { id: 'remote-file:flint-remote://box/%2Fsrv/x.go', kind: 'remote-file', path: 'x.go', dirty: true },
  ]
  const ctx = editorContext(tabs, tabs[1].id, () => ({ startLine: 1, startColumn: 1, endLine: 1, endColumn: 2, text: 'secret' }))
  assert.deepEqual(ctx, { files: [{ path: '/a.go', dirty: false }], active: '', selection: null })
})
