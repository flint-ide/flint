// A small line diff for a few dozen lines while typing (recent edits, the
// answer of an edit prediction). Diffs of whole files are Go's.

/** Lines fromA–toA of the old text became lines fromB–toB of the new one (end exclusive). */
export interface LineChange {
  fromA: number
  toA: number
  fromB: number
  toB: number
}

/** Above this many cells the middle counts as one change instead of being compared line by line. */
const MAX_CELLS = 160_000

/** What changed from a to b, in order; [] when they are equal. */
export function diffLines(a: readonly string[], b: readonly string[]): LineChange[] {
  let start = 0
  while (start < a.length && start < b.length && a[start] === b[start]) start++
  let endA = a.length
  let endB = b.length
  while (endA > start && endB > start && a[endA - 1] === b[endB - 1]) {
    endA--
    endB--
  }
  if (start === endA && start === endB) return []
  const n = endA - start
  const m = endB - start
  if (n === 0 || m === 0 || n * m > MAX_CELLS) return [{ fromA: start, toA: endA, fromB: start, toB: endB }]

  // Longest common subsequence: len[i][j] of a[start+i…] and b[start+j…].
  const w = m + 1
  const len = new Uint32Array((n + 1) * w)
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      len[i * w + j] = a[start + i] === b[start + j] ? len[(i + 1) * w + j + 1] + 1 : Math.max(len[(i + 1) * w + j], len[i * w + j + 1])
    }
  }
  const out: LineChange[] = []
  let i = 0
  let j = 0
  while (i < n || j < m) {
    if (i < n && j < m && a[start + i] === b[start + j]) {
      i++
      j++
      continue
    }
    const change = { fromA: start + i, toA: 0, fromB: start + j, toB: 0 }
    while ((i < n || j < m) && !(i < n && j < m && a[start + i] === b[start + j])) {
      if (j >= m || (i < n && len[(i + 1) * w + j] >= len[i * w + j + 1])) i++
      else j++
    }
    out.push({ ...change, toA: start + i, toB: start + j })
  }
  return out
}
