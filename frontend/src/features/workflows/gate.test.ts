import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { changedText, gateLines, gateTargetLabel, namedList, plural, type GateRepoInfo, type GateSummaryInfo } from './gate'

const repo = (over: Partial<GateRepoInfo> = {}): GateRepoInfo => ({
  repo: '', task: 't1', note: '', files: 0, added: 0, deleted: 0, truncated: false, reviewed: 0, scoped: false,
  outside: [], outsideCount: 0, overlaps: [], overlapCount: 0, overlapNote: '', ...over,
})

const summary = (over: Partial<GateSummaryInfo> = {}): GateSummaryInfo => ({
  gate: 'approve', evidence: [], criteriaCut: 0, checks: [], checking: false, repos: [repo()], reviews: [], sentBack: [], continued: [], notRun: [], artifacts: [],
  cost: { total: { inputTokens: 0, outputTokens: 0, costUsd: 0 } as GateSummaryInfo['cost']['total'], estimated: false, unpriced: false, partial: false },
  ...over,
})

describe('gate summary', () => {
  it('words counts and lists', () => {
    assert.equal(plural(1, 'file'), '1 file')
    assert.equal(plural(3, 'file'), '3 files')
    assert.equal(namedList(['a', 'b', 'c'], 5, 'file'), '5 files: a, b, c and 2 more')
    assert.equal(namedList(['a'], 1, 'task'), '1 task: a')
    assert.equal(changedText({ files: 12, added: 340, deleted: 25 }), '12 files, +340 −25')
    assert.equal(changedText({ files: 0, added: 0, deleted: 0 }), 'no files changed')
  })

  it('leaves out lines with nothing to say', () => {
    const lines = gateLines(summary({ repos: [repo({ files: 1, added: 2 })] }))
    assert.deepEqual(lines.map((l) => [l.label, l.text]), [['Changes', '1 file, +2 −0'], ['Reviewed by you', '0 of 1 file']])
    assert.deepEqual(lines[0].target, { kind: 'changes', task: 't1' })
    // Nothing changed: said, with nothing to open and nothing to review.
    assert.equal(gateLines(summary())[0].target, undefined)
    assert.equal(gateLines(summary()).length, 1)
  })

  it('says what could not be read instead of zero', () => {
    const lines = gateLines(summary({ repos: [repo({ note: 'could not read the changes: the worktree is gone' })] }))
    assert.equal(lines.length, 1)
    assert.equal(lines[0].text, 'could not read the changes: the worktree is gone')
    assert.ok(lines[0].attention)
    assert.ok(!lines.some((l) => l.text.includes('no files')))
  })

  it('puts every fact in the order of flint run show, each leading where it can', () => {
    const s = summary({
      repos: [repo({
        repo: 'web', files: 12, added: 340, deleted: 25, reviewed: 2, scoped: true, truncated: true, outside: ['a.go', 'b.go', 'c.go'], outsideCount: 5,
        overlaps: [{ task: 't2', title: 'Fix login', files: 3 }], overlapCount: 1, overlapNote: '',
      })],
      reviews: [{ index: 2, step: 'review', title: 'Review', verdict: 'pass' }, { index: 3, step: 'sec', title: 'Security', verdict: 'fail' }],
      sentBack: [{ index: 1, step: 'implement', title: 'Implement', count: 2, missed: 0 }],
      continued: [{ index: 3, step: 'sec', title: 'Security', count: 0, missed: 0 }],
      notRun: [{ index: 4, step: 'docs', title: 'Docs', count: 0, missed: 0 }],
      artifacts: [{ index: 0, step: 'plan', title: 'Plan', count: 1, missed: 1 }],
      cost: { total: { inputTokens: 412000, outputTokens: 38000, costUsd: 3.1 } as GateSummaryInfo['cost']['total'], estimated: false, unpriced: false, partial: true },
    })
    const lines = gateLines(s)
    assert.deepEqual(lines.map((l) => `${l.label}: ${l.text}`), [
      'Changes in web: 12 files, +340 −25',
      'Reviewed by you in web: 2 of 12 files',
      'Outside the requested scope in web: 5 files: a.go, b.go, c.go and 2 more',
      'Scope in web: only the first files were checked; open the changes for the rest',
      'Also changed by other tasks in web: 1 task: Fix login (3 files)',
      'Review: review passed',
      'Security: review failed',
      'Sent back: Implement: 2 times',
      'Continued past a failure: Security',
      'Not run: Docs (its condition did not hold)',
      'Files kept: Plan: 1 (1 not kept)',
      `Cost so far: ${lines.at(-1)?.text.replace(' (partial)', '')} (partial)`,
    ])
    assert.deepEqual(lines.filter((l) => l.attention).map((l) => l.key), ['repo:web:outside', 'repo:web:overlaps', 'review:sec', 'continued:sec'])
    assert.deepEqual(lines.find((l) => l.key === 'sentBack:implement')?.target, { kind: 'step', index: 1 })
    assert.equal(lines.find((l) => l.key === 'cost')?.target, undefined)
    assert.equal(new Set(lines.map((l) => l.key)).size, lines.length)
  })

  it('labels the way to a line', () => {
    assert.equal(gateTargetLabel({ kind: 'changes', task: 't' }), 'Show changes')
    assert.equal(gateTargetLabel({ kind: 'step', index: 1 }), 'Show step')
  })
})
