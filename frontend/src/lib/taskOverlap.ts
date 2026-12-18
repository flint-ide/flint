// The warning on a task row that other live tasks of the repository changed
// some of the same files (TaskAPI.Overlaps). File level only: it says the
// changes may conflict, not that they do. Pure, testable with node:test.

/** Mirrors Go's agenttask.TaskOverlaps. */
export interface TaskOverlap {
  task: string
  with: { task: string; files: string[]; more: number }[]
}

const SHOWN_FILES = 5

/** Badge text and tooltip of a task's overlaps; null when there are none. `titleOf` names a task by id. */
export function overlapNote(o: TaskOverlap | undefined, titleOf: (id: string) => string | undefined): { label: string; tooltip: string } | null {
  if (!o || o.with.length === 0) return null
  const lines = o.with.map((w) => {
    const name = titleOf(w.task) || w.task
    const shown = w.files.slice(0, SHOWN_FILES)
    const rest = w.files.length - shown.length + w.more
    return `also changed by “${name}”: ${shown.join(', ')}${rest > 0 ? ` and ${rest} more` : ''}`
  })
  const n = o.with.length
  return {
    label: n === 1 ? 'overlaps 1 task' : `overlaps ${n} tasks`,
    tooltip: `These files were changed by other tasks too and may conflict when merged (file overlap only, not a merge preview):\n${lines.join('\n')}`,
  }
}
