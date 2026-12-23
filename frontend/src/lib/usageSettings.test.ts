import { it as test } from 'node:test'
import assert from 'node:assert/strict'
import { coerceUsage, DEFAULT_USAGE, formatPrices, parsePrices } from './usageSettings'

test('coerceUsage keeps valid values and defaults the rest', () => {
  assert.deepEqual(coerceUsage(undefined), DEFAULT_USAGE)
  const u = coerceUsage({
    retentionDays: 2, dailyBudgetUsd: 5, taskBudgetTokens: -1, pauseOverBudget: true,
    prices: { 'gpt-5': { in: 1.25, out: 10 }, ' bad': { in: 1 }, huge: { in: 1e9 } },
  })
  assert.equal(u.retentionDays, 90)
  assert.equal(u.dailyBudgetUsd, 5)
  assert.equal(u.taskBudgetTokens, 0)
  assert.equal(u.pauseOverBudget, true)
  assert.equal(u.planWarnPercent, 80)
  assert.equal(coerceUsage({ planWarnPercent: 0 }).planWarnPercent, 0)
  assert.equal(coerceUsage({ planWarnPercent: 101 }).planWarnPercent, 80)
  assert.deepEqual(u.prices, { 'gpt-5': { in: 1.25, out: 10 } })
})

test('prices parse from "model in out" lines and format back', () => {
  const { prices, invalid } = parsePrices('gpt-5 1.25 10 0.125\n# comment\n\ngpt-5-mini 0.25  # out defaults to 0\ntoo many words in here\nneg -1 2')
  assert.deepEqual(prices, { 'gpt-5': { in: 1.25, out: 10, cacheRead: 0.125 }, 'gpt-5-mini': { in: 0.25, out: 0 } })
  assert.deepEqual(invalid, ['too many words in here', 'neg -1 2'])
  assert.equal(formatPrices(prices), 'gpt-5 1.25 10 0.125\ngpt-5-mini 0.25 0')
  assert.equal(coerceUsage({ countCacheReads: true }).countCacheReads, true)
  assert.equal(DEFAULT_USAGE.countCacheReads, false)
})

test('prices take a cache-write price as the fifth number', () => {
  const { prices, invalid } = parsePrices('claude-x 4 20 0.2 8\nclaude-y 4 20 0 8\nclaude-z 1 2 3 4 5\nbad 1 2 3 -1')
  assert.deepEqual(prices, { 'claude-x': { in: 4, out: 20, cacheRead: 0.2, cacheWrite: 8 }, 'claude-y': { in: 4, out: 20, cacheWrite: 8 } })
  assert.deepEqual(invalid, ['claude-z 1 2 3 4 5', 'bad 1 2 3 -1'])
  assert.equal(formatPrices(prices), 'claude-x 4 20 0.2 8\nclaude-y 4 20 0 8')
  assert.deepEqual(parsePrices(formatPrices(prices)).prices, prices)
  assert.deepEqual(coerceUsage({ prices: { m: { in: 1, out: 2, cacheWrite: 3 } } }).prices, { m: { in: 1, out: 2, cacheWrite: 3 } })
  assert.deepEqual(coerceUsage({ prices: { m: { in: 1, out: 2, cacheWrite: -3 } } }).prices, {})
})
