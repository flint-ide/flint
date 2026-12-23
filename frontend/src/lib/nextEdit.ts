// Next-edit predictions: the pure parts — when to ask, which lines the model
// may rewrite, and turning its version of those lines into small edits, or
// into nothing when the answer makes no sense. lib/nextEditWidget.ts wires
// them into CodeMirror; Go (internal/completions) builds the prompt.
import { Text } from '@codemirror/state'
import { diffLines, type LineChange } from './lineDiff'
import { minimalChange } from './textDiff'

// The sizes the model's format was trained on, in tokens of about 3 characters.
const WINDOW_TOKENS = 350
const AROUND_TOKENS = 150
const CHARS_PER_TOKEN = 3

// eslint-disable-next-line no-control-regex
const CONTROL = /[\u0000-\u0008\u000b-\u001f\u007f]/

/** The lines the model may rewrite (from–to, split at the cursor) and what is around them. */
export interface PredictionWindow {
  from: number
  to: number
  before: string
  head: string
  tail: string
  after: string
}

/** One replacement in the document. */
export interface Change {
  from: number
  to: number
  insert: string
}

/**
 * One predicted edit, taken with one Tab. `block` replaces whole lines by
 * whole lines: it is shown as the old lines with the new ones below; the
 * others are shown in place.
 */
export interface NextEdit {
  changes: Change[]
  block: boolean
}

// Edits that show where the person is going. Not undo (the prediction would
// often be to do it again) nor changes from outside the editor.
const TRIGGERS = /^(input(\.type(\..+)?|\.paste|\.complete)?|delete(\..+)?|move(\..+)?)$/

/** Whether an edit that just happened should ask for a prediction: made by hand, with one plain cursor. */
export function shouldPredict(ranges: readonly { from: number; to: number }[], userEvent: string | undefined): boolean {
  return ranges.length === 1 && ranges[0].from === ranges[0].to && TRIGGERS.test(userEvent ?? '')
}

/** The window around the cursor at pos; null where the line alone is too long (minified code, data). */
export function predictionWindow(doc: Text, pos: number): PredictionWindow | null {
  const cost = (n: number) => Math.max(1, Math.ceil(doc.line(n).length / CHARS_PER_TOKEN))
  const at = doc.lineAt(pos).number
  if (cost(at) > WINDOW_TOKENS) return null
  const lines = grow(at, at, WINDOW_TOKENS - cost(at), doc.lines, cost)
  const around = grow(lines.first, lines.last, AROUND_TOKENS, doc.lines, cost)
  const from = doc.line(lines.first).from
  const to = doc.line(lines.last).to
  return {
    from,
    to,
    before: doc.sliceString(doc.line(around.first).from, from),
    head: doc.sliceString(from, pos),
    tail: doc.sliceString(pos, to),
    after: doc.sliceString(to, doc.line(around.last).to),
  }
}

/** Adds lines above and below in turn while they fit into budget. */
function grow(first: number, last: number, budget: number, lines: number, cost: (n: number) => number): { first: number; last: number } {
  let up = true
  let down = true
  while (up || down) {
    if (up) {
      up = first > 1 && cost(first - 1) <= budget
      if (up) budget -= cost(--first)
    }
    if (down) {
      down = last < lines && cost(last + 1) <= budget
      if (down) budget -= cost(++last)
    }
  }
  return { first, last }
}

/**
 * The edits that turn the window into the model's answer, in document order;
 * [] when the answer changes nothing or makes no sense. previous is the file
 * before the person's latest edit: undoing that edit is never the next one.
 */
export function predictedEdits(doc: Text, w: PredictionWindow, answer: string, previous: Text | null): NextEdit[] {
  const a = doc.sliceString(w.from, w.to).split('\n')
  const b = answer.split('\n')
  const changes = diffLines(a, b).filter((c) => !blank(a, b, c))
  // The model running on past the window repeats the lines that follow it.
  const last = changes[changes.length - 1]
  if (last && last.toA === a.length && last.fromA === last.toA && repeats(b.slice(last.fromB, last.toB), w.after)) changes.pop()
  if (!changes.length || !b.some((l) => l.trim()) || CONTROL.test(answer)) return []
  const edits = changes.map((c) => toEdit(doc, w.from, a, b, c))
  // Replacing or deleting most of several lines is the model losing track, not a next edit.
  const gone = edits.flatMap((e) => e.changes).reduce((n, c) => n + c.to - c.from, 0)
  if (a.length > 3 && gone * 2 > w.to - w.from) return []
  const undoes = (list: NextEdit[]) => previous !== null && apply(doc, list).eq(previous)
  if (undoes(edits)) return []
  return edits.filter((e) => !undoes([e]))
}

