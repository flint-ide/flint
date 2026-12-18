// The changed files of an agent task split by its expected paths or, without
// them, by the scope of its defined agent (TaskChanges.outside, marked in Go
// with the matcher that gates the agent's edits; TaskChanges.scopeFrom says
// which). A review aid: expected paths are never enforced and edits through a
// shell bypass a scope, so what landed outside is shown first. Pure, testable
// with node:test.

/** The files outside the scope, then those inside; `scoped` is false when nothing is outside (one flat list). */
export interface ScopeGroups<F> {
  scoped: boolean
  outside: F[]
  inside: F[]
}

/** The section titles and the explanation for the globs a task's files were checked against. */
export interface ScopeWording {
  outside: string
  inside: string
  tooltip: string
}

/** Words the split truthfully: 'task' is the task's expected paths, anything else its agent's scope. */
export function scopeWording(scope: readonly string[], scopeFrom: string): ScopeWording {
  const globs = scope.join(', ')
  if (scopeFrom === 'task') {
    return {
      outside: 'Outside the expected paths',
      inside: 'In the expected paths',
      tooltip: `The task's expected paths: ${globs}. A review aid only: the agent was not stopped from editing elsewhere.`,
    }
  }
  return {
    outside: 'Outside the requested scope',
    inside: 'In scope',
    tooltip: `The agent's scope: ${globs}. Flint asks before edits outside it, but commands the agent runs can write anywhere: a review aid, not enforcement.`,
  }
}

/** Splits files by `outside` (their paths), keeping their order; with nothing outside, every file is inside. */
export function groupByScope<F extends { path: string }>(files: readonly F[] | null | undefined, outside: readonly string[] | null | undefined): ScopeGroups<F> {
  const list = files ?? []
  const out = new Set(outside ?? [])
  const groups: ScopeGroups<F> = { scoped: false, outside: [], inside: [] }
  for (const f of list) (out.has(f.path) ? groups.outside : groups.inside).push(f)
  groups.scoped = groups.outside.length > 0
  return groups
}
