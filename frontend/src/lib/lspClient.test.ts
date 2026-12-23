import assert from 'node:assert/strict'
import { it } from 'node:test'
import { lspFeatures, secondClient, type LspClient } from './lspClient'

const stub = async () => undefined as never

const base: LspClient = { key: 'k', currentDiagnostics: () => [], subscribeDiagnostics: () => () => undefined, open: () => undefined, change: stub, close: () => undefined, completion: stub, hover: stub, definition: stub, references: stub, format: stub }

it('a client with the stage (c) methods only offers no rename, code action or symbol feature', () => {
  assert.deepEqual(lspFeatures(base), {
    implementation: false, typeDefinition: false, rename: false, codeActions: false, organizeImports: false, signatureHelp: false, documentSymbols: false, callHierarchy: false,
  })
})

it('a full client (the local one) offers every feature', () => {
  const full: LspClient = {
    ...base, localPath: '/a.go', implementation: stub, typeDefinition: stub, prepareRename: stub, rename: stub, codeActions: stub, applyCodeAction: stub,
    organizeImports: stub, signatureHelp: stub, signatureTriggers: stub, documentSymbols: stub, callHierarchy: stub,
  }
  assert.ok(Object.values(lspFeatures(full)).every(Boolean))
})

it('rename needs both its methods, and code actions both theirs', () => {
  assert.equal(lspFeatures({ ...base, prepareRename: stub }).rename, false)
  assert.equal(lspFeatures({ ...base, rename: stub }).rename, false)
  assert.equal(lspFeatures({ ...base, prepareRename: stub, rename: stub }).rename, true)
  assert.equal(lspFeatures({ ...base, codeActions: stub }).codeActions, false)
  assert.equal(lspFeatures({ ...base, codeActions: stub, applyCodeAction: stub }).codeActions, true)
})

it("a second view's client leaves the document to its editor and asks as before", async () => {
  const calls: string[] = []
  const said = (what: string) => async () => (calls.push(what), undefined as never)
  const c: LspClient = { ...base, open: said('open'), close: said('close'), change: said('change'), hover: said('hover'), inlayHints: stub, codeLenses: stub, semanticTokens: stub }
  const second = secondClient(c, said('flush'), false)
  second.open('text')
  await second.change('text')
  await second.hover(1, 2)
  second.close()
  assert.deepEqual(calls, ['flush', 'hover'])
  assert.deepEqual([second.inlayHints, second.codeLenses, second.semanticTokens], [undefined, undefined, undefined])
  assert.equal(secondClient(c, said('flush'), true).inlayHints, stub)
})
