// "Reviewed" marks on a task's changed files (Go: tasks_reviewed.go): the person's own statement that they read a
// file's change. Go reports which listed files still have the content that was marked (TaskChanges.reviewed); a
// file that changed since is not among them. Opening a diff never marks a file. Pure, testable with node:test.

/** The TaskChanges fields the counts need. */
export interface ReviewCounts {
  count: number
  files: readonly { path: string }[]
  reviewed?: readonly string[] | null
}

/** How many of the task's changed files are reviewed (`total` counts every changed file, listed or not). */
export function reviewProgress(c: ReviewCounts | undefined): { done: number; total: number } {
  if (!c) return { done: 0, total: 0 }
  const listed = new Set(c.files.map((f) => f.path))
  const done = (c.reviewed ?? []).filter((p) => listed.has(p)).length
  return { done, total: c.count }
}

/** "2/3 reviewed" for the task row, once a file is marked or the change list is open; '' otherwise. */
export function reviewLabel(c: ReviewCounts | undefined, open: boolean): string {
  const { done, total } = reviewProgress(c)
  if (total === 0 || (done === 0 && !open)) return ''
  return `${done}/${total} reviewed`
}

/** The tooltip of that label. */
export const reviewTooltip = 'Files you marked reviewed whose content has not changed since. A mark clears by itself when the file changes again.'

/** The accessible name of a file's mark control, and of its menu entry. */
export function markLabel(path: string, reviewed: boolean): { control: string; menu: string } {
  return { control: `Reviewed by you: ${path}`, menu: reviewed ? 'Unmark reviewed' : 'Mark reviewed' }
}
