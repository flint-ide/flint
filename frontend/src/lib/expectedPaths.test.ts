import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { formatExpectedPaths, globProblem, MAX_EXPECTED, parseExpectedPaths } from './expectedPaths'

describe('parseExpectedPaths', () => {
  it('splits on commas and new lines, trims, drops empty entries and duplicates', () => {
    assert.deepEqual(parseExpectedPaths(' src/** , *.go\r\n\n docs ,src/**'), { globs: ['src/**', '*.go', 'docs'], error: '' })
  })

  it('reads empty text as none', () => {
    assert.deepEqual(parseExpectedPaths(' ,\n '), { globs: [], error: '' })
  })

  it('names the first glob Go would refuse', () => {
    assert.match(parseExpectedPaths('src, /etc').error, /^Expected paths: \/etc: use a path relative/)
    assert.match(parseExpectedPaths('src/../x').error, /"\.\." is not allowed/)
    assert.match(parseExpectedPaths('src/[ab]').error, /are not allowed/)
  })

  it('bounds the count, duplicates not counted', () => {
    const many = Array.from({ length: MAX_EXPECTED }, (_, i) => `d${i}`)
    assert.equal(parseExpectedPaths([...many, 'd0'].join(',')).error, '')
    assert.match(parseExpectedPaths([...many, 'extra'].join(',')).error, /at most 20 globs/)
  })
})

describe('globProblem', () => {
  it('accepts the scope syntax', () => {
    for (const g of ['src', 'src/', 'src/**', '*.go', 'a/*/b?.ts', '**/test/**']) assert.equal(globProblem(g), '', g)
  })

  it('refuses what CheckScopeGlob refuses', () => {
    for (const g of ['/abs', 'a//b', './x', 'a/{b,c}', 'a\\b', 'tab\there', 'x'.repeat(201)]) assert.notEqual(globProblem(g), '', g)
  })
})

describe('formatExpectedPaths', () => {
  it('puts one glob per line', () => {
    assert.equal(formatExpectedPaths(['src/**', '*.go']), 'src/**\n*.go')
    assert.equal(formatExpectedPaths(null), '')
  })
})
