import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import { diffLines } from './lineDiff'

const L = (s: string) => [...s]
const at = (fromA: number, toA: number, fromB: number, toB: number) => ({ fromA, toA, fromB, toB })

describe('diffLines', () => {
  for (const [name, a, b, want] of [
    ['equal', 'abc', 'abc', []],
    ['replaced', 'abc', 'axc', [at(1, 2, 1, 2)]],
    ['added', 'abc', 'abxc', [at(2, 2, 2, 3)]],
    ['removed', 'abc', 'ac', [at(1, 2, 1, 1)]],
    ['two places', 'abcdef', 'aXcdYef', [at(1, 2, 1, 2), at(4, 4, 4, 5)]],
    ['from nothing', '', 'a', [at(0, 0, 0, 1)]],
    ['a repeated line', 'aab', 'aaab', [at(2, 2, 2, 3)]],
  ] as const) {
    it(name, () => assert.deepEqual(diffLines(L(a), L(b)), want))
  }

  it('rebuilds the new text from its changes', () => {
    const a = L('the quick brown fox jumps')
    const b = L('the quack brawn box jumped!')
    let out = [...a]
    for (const c of diffLines(a, b).reverse()) out = [...out.slice(0, c.fromA), ...b.slice(c.fromB, c.toB), ...out.slice(c.toA)]
    assert.deepEqual(out, b)
  })

  it('does not compare huge texts line by line', () => {
    const a = Array.from({ length: 1000 }, (_, i) => `a${i}`)
    const b = Array.from({ length: 1000 }, (_, i) => `b${i}`)
    b[500] = 'a500'
    assert.deepEqual(diffLines(a, b), [at(0, 1000, 0, 1000)])
  })
})
