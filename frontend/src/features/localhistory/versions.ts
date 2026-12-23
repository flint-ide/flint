// What the Local History tab says about versions (pure; Go: causeText in
// internal/features/localhistory/cli.go says the same in a terminal).
import type { Cause, Version } from '../../../bindings/flint/internal/filehistory/models'

export type { Cause, Version }

export const HISTORY_VIEW = 'localhistory'
export const DELETED_VIEW = 'localhistory-deleted'

const YOU: Record<string, string> = {
  create: 'You created the file', rename: 'You renamed the file', replace: 'Replace in Files', refactor: 'Refactoring',
  rollback: 'You rolled it back', restore: 'You restored it', delete: 'You deleted the file',
}

/** What made a version: the line of its row, and in muted text what it belongs to. */
export function causeLabel(v: { cause: Cause; deleted?: boolean }): { text: string; detail: string } {
  const c = v.cause
  switch (c.kind) {
    case 'you':
      return { text: YOU[c.what ?? ''] ?? 'You saved it', detail: '' }
    case 'agent':
      return { text: v.deleted ? `${c.agent} deleted the file` : `${c.agent ?? 'An agent'} edited it`, detail: c.title ?? '' }
    case 'before':
      if (c.what === 'commit') return { text: 'Last commit', detail: '' }
      return { text: c.what === 'opened' ? 'When Flint opened the folder' : 'Before the first change Flint saw', detail: '' }
  }
  const text = v.deleted ? 'Deleted outside Flint' : 'Changed outside Flint'
  if (c.what === 'commit') return { text, detail: 'back to the last commit' }
  if (c.what === 'away') return { text, detail: 'while Flint was not watching' }
  return { text, detail: c.agent ? `while ${c.agent} was working` : '' }
}

/** "14:02" today, else "Dec 21, 14:02" (with the year when it is another one). */
export function timeLabel(ms: number, now = Date.now()): string {
  const d = new Date(ms)
  const n = new Date(now)
  const pad = (x: number) => String(x).padStart(2, '0')
  const time = `${pad(d.getHours())}:${pad(d.getMinutes())}`
  if (d.toDateString() === n.toDateString()) return time
  const day = `${MONTHS[d.getMonth()]} ${d.getDate()}`
  return d.getFullYear() === n.getFullYear() ? `${day}, ${time}` : `${day} ${d.getFullYear()}, ${time}`
}

const MONTHS = ['Jan', 'Feb', 'Mar', 'Apr', 'May', 'Jun', 'Jul', 'Aug', 'Sep', 'Oct', 'Nov', 'Dec']

/** The time to the second, the size and the path a version had when that is not the file's path now. */
export function versionTooltip(v: Version, path: string): string {
  const lines = [new Date(v.time).toLocaleString()]
  if (!v.deleted) lines.push(`${(v.size ?? 0).toLocaleString()} bytes`)
  if (v.path !== path) lines.push(`then ${v.path}`)
  return lines.join('\n')
}

/** The version to show first: the newest one that differs from the file as it is, else the newest with a text. */
export function firstToShow(versions: readonly Version[], exists: boolean): number {
  const texts = versions.flatMap((v, i) => (v.deleted ? [] : [i]))
  if (texts.length === 0) return 0
  if (!exists) return texts[0]
  return texts.find((i) => versions[i].hash !== versions[texts[0]].hash) ?? texts[0]
}

/** The tab data of the two views: a file or a folder. */
export function coercePath(data: unknown): string {
  const path = (data as { path?: unknown } | null)?.path
  return typeof path === 'string' ? path : ''
}

/** path below folder, for a list of the folder's files. */
export function below(folder: string, path: string): string {
  return path.startsWith(`${folder}/`) ? path.slice(folder.length + 1) : path
}
