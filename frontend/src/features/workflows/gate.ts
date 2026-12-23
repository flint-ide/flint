// What you are approving (Go: gate.go, API.GateSummary): the words of the summary shown next to Approve while a
// run waits at a gate. Information only: nothing here decides, enables or takes an approval. `flint run show` says the
// same in its "At this gate:" block (cli_gate.go).

import type { GateCheckInfo, GateEvidenceInfo } from './evidence'
import { costLabel, type CostTotals } from './workflows'

export interface GateStepInfo {
  index: number
  step: string
  title: string
  count: number
  missed: number
}

export interface GateReviewInfo {
  index: number
  step: string
  title: string
  verdict: string
}

export interface GateOverlapInfo {
  task: string
  title: string
  files: number
}

export interface GateRepoInfo {
  repo: string
  task: string
  note: string
  files: number
  added: number
  deleted: number
  truncated: boolean
  /** Files (of `files`) the user marked reviewed whose content has not changed since. Information only. */
  reviewed: number
  scoped: boolean
  outside: string[]
  outsideCount: number
  overlaps: GateOverlapInfo[]
  overlapCount: number
  overlapNote: string
}

export interface GateSummaryInfo {
  gate: string
  /** The acceptance criteria with their evidence, what is missing first; criteriaCut counts those past the bound. */
  evidence: GateEvidenceInfo[]
  criteriaCut: number
  /** The gate's own checks; checking: Flint is making them now. */
  checks: GateCheckInfo[]
  checking: boolean
  repos: GateRepoInfo[]
  reviews: GateReviewInfo[]
  sentBack: GateStepInfo[]
  continued: GateStepInfo[]
  notRun: GateStepInfo[]
  artifacts: GateStepInfo[]
  cost: { total: CostTotals; estimated: boolean; unpriced: boolean; partial: boolean }
}

/** Where a line leads: the task's changes in the Agent Tasks panel, or a step's detail in the run tab. */
export type GateTarget = { kind: 'changes'; task: string } | { kind: 'step'; index: number }

export interface GateLine {
  key: string
  label: string
  text: string
  /** Worth a look before approving (outside the scope, shared files, a failure continued past). */
  attention: boolean
  target?: GateTarget
}

export const plural = (n: number, noun: string): string => (n === 1 ? `1 ${noun}` : `${n} ${noun}s`)

/** "5 files: a, b, c and 2 more" for the first names of total. */
export function namedList(names: string[], total: number, noun: string): string {
  const more = total - names.length
  return `${plural(total, noun)}: ${names.join(', ')}${more > 0 ? ` and ${more} more` : ''}`
}

/** "12 files, +340 −25", or "no files changed". */
export function changedText(r: Pick<GateRepoInfo, 'files' | 'added' | 'deleted'>): string {
  return r.files === 0 ? 'no files changed' : `${plural(r.files, 'file')}, +${r.added} −${r.deleted}`
}

/** The summary's lines, in the order of `flint run show`; lines with nothing to say are left out. */
export function gateLines(s: GateSummaryInfo): GateLine[] {
  const lines: GateLine[] = []
  for (const r of s.repos) {
    const inRepo = r.repo ? ` in ${r.repo}` : ''
    const changes: GateTarget = { kind: 'changes', task: r.task }
    const key = `repo:${r.repo || r.task}`
    if (r.note) {
      // Unreadable is said, never shown as "no files changed".
      lines.push({ key: `${key}:note`, label: `Changes${inRepo}`, text: r.note, attention: true })
      continue
    }
    lines.push({ key: `${key}:changes`, label: `Changes${inRepo}`, text: changedText(r), attention: false, target: r.files > 0 ? changes : undefined })
    if (r.files > 0) {
      // What the user said they read in the Agent Tasks panel: information for them, never a condition of Approve.
      lines.push({ key: `${key}:reviewed`, label: `Reviewed by you${inRepo}`, text: `${r.reviewed} of ${plural(r.files, 'file')}`, attention: false, target: changes })
    }
    if (r.outsideCount > 0) {
      lines.push({ key: `${key}:outside`, label: `Outside the requested scope${inRepo}`, text: namedList(r.outside, r.outsideCount, 'file'), attention: true, target: changes })
    }
    if (r.truncated && r.scoped) {
      lines.push({ key: `${key}:truncated`, label: `Scope${inRepo}`, text: 'only the first files were checked; open the changes for the rest', attention: false, target: changes })
    }
    if (r.overlapCount > 0) {
      const names = r.overlaps.map((o) => `${o.title} (${plural(o.files, 'file')})`)
      lines.push({ key: `${key}:overlaps`, label: `Also changed by other tasks${inRepo}`, text: namedList(names, r.overlapCount, 'task'), attention: true, target: changes })
    }
    if (r.overlapNote) {
      lines.push({ key: `${key}:overlapNote`, label: `Other tasks${inRepo}`, text: `could not be compared: ${r.overlapNote}`, attention: false })
    }
  }
  const step = (index: number): GateTarget => ({ kind: 'step', index })
  for (const v of s.reviews) {
    lines.push({ key: `review:${v.step}`, label: v.title, text: v.verdict === 'pass' ? 'review passed' : 'review failed', attention: v.verdict !== 'pass', target: step(v.index) })
  }
  for (const b of s.sentBack) {
    lines.push({ key: `sentBack:${b.step}`, label: 'Sent back', text: `${b.title}: ${plural(b.count, 'time')}`, attention: false, target: step(b.index) })
  }
  for (const c of s.continued) {
    lines.push({ key: `continued:${c.step}`, label: 'Continued past a failure', text: c.title, attention: true, target: step(c.index) })
  }
  for (const n of s.notRun) {
    lines.push({ key: `notRun:${n.step}`, label: 'Not run', text: `${n.title} (its condition did not hold)`, attention: false, target: step(n.index) })
  }
  for (const a of s.artifacts) {
    const text = `${a.title}: ${a.count}${a.missed > 0 ? ` (${a.missed} not kept)` : ''}`
    lines.push({ key: `artifacts:${a.step}`, label: 'Files kept', text, attention: false, target: step(a.index) })
  }
  const cost = costLabel(s.cost.total, s.cost.estimated)
  if (cost) lines.push({ key: 'cost', label: 'Cost so far', text: s.cost.partial ? `${cost} (partial)` : cost, attention: false })
  return lines
}

/** The button of a line that leads somewhere. */
export function gateTargetLabel(t: GateTarget): string {
  return t.kind === 'changes' ? 'Show changes' : 'Show step'
}
