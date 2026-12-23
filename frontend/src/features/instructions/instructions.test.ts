import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { findingMarks, instructionPrompt, isInstructionFile } from './instructions'

const finding = (line: number, message: string) => ({ line, from: 4, to: 15, text: 'docs/old.md', message })

describe('instruction files', () => {
  it('knows the files agents read by themselves', () => {
    for (const p of ['/r/CLAUDE.md', '/r/web/AGENTS.md', 'C:\\r\\AGENTS.override.md', '/r/.claude/rules/go/tests.md', '/r/.flint/agents/reviewer.md']) {
      assert.equal(isInstructionFile(p), true, p)
    }
    for (const p of ['/r/README.md', '/r/agents.md', '/r/MYCLAUDE.md', '/r/.claude/settings.json', '/r/agents/x.md']) assert.equal(isInstructionFile(p), false, p)
  })

  it('marks a finding where it stands, with a way to ask an agent', () => {
    const [m] = findingMarks('/r/CLAUDE.md', [finding(3, 'docs/old.md is not in this repository.')])
    assert.deepEqual([m.kind, m.severity, m.line, m.endLine, m.from, m.to, m.message], ['diagnostic', 'warning', 3, 3, 4, 15, 'docs/old.md is not in this repository.'])
    assert.deepEqual(m.actions?.[0].command?.args, '/r/CLAUDE.md')
  })

  it('asks about every finding by file and line, with a limit', () => {
    assert.equal(instructionPrompt([{ path: '/r/CLAUDE.md', findings: [] }], '/r'), '')
    const text = instructionPrompt([{ path: '/r/web/AGENTS.md', findings: [finding(3, 'docs/old.md is not in this repository.')] }], '/r')
    assert.match(text, /\n- web\/AGENTS\.md:3: docs\/old\.md is not in this repository\.\n/)
    const many = instructionPrompt([{ path: '/r/CLAUDE.md', findings: Array.from({ length: 60 }, (_, i) => finding(i + 1, 'x')) }], '/r')
    assert.match(many, /\n- and 10 more\n/)
  })
})
