// A task's expected paths, as typed in New Agent Task and Run Workflow: globs relative to the task's
// worktree, separated by commas or new lines, in the syntax of a defined agent's profile `scope`. Go checks
// them again (agenttask.CheckExpected, agentsession.CheckScopeGlob); this only says early what Go would
// refuse. A review aid: the task's changes outside them are marked for the reviewer, the agent is not
// stopped from editing elsewhere. Pure, testable with node:test.

/** As many globs as a profile's scope may have (Go: agentsession.MaxScopeGlobs), each at most this many bytes. */
export const MAX_EXPECTED = 20
export const MAX_EXPECTED_GLOB = 200

/** The syntax, for the field's hint. */
export const EXPECTED_HINT = 'Globs relative to the worktree, comma or line separated: src (a folder), src/** (its files), *.go (a name at any depth).'

export interface ExpectedPaths {
  /** The globs, trimmed, without empty entries or duplicates, in the order typed. */
  globs: string[]
  /** Why Go would refuse them ('' when it would not). */
  error: string
}

const bytes = (s: string): number => new TextEncoder().encode(s).length

/** Why Go would refuse one glob, '' when it would not (agentsession.CheckScopeGlob). */
export function globProblem(g: string): string {
  if (bytes(g) > MAX_EXPECTED_GLOB) return `glob longer than ${MAX_EXPECTED_GLOB} bytes`
  if (g.startsWith('/')) return `${g}: use a path relative to the folder`
  if (/[\\{}[\]\u0000-\u001f\u007f-\u009f]/.test(g)) return `${g}: \\ { } [ ] and control characters are not allowed`
  for (const s of g.replace(/\/$/, '').split('/')) {
    if (s === '') return `${g} has an empty folder name`
    if (s === '.' || s === '..') return `${g}: "${s}" is not allowed`
  }
  return ''
}

/** Splits typed text into globs and says what is wrong with them, if anything. */
export function parseExpectedPaths(text: string): ExpectedPaths {
  const globs: string[] = []
  for (const part of text.split(/[,\r\n]/)) {
    const g = part.trim()
    if (g && !globs.includes(g)) globs.push(g)
  }
  let error = ''
  for (const g of globs) {
    const p = globProblem(g)
    if (p) {
      error = `Expected paths: ${p}`
      break
    }
  }
  if (!error && globs.length > MAX_EXPECTED) error = `Expected paths: at most ${MAX_EXPECTED} globs`
  return { globs, error }
}

/** A defined agent's scope as the field's text (one glob per line); '' without one. */
export const formatExpectedPaths = (globs: readonly string[] | null | undefined): string => (globs ?? []).join('\n')