/** Only blank lines or spaces at line ends differ. */
function blank(a: string[], b: string[], c: LineChange): boolean {
  const text = (lines: string[]) => lines.map((l) => l.trimEnd()).filter(Boolean).join('\n')
  return text(a.slice(c.fromA, c.toA)) === text(b.slice(c.fromB, c.toB))
}

function repeats(added: string[], after: string): boolean {
  const text = added.map((l) => l.trim()).filter(Boolean)
  const next = after.split('\n').map((l) => l.trim()).filter(Boolean)
  return text.every((l, i) => l === next[i])
}

function toEdit(doc: Text, base: number, a: string[], b: string[], c: LineChange): NextEdit {
  const firstLine = doc.lineAt(base).number
  const old = a.slice(c.fromA, c.toA)
  const now = b.slice(c.fromB, c.toB)
  const line = (i: number) => doc.line(firstLine + i)
  if (!old.length) {
    // New lines hang on the line above, so they show under it.
    return c.fromA > 0
      ? { block: false, changes: [insertAt(line(c.fromA - 1).to, '\n' + now.join('\n'))] }
      : { block: false, changes: [insertAt(line(0).from, now.join('\n') + '\n')] }
  }
  const from = line(c.fromA).from
  const to = line(c.toA - 1).to
  if (!now.length) {
    // With the line break before or after them, so no blank line stays.
    const gone = c.toA < a.length ? { from, to: to + 1 } : { from: Math.max(base, from - 1), to }
    return { block: false, changes: [{ ...gone, insert: '' }] }
  }
  if (old.length === now.length) {
    const changes = old.flatMap((text, i) => {
      const at = line(c.fromA + i).from
      return wordChanges(text, now[i]).map((m) => ({ from: at + m.from, to: at + m.to, insert: m.insert }))
    })
    return { block: false, changes }
  }
  const text = old.join('\n')
  const m = minimalChange(text, now.join('\n'))
  if (m && (m.from === m.to || !m.insert)) return { block: false, changes: [{ from: from + m.from, to: from + m.to, insert: m.insert }] }
  return { block: true, changes: [{ from, to, insert: now.join('\n') }] }
}

const insertAt = (pos: number, insert: string): Change => ({ from: pos, to: pos, insert })

const WORD = /[\p{L}\p{N}_$]/u

/**
 * The change of one line: widened to whole words where a word is replaced
 * ("userName", not "am"), and split into what is put around it where the old
 * text stays ("x" → "abs(x)").
 */
export function wordChanges(a: string, b: string): Change[] {
  const m = minimalChange(a, b)
  if (!m) return []
  if (m.from === m.to || !m.insert) return [m]
  let { from, to } = m
  while (from > 0 && WORD.test(a[from - 1]) && WORD.test(a[from])) from--
  while (to < a.length && WORD.test(a[to]) && WORD.test(a[to - 1])) to++
  const insert = a.slice(from, m.from) + m.insert + a.slice(m.to, to)
  const kept = insert.indexOf(a.slice(from, to))
  if (kept <= 0) return [{ from, to, insert }]
  return [insertAt(from, insert.slice(0, kept)), insertAt(to, insert.slice(kept + to - from))].filter((c) => c.insert)
}

function apply(doc: Text, edits: NextEdit[]): Text {
  // From the end, so earlier positions stay valid.
  return edits.flatMap((e) => e.changes).reduceRight((d, c) => d.replace(c.from, c.to, Text.of(c.insert.split('\n'))), doc)
}

/** The edit nearest to the cursor (the one below it wins a tie): what Tab goes to next. */
export function nearestEdit(doc: Text, edits: readonly NextEdit[], pos: number): number {
  let best = -1
  let bestDistance = Infinity
  edits.forEach((e, i) => {
    const d = distance(doc, e, pos)
    if (d <= bestDistance) {
      best = i
      bestDistance = d
    }
  })
  return best
}

/** Lines between the cursor and the edit; 0 on one of its lines. */
export function distance(doc: Text, e: NextEdit, pos: number): number {
  const at = doc.lineAt(pos).number
  const first = doc.lineAt(e.changes[0].from).number
  const last = doc.lineAt(e.changes[e.changes.length - 1].to).number
  return Math.max(0, first - at, at - last)
}

/** The edit after the person typed text at pos: typing what it inserts there keeps the rest, anything else ends it (null). */
export function advanceEdit(e: NextEdit, pos: number, text: string): NextEdit | null {
  const [c] = e.changes
  if (e.changes.length !== 1 || c.from !== c.to || c.from !== pos || !text || !c.insert.startsWith(text)) return null
  const rest = c.insert.slice(text.length)
  return rest ? { block: false, changes: [insertAt(pos + text.length, rest)] } : null
}
