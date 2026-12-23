// The changed files of an agent task in the order to review them (Go: internal/risk, TaskAPI.ReviewOrder). Go
// decides the order, the section and the reasons; this arranges the rows. Pure, testable with node:test.

/** The risk.File fields used here. */
export interface RiskFile {
  path: string
  group: string
  section: string
  reasons: readonly { kind: string; text: string }[]
  why: string
  tests: { state: string }
  hunks: readonly RiskHunk[]
}

export interface RiskHunk {
  /** 1-based line of the new text; a pure deletion (lines 0) is before it. */
  from: number
  lines: number
  deleted: number
  reasons: readonly { text: string }[]
}

export interface RiskSection<F> {
  title: string
  /** Renames, formatting and generated code: folded at first, with the count. */
  mechanical: boolean
  files: F[]
}

/**
 * Splits files into the sections of `order`. A file it lacks (it changed since) gets a section of its own before the
 * mechanical one: every file is in exactly one section.
 */
export function riskSections<F extends { path: string }>(files: readonly F[], order: readonly RiskFile[]): RiskSection<F>[] {
  const left = new Map(files.map((f) => [f.path, f]))
  const sections: RiskSection<F>[] = []
  for (const r of order) {
    const file = left.get(r.path)
    if (!file) continue
    left.delete(r.path)
    let s = sections.find((x) => x.title === r.section)
    if (!s) sections.push((s = { title: r.section, mechanical: r.group === 'mechanical', files: [] }))
    s.files.push(file)
  }
  if (left.size > 0) {
    const at = sections.findIndex((s) => s.mechanical)
    sections.splice(at < 0 ? sections.length : at, 0, { title: 'Changed just now', mechanical: false, files: [...left.values()] })
  }
  return sections
}

/** files in the order of `order`, those it lacks last. */
export function inRiskOrder<F extends { path: string }>(files: readonly F[], order: readonly RiskFile[]): F[] {
  return riskSections(files, order).flatMap((s) => s.files)
}

export interface RiskNote {
  /** What a person should look at, for a line under the row; '' for a file no rule marks. */
  look: string
  /** The whole sentence, for the tooltip. */
  why: string
}

export function riskNotes(order: readonly RiskFile[]): Map<string, RiskNote> {
  return new Map(order.map((r) => [r.path, { look: r.reasons.map((x) => x.text).join('; '), why: r.why }]))
}

/** "Tests not measured", or how many of the files with code that is true for; '' when all were measured. */
export function unmeasuredLabel(order: readonly RiskFile[]): string {
  const code = order.filter((r) => r.tests.state !== 'none')
  const unknown = code.filter((r) => r.tests.state === 'unknown').length
  if (unknown === 0) return ''
  if (unknown === code.length) return 'Tests not measured'
  return `${unknown} ${unknown === 1 ? 'file' : 'files'} not measured`
}

/** A changed block of a diff, 0-based and half-open (textdiff.Hunk). */
interface DiffHunk {
  fromA: number
  toA: number
  fromB: number
  toB: number
}

export interface Place {
  /** 1-based line of the new text. */
  line: number
  text: string
}

/** The blocks of `path` with a reason to look, in that order; only those the shown diff still has. */
export function placesToLook(order: readonly RiskFile[] | undefined, path: string, shown: readonly DiffHunk[]): Place[] {
  const hunks = order?.find((r) => r.path === path)?.hunks ?? []
  return hunks
    .filter((h) => h.reasons.length > 0 && shown.some((s) => s.fromB + 1 === h.from && s.toB - s.fromB === h.lines && s.toA - s.fromA === h.deleted))
    .map((h) => ({ line: h.from, text: h.reasons.map((r) => r.text).join('; ') }))
}
