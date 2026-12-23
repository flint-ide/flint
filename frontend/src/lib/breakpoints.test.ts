import { describe, it } from 'node:test'
import assert from 'node:assert/strict'
import {
  breakpointKind, cleanOptions, describeBreakpoint, MAX_EXPRESSION, parseBreakpoints, sameBreakpoints, savedBreakpoints, toggleLine, withBreakpoints, withOptions,
} from './breakpoints'

const A = '/p/a.go'

describe('breakpoints', () => {
  it('toggles lines, keeping them sorted, and drops empty files', () => {
    let map = toggleLine({}, A, 9)
    map = toggleLine(map, A, 3)
    assert.deepEqual(map, { [A]: [{ line: 3 }, { line: 9 }] })
    map = toggleLine(toggleLine(map, A, 3), A, 9)
    assert.deepEqual(map, {})
  })

  it('returns the same map when nothing changed', () => {
    const map = { [A]: [{ line: 2 }, { line: 5, condition: 'i > 1' }] }
    assert.equal(withBreakpoints(map, A, [{ line: 5, condition: 'i > 1' }, { line: 2 }]), map)
    assert.deepEqual(withBreakpoints(map, A, [{ line: 3 }, { line: 6, condition: 'i > 1' }]), { [A]: [{ line: 3 }, { line: 6, condition: 'i > 1' }] })
  })

  it('keeps the breakpoint that says more when edits join two lines', () => {
    const joined = withBreakpoints({}, A, [{ line: 2 }, { line: 2, logMessage: 'x' }, { line: 2 }])
    assert.deepEqual(joined, { [A]: [{ line: 2, logMessage: 'x' }] })
  })

  it('sets what a breakpoint does, adding or resetting it', () => {
    let map = withOptions({}, A, 4, { condition: ' i > 1 ', hitCondition: '  ' })
    assert.deepEqual(map, { [A]: [{ line: 4, condition: 'i > 1' }] })
    map = withOptions(map, A, 4, { logMessage: 'i is {i}' })
    assert.deepEqual(map, { [A]: [{ line: 4, logMessage: 'i is {i}' }] })
    assert.deepEqual(withOptions(map, A, 4, {}), { [A]: [{ line: 4 }] })
  })

  it('names each kind', () => {
    for (const [bp, kind, text] of [
      [{}, 'plain', 'Breakpoint'],
      [{ condition: 'x' }, 'conditional', 'Breakpoint: stops when x'],
      [{ hitCondition: '% 10' }, 'conditional', 'Breakpoint: stops on hits % 10'],
      [{ condition: 'x', hitCondition: '> 2' }, 'conditional', 'Breakpoint: stops when x, on hits > 2'],
      [{ logMessage: 'hi {x}', condition: 'x' }, 'log', 'Logpoint: prints “hi {x}” when x'],
    ] as const) {
      assert.equal(breakpointKind(bp), kind)
      assert.equal(describeBreakpoint(bp), text)
    }
  })

  it('compares lines and options', () => {
    assert.ok(sameBreakpoints([{ line: 1, condition: '' }], [{ line: 1 }]))
    assert.ok(!sameBreakpoints([{ line: 1, condition: 'x' }], [{ line: 1 }]))
    assert.ok(!sameBreakpoints([{ line: 1 }], [{ line: 2 }]))
  })

  it('parses sessions from before conditions, ignoring bad entries', () => {
    assert.deepEqual(parseBreakpoints({ [A]: [4, 'x', 0, 4], 'rel.go': [1], '/p/b.go': 'no' }), { [A]: [{ line: 4 }] })
    assert.deepEqual(parseBreakpoints(null), {})
    assert.deepEqual(parseBreakpoints([1]), {})
  })

  it('reads back what it saved, and nothing else', () => {
    const map = { [A]: [{ line: 1 }, { line: 7, condition: 'x', logMessage: 'y' }], '/pp/b.go': [{ line: 2 }], '/q/c.go': [{ line: 3 }] }
    const saved = savedBreakpoints(map, '/p')
    assert.deepEqual(saved, { [A]: [1, { line: 7, condition: 'x', logMessage: 'y' }] })
    assert.deepEqual(parseBreakpoints(JSON.parse(JSON.stringify(saved))), { [A]: map[A] })
    assert.deepEqual(parseBreakpoints({ [A]: [{ line: 3, condition: 5, evil: 'x' }, { condition: 'no line' }, null] }), { [A]: [{ line: 3 }] })
  })

  it('bounds an expression', () => {
    assert.equal(cleanOptions({ condition: 'x'.repeat(MAX_EXPRESSION + 5) }).condition?.length, MAX_EXPRESSION)
  })
})
