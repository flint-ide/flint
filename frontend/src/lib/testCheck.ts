// Whether a test fails without the change it came with (Go: internal/testcheck, docs/design/test-check.md). Go makes
// the check and words the result; this only says when to offer what. Pure, testable with node:test.

/** Mirrors Go's testcheck.Shown. */
export interface TestCheckInfo {
  test: string
  file: string
  verdict: string
  text: string
  detail: string
  output: string
  stale: string
}

/** Mirrors Go's TaskTestCheck. */
export interface TaskTestCheckInfo {
  tests: TestCheckInfo[] | null
  left: number
  why: string
  stale: string
}

/** Said on the buttons that start a check: what it does, and that it is safe to press. */
export const TEST_CHECK_TITLE = "Runs the test in a copy of the worktree, with the task's change and with the code as it was before it. A test that still passes does not notice the change."

/** The only result an agent can act on; an unknown verdict is never one. */
export const stillPasses = (c: Pick<TestCheckInfo, 'verdict'>): boolean => c.verdict === 'passes'

/** The result in one line. A result of other code says so first: it is what a reader could miss. */
export const factText = (c: Pick<TestCheckInfo, 'text' | 'stale'>): string => (c.stale ? `Out of date: ${c.text.replace(/^./, (l) => l.toLowerCase())}` : c.text)

/** The rest on hover: why it is out of date, and what was taken out for it. */
export const factTitle = (c: Pick<TestCheckInfo, 'detail' | 'stale'>): string => [c.stale, c.detail].filter(Boolean).map((l) => l.replace(/^./, (x) => x.toUpperCase())).join('\n')

/** What "Ask agent" leaves in the chat draft for a test that does not notice the change. */
export function stillPassesPrompt(c: Pick<TestCheckInfo, 'test' | 'file' | 'detail'>): string {
  const where = c.file ? ` in ${c.file}` : ''
  const how = c.detail ? ` (${c.detail.replace(/^./, (l) => l.toLowerCase())})` : ''
  return `The test ${c.test}${where} still passes when the change of this task is taken out${how}. So it does not show that the change works. Find out why, and make the test fail without the change, or say which other test covers it. Do not weaken the code to make a test fail.`
}

/** The changed files hold a test Flint can run by its name (Go: testrun.FileLang): else there is nothing to offer. */
export const hasTests = (files: readonly { path: string }[]): boolean =>
  files.some((f) => /(^|\/)(test_[^/]*\.py|[^/]*_test\.(go|py)|[^/]*\.(test|spec)\.[cm]?[jt]sx?|__tests__\/.*\.[cm]?[jt]sx?)$/.test(f.path))

/** What is said about the check as a whole, '' when the rows say it all. */
export function taskCheckNote(c: TaskTestCheckInfo): string {
  if (c.why) return `Could not tell whether the changed tests fail without the change: ${c.why}`
  const notes = []
  if (!c.tests?.length) notes.push('No changed test was found')
  if (c.stale) notes.push(`Out of date: ${c.stale}`)
  if (c.left > 0) notes.push(`${c.left} more not checked`)
  return notes.join('. ')
}
