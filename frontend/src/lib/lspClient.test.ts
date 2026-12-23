import assert from 'node:assert/strict'
import { it } from 'node:test'
import { lspFeatures, type LspClient } from './lspClient'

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
