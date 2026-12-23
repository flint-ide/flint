// The person's recent edits, as the context of an edit prediction: small
// unified diffs, oldest first. Edits near each other in one file are one
// entry until the person edits somewhere else, so typing a word is one edit
// and typing it and taking it back is none. Everything is bounded: a few
// finished entries as text, plus the one still open, which keeps the file as
// it was before it (CodeMirror's Text shares what did not change).
import type { ChangeDesc, Text } from '@codemirror/state'
import { diffLines } from './lineDiff'

/** Finished entries kept; Go sends at most as many. */
export const MAX_EDITS = 6
/** Edits at most this many lines apart are one entry. */
const NEAR_LINES = 8
const CONTEXT_LINES = 3
/** A larger diff (a reformatted or pasted file) says little and is dropped. */
const MAX_DIFF_CHARS = 2000

/** One recent edit: the unified diff (hunks only) of the file at path. */
export interface RecentEdit {
  path: string
  diff: string
}

/** The edit being made: base became now, only between from and toBase / toNow. */
interface OpenEdit {
  path: string
  base: Text
  now: Text
  from: number
  toBase: number
  toNow: number
}

export class EditHistory {
  private done: RecentEdit[] = []
  private open: OpenEdit | null = null

  /** Adds a change of the file at path that turned before into after. */
  record(path: string, before: Text, after: Text, changes: ChangeDesc): void {
    let from = Infinity
    let to = 0
    changes.iterChangedRanges((fromA, toA) => {
      from = Math.min(from, fromA)
      to = Math.max(to, toA)
    })
    if (from > to) return
    let o = this.open
    if (!o || o.path !== path || o.now !== before || !near(before, o, from, to)) {
      this.finish()
      o = { path, base: before, now: before, from, toBase: to, toNow: to }
    }
    // Outside of from–toNow, before and base are the same text.
    const end = Math.max(o.toNow, to)
    this.open = {
      path,
      base: o.base,
      now: after,
      from: Math.min(o.from, from),
      toBase: o.toBase + end - o.toNow,
      toNow: end + after.length - before.length,
    }
  }

  /** The recent edits, oldest first. */
  edits(): RecentEdit[] {
    const diff = this.open ? diffOf(this.open) : ''
    return diff ? [...this.done, { path: this.open!.path, diff }].slice(-MAX_EDITS) : [...this.done]
  }

  /** The file at path as it was before its latest edit, while that is known. */
  before(path: string): Text | null {
    return this.open?.path === path ? this.open.base : null
  }

  clear(): void {
    this.done = []
    this.open = null
  }

  private finish(): void {
    const o = this.open
    this.open = null
    const diff = o ? diffOf(o) : ''
    if (o && diff) this.done = [...this.done, { path: o.path, diff }].slice(-MAX_EDITS)
  }
}

function near(doc: Text, o: OpenEdit, from: number, to: number): boolean {
  const above = doc.lineAt(o.from).number - doc.lineAt(to).number
  const below = doc.lineAt(from).number - doc.lineAt(o.toNow).number
  return Math.max(above, below) <= NEAR_LINES
}

/** The open edit as one hunk with context lines; '' when nothing changed or it is too large. */
function diffOf(o: OpenEdit): string {
  if (o.toBase - o.from > MAX_DIFF_CHARS || o.toNow - o.from > MAX_DIFF_CHARS) return ''
  const first = Math.max(1, o.base.lineAt(o.from).number - CONTEXT_LINES)
  const linesOf = (doc: Text, to: number) => {
    const last = Math.min(doc.lines, doc.lineAt(to).number + CONTEXT_LINES)
    return doc.sliceString(doc.line(first).from, doc.line(last).to).split('\n')
  }
  const a = linesOf(o.base, o.toBase)
  const b = linesOf(o.now, o.toNow)
  const changes = diffLines(a, b)
  if (!changes.length) return ''
  // The touched range can be wider than what changed: context again from the first and last change.
  const start = Math.max(0, changes[0].fromA - CONTEXT_LINES)
  const last = changes[changes.length - 1]
  const tail = Math.min(CONTEXT_LINES, a.length - last.toA)
  const out: string[] = []
  let at = start
  for (const c of changes) {
    for (; at < c.fromA; at++) out.push(' ' + a[at])
    for (const line of a.slice(c.fromA, c.toA)) out.push('-' + line)
    for (const line of b.slice(c.fromB, c.toB)) out.push('+' + line)
    at = c.toA
  }
  for (const line of a.slice(last.toA, last.toA + tail)) out.push(' ' + line)
  const diff = `@@ -${first + start},${last.toA + tail - start} +${first + start},${last.toB + tail - start} @@\n${out.join('\n')}\n`
  return diff.length > MAX_DIFF_CHARS ? '' : diff
}
