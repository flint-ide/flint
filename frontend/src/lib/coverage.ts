// Go test coverage as data: what the last run covered, what that means for the
// lines a diff changed, and the prompt asking an agent for the missing tests.
// Go finds the lines (CoverageAPI.Marks); nothing here touches the editor.
import { relativePath } from './agentPrompt'

export type CoverageStatus = 'covered' | 'uncovered' | 'partial'

/** Coverage of one 1-based line (coverage.Mark); lines without statements have none. */
export interface CoverageMark {
  line: number
  status: CoverageStatus
}

/** Statements of a file or a whole run, and how many of them ran. */
export interface CoverageCount {
  statements: number
  covered: number
}

/** "78.3%", rounded down so that only full coverage reads 100%; '' without statements. */
export function coveragePercent({ statements, covered }: CoverageCount): string {
  if (statements <= 0) return ''
  return `${Math.floor((covered / statements) * 1000) / 10}%`
}

export interface ChangedCoverage {
  /** Changed lines with statements. */
  total: number
  covered: number
  /** Changed lines no test ran, or only in part. */
  uncovered: number[]
}

/** Coverage of the lines a diff added or changed (hunks: 0-based, half-open, as DiffAPI returns them). */
export function changedCoverage(marks: readonly CoverageMark[], hunks: readonly { fromB: number; toB: number }[]): ChangedCoverage {
  const changed = marks.filter((m) => hunks.some((h) => m.line > h.fromB && m.line <= h.toB))
  return {
    total: changed.length,
    covered: changed.filter((m) => m.status === 'covered').length,
    uncovered: changed.filter((m) => m.status !== 'covered').map((m) => m.line),
  }
}

/** Sorted lines as ranges: 3,4,5,9 → [3,5],[9,9]. */
export function lineRanges(lines: readonly number[]): [number, number][] {
  const out: [number, number][] = []
  for (const line of lines) {
    const last = out[out.length - 1]
    if (last && line === last[1] + 1) last[1] = line
    else out.push([line, line])
  }
  return out
}

/** Ranges named in the prompt; the agent reads the file for the rest. */
export const MAX_PROMPT_RANGES = 20

/** Asks for tests of a file's changed lines that no test runs. */
export function uncoveredPrompt(path: string, root: string, lines: readonly number[]): string {
  const ranges = lineRanges(lines)
  const named = ranges.slice(0, MAX_PROMPT_RANGES).map(([a, b]) => (a === b ? `${a}` : `${a}-${b}`))
  const more = ranges.length - named.length
  return (
    `The package's tests don't run these changed lines of ${relativePath(path, root)}: ${named.join(', ')}${more > 0 ? ` and ${more} more places` : ''}.\n\n` +
    'Add tests that check what this code should do, in the style of the tests next to it. ' +
    "Don't change the code to make it easier to cover; if a line can't be reached or isn't worth a test, say so."
  )
}
