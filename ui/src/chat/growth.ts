// Test-only helpers for checking how a function's cost grows with its input,
// which a busy machine does not change, instead of bounding its wall-clock
// time, which it does: a slower machine slows every size alike.

/**
 * The cost of one call of run, as measured by now (milliseconds): the minimum
 * over rounds, each repeating run until at least minMs have passed. The
 * minimum drops rounds that were preempted or met a garbage collection.
 */
export function perCall(run: () => void, now: () => number, rounds = 5, minMs = 5): number {
  let best = Infinity
  for (let r = 0; r < rounds; r++) {
    const started = now()
    let calls = 0
    let elapsed = 0
    do {
      run()
      calls++
      elapsed = now() - started
    } while (elapsed < minMs)
    best = Math.min(best, elapsed / calls)
  }
  return best
}

/**
 * How much more one call of run costs on an input factor times larger: about
 * factor for linear work, factor² for quadratic. inputOf builds the input of
 * a size outside the measurement.
 */
export function growth<T>(inputOf: (n: number) => T, run: (input: T) => void, n: number, factor: number, now: () => number): number {
  const small = inputOf(n)
  const large = inputOf(n * factor)
  const base = perCall(() => run(small), now)
  return perCall(() => run(large), now) / Math.max(base, Number.MIN_VALUE)
}
