// The changed files of an agent task split by the scope of its defined agent
// (TaskChanges.outside, marked in Go with the matcher that gates the agent's
// edits). A review aid: edits through a shell bypass the scope, so what landed
// outside it is shown first. Pure, testable with node:test.

/** The files outside the scope, then those inside; `scoped` is false when nothing is outside (one flat list). */
export interface ScopeGroups<F> {
  scoped: boolean
  outside: F[]
  inside: F[]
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
