// Which session the run panel shows. Pure, so it is testable; store/run.ts holds the state.

/** The session to draw: the wanted one while it exists, else the first (a closed or never-chosen one). */
export function shownRunKey(keys: readonly string[], wanted: string | null): string | null {
  return wanted && keys.includes(wanted) ? wanted : (keys[0] ?? null)
}

/** The session to show once `closed` is gone: its neighbour (the one after, else before) when it was the one shown. */
export function afterClose(keys: readonly string[], closed: string, shown: string | null): string | null {
  const rest = keys.filter((k) => k !== closed)
  if (shown !== closed) return shownRunKey(rest, shown)
  const i = keys.indexOf(closed)
  return rest[Math.min(i, rest.length - 1)] ?? null
}
