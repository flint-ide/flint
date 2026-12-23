import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import type { codenav, lsp } from '../wails/models'
import { callPathPrompt, canBeCalled, nextStep, pathRows } from './callPath'

const at = (path: string, line: number, preview = ''): lsp.Location => ({ path, preview, range: { start: { line: line - 1, character: 0 }, end: { line: line - 1, character: 1 } } })
const step = (name: string, line: number, site: lsp.Location | null = null, more: Partial<codenav.Step> = {}): codenav.Step => ({
  name, kind: 12, path: 'a.go', line, endLine: line + 200, definition: at('/w/a.go', line), site, more: 0, mayCall: false, ...more,
})
const answer = (more: Partial<codenav.Path>): codenav.Path => ({
  from: step('main', 1), to: step('save', 50), chains: [], trails: [], ends: [], notes: [], functions: 3, requests: 4, ...more,
})
const show = (p: codenav.Path) =>
  pathRows(p).map((r) => ' '.repeat(r.depth) + (r.type === 'note' ? `- ${r.text}` : `${[r.how, r.name].filter(Boolean).join(' ')} ${r.target.range.start.line + 1}`))

const main = step('main', 1)
const plan = step('plan', 10, at('/w/a.go', 3, 'plan(x)'))
const js = step('js.run', 20, null, { mayCall: true })
const py = step('py.run', 30, null, { mayCall: true })
const save = step('save', 50, at('/w/a.go', 22, 'save()'), { more: 1 })

describe('call path', () => {
  it('shows chains as one tree whose rows go to the calls', () => {
    const p = answer({ chains: [[main, plan, js, save], [main, plan, py, save]] })
    assert.deepEqual(show(p), ['main 1', ' plan 3', '  may call js.run 20', '   save 22', '  may call py.run 30', '   save 22'])
    const rows = pathRows(p)
    assert.equal(new Set(rows.map((r) => r.key)).size, rows.length)
    assert.match(rows[3].type === 'step' ? rows[3].title : '', /line 22 and 1 more/)
  })

  it('says where the calls end', () => {
    const trail = (name: string, inName: string, chain: codenav.Step[] | null, called = false): codenav.Trail => ({ function: step(name, 40), in: inName, path: 'a.go', site: at('/w/a.go', 5, `use(${name})`), called, chain: chain as codenav.Step[] })
    const p = answer({ trails: [trail('late', 'main', [main]), trail('save', '', null, true)], ends: [step('other', 60)] })
    assert.deepEqual(show(p), ['- No chain of calls found', 'main 1', ' used as a value late 5', 'called outside a function save 5', '- save is reached from', ' other 60'])
    const rows = pathRows(p)
    assert.equal(nextStep(rows, 0, 1), 1)
    assert.equal(nextStep(rows, 3, 1), 5)
    assert.equal(nextStep(rows, 1, -1), 1)
    const { prompt, attachments } = callPathPrompt(p)
    assert.match(prompt, /found no chain of calls/)
    assert.match(prompt, /a\.go:5: late is used as a value in main/)
    assert.match(prompt, /save is called in file-level code/)
    assert.deepEqual(attachments.map((a) => a.startLine), [1, 40, 50])
  })

  it('asks the agent with the chain and bounded code', () => {
    const { prompt, attachments } = callPathPrompt(answer({ chains: [[main, plan, js, save]] }))
    assert.match(prompt, /^Explain how `main` reaches `save`/)
    assert.match(prompt, /main \(a\.go:1\)\n→ plan \(a\.go:10\)  called at a\.go:3: plan\(x\)\n→ may call js\.run \(a\.go:20\)\n→ save/)
    assert.deepEqual(attachments[0], { path: '/w/a.go', startLine: 1, endLine: 80 })
    assert.equal(attachments.length, 4)
    const long = Array.from({ length: 30 }, (_, i) => step(`f${i}`, i + 1))
    assert.equal(callPathPrompt(answer({ chains: [long] })).attachments.length, 12)
  })

  it('offers what can be called', () => {
    for (const kind of [6, 9, 12]) assert.ok(canBeCalled({ kind, path: 'a.go' }))
    assert.ok(canBeCalled({ kind: 14, path: 'a.ts' })) // const f = () => …
    assert.ok(!canBeCalled({ kind: 14, path: 'a.go' }))
    assert.ok(!canBeCalled({ kind: 11, path: 'a.ts' }))
  })
})
