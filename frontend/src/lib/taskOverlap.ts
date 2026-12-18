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

/** One other task that changed some of the same files; `files` is what the data lists, `more` how many it left out. */
export interface OverlapEntry {
  task: string
  title: string
  files: string[]
  more: number
}

/** The other tasks of an overlap with their titles, for the badge's popover. */
export function overlapEntries(o: TaskOverlap | undefined, titleOf: (id: string) => string | undefined): OverlapEntry[] {
  return (o?.with ?? []).map((w) => ({ task: w.task, title: titleOf(w.task) || w.task, files: w.files, more: w.more }))
}

/** "and N more" for the shared files the data does not list; '' when it lists them all. */
export function moreFilesText(more: number): string {
  return more > 0 ? `and ${more} more shared ${more === 1 ? 'file' : 'files'} not listed` : ''
}

/** A task title shortened for a small marker; the full text belongs in a tooltip. */
export function shortTitle(title: string, max = 20): string {
  const t = title.trim()
  return t.length <= max ? t : `${t.slice(0, max - 1).trimEnd()}…`
}

/** The marker of one changed file that other tasks changed too. */
export interface FileMarker {
  label: string
  /** Full text for title and aria-label. */
  tooltip: string
  /** The other tasks (ids) that changed the file. */
  tasks: string[]
}

/**
 * Per changed file, which other tasks changed it too, from the listed shared files only: a file
 * that is not in the map may still be shared when an entry has `more > 0`, so a missing marker is
 * never a claim that nobody else changed it.
 */
export function fileMarkers(o: TaskOverlap | undefined, titleOf: (id: string) => string | undefined): Map<string, FileMarker> {
  const by = new Map<string, { id: string; title: string }[]>()
  for (const e of overlapEntries(o, titleOf)) {
    for (const f of e.files) {
      const list = by.get(f) ?? []
      list.push({ id: e.task, title: e.title })
      by.set(f, list)
    }
  }
  const out = new Map<string, FileMarker>()
  for (const [path, list] of by) {
    const names = list.map((x) => `“${x.title}”`).join(', ')
    out.set(path, {
      label: list.length === 1 ? `also in ${shortTitle(list[0].title)}` : `also in ${list.length} tasks`,
      tooltip: `Also changed by ${names}: may conflict when merged (file overlap only)`,
      tasks: list.map((x) => x.id),
    })
  }
  return out
}
