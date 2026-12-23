// The acceptance criteria of a run at a gate with their evidence (Go: evidence.go, docs/design/evidence.md). Go decides
// each row's state and says why; this file only words and leads. `flint run show` prints the same list.

import type { GateTarget } from './gate'
import type { Tone } from './workflows'

/** In the order the rows come: what needs the person first. */
export type EvidenceState = 'missing' | 'stale' | 'claimed' | 'checked'

export interface GateEvidenceInfo {
  criterion: number
  text: string
  state: string
  /** Why the row has its state, in Flint's words. */
  detail: string
  /** What the agent said, in its words ('' when it named a step or a file), and the step that said it. */
  claim: string
  by: string
  /** The step the evidence is in (-1: none), and the task whose changes to read instead. */
  index: number
  task: string
}

export const EVIDENCE_STATES: Record<EvidenceState, { label: string; tone: Tone }> = {
  missing: { label: 'Missing', tone: 'red' },
  stale: { label: 'Out of date', tone: 'yellow' },
  claimed: { label: 'Claimed by the agent', tone: 'grey' },
  checked: { label: 'Checked by Flint', tone: 'green' },
}

/** The state of a row; one this page does not know reads as missing, never as better than it is. */
export const evidenceState = (state: string): EvidenceState => (Object.hasOwn(EVIDENCE_STATES, state) ? (state as EvidenceState) : 'missing')

/** What Flint cannot check, said under a list that has a checked row. */
export const EVIDENCE_NOTE = 'Flint checks that a step passed on this code, not that the step shows the criterion.'

/** "2 missing, 1 checked by Flint", in the order of the rows. */
export function evidenceCounts(rows: Pick<GateEvidenceInfo, 'state'>[]): string {
  return (Object.keys(EVIDENCE_STATES) as EvidenceState[])
    .map((s) => ({ n: rows.filter((r) => evidenceState(r.state) === s).length, label: EVIDENCE_STATES[s].label.replace(/^./, (c) => c.toLowerCase()) }))
    .filter((c) => c.n > 0)
    .map((c) => `${c.n} ${c.label}`)
    .join(', ')
}

/** Where a row leads: to its evidence, and to the changes unless Flint checked it. */
export function evidenceTargets(row: GateEvidenceInfo): GateTarget[] {
  const targets: GateTarget[] = []
  if (row.index >= 0) targets.push({ kind: 'step', index: row.index })
  if (evidenceState(row.state) !== 'checked') targets.push({ kind: 'changes', task: row.task })
  return targets
}
