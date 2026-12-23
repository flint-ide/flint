import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { analyzeAction, DRIVERS, driverInfo, explainTitle } from './drivers'

describe('drivers', () => {
  it('has a badge of its own for every engine and survives an unknown one', () => {
    const badges = Object.values(DRIVERS).map((d) => d.badge)
    assert.equal(new Set(badges).size, badges.length)
    assert.equal(driverInfo('oracle').name, 'oracle')
  })

  it('offers Analyze where the engine can measure a run', () => {
    assert.equal(analyzeAction('sqlite'), null)
    assert.equal(analyzeAction('clickhouse')?.label, 'Pipeline')
    assert.match(analyzeAction('mysql')?.title ?? '', /only read/)
    assert.match(analyzeAction('postgres')?.title ?? '', /rolled-back/)
  })

  it('names the plan after the statement that ran', () => {
    assert.equal(explainTitle('sqlite', false), 'EXPLAIN QUERY PLAN')
    assert.equal(explainTitle('mysql', true), 'EXPLAIN ANALYZE')
    assert.equal(explainTitle('clickhouse', false), 'EXPLAIN PLAN')
  })
})
