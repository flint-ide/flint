import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { MAX_PROMPT_RANGES, changedCoverage, coveragePercent, lineRanges, uncoveredPrompt, type CoverageMark } from './coverage'

describe('coveragePercent', () => {
  it('rounds down, so only full coverage is 100%', () => {
    assert.equal(coveragePercent({ statements: 3, covered: 2 }), '66.6%')
    assert.equal(coveragePercent({ statements: 100000, covered: 99999 }), '99.9%')
    assert.equal(coveragePercent({ statements: 7, covered: 7 }), '100%')
    assert.equal(coveragePercent({ statements: 7, covered: 0 }), '0%')
  })
  it('is empty without statements', () => assert.equal(coveragePercent({ statements: 0, covered: 0 }), ''))
})

describe('changedCoverage', () => {
  const marks: CoverageMark[] = [
    { line: 1, status: 'covered' },
    { line: 3, status: 'covered' },
    { line: 4, status: 'uncovered' },
    { line: 5, status: 'partial' },
    { line: 9, status: 'uncovered' },
  ]
  it('counts only changed lines, a partly covered one as uncovered', () => {
    assert.deepEqual(changedCoverage(marks, [{ fromB: 2, toB: 5 }]), { total: 3, covered: 1, uncovered: [4, 5] })
  })
  it('ignores a pure deletion', () => {
    assert.deepEqual(changedCoverage(marks, [{ fromB: 3, toB: 3 }]), { total: 0, covered: 0, uncovered: [] })
  })
})

describe('uncoveredPrompt', () => {
  it('names the file and joins neighbouring lines', () => {
    assert.deepEqual(lineRanges([3, 4, 5, 9]), [[3, 5], [9, 9]])
    assert.match(uncoveredPrompt('/p/a/b.go', '/p', [3, 4, 5, 9]), /^The package's tests don't run these changed lines of a\/b\.go: 3-5, 9\.\n/)
  })
  it('is bounded', () => {
    const lines = Array.from({ length: MAX_PROMPT_RANGES + 5 }, (_, i) => i * 2 + 1)
    assert.match(uncoveredPrompt('/p/a.go', '/p', lines), /, 39 and 5 more places\./)
  })
})
