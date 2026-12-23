import { Button } from '@flint-ide/ui'
import { Check, Clock, MessageSquare, X, type LucideIcon } from '@flint-ide/ui/icons'
import { EVIDENCE_NOTE, EVIDENCE_STATES, evidenceCounts, evidenceState, evidenceTargets, type EvidenceState, type GateEvidenceInfo } from './evidence'
import { gateTargetLabel, type GateTarget } from './gate'
import { StateBadge } from './StepParts'

const ICONS: Record<EvidenceState, LucideIcon> = { missing: X, stale: Clock, claimed: MessageSquare, checked: Check }

/** The acceptance criteria, each with its evidence and the way to it, what is missing first (Go sorts them). */
export function GateEvidence({ rows, cut, onOpen }: { rows: GateEvidenceInfo[]; cut: number; onOpen: (t: GateTarget) => void }) {
  return (
    <section className="wf-evidence" aria-label="Acceptance criteria">
      <div className="wf-evidence-head">
        Acceptance criteria <span className="muted">{evidenceCounts(rows)}</span>
      </div>
      <ul className="wf-evidence-rows">
        {rows.map((r) => {
          const state = evidenceState(r.state)
          return (
            <li key={r.criterion}>
              <span className="wf-evidence-state">
                <StateBadge tone={EVIDENCE_STATES[state].tone} icon={ICONS[state]}>{EVIDENCE_STATES[state].label}</StateBadge>
              </span>
              <div className="wf-evidence-body">
                <div className="wf-evidence-text">{r.text}</div>
                {r.claim && <div className="wf-evidence-why">{r.by} says: “{r.claim}”</div>}
                <div className="wf-evidence-why">{r.detail}</div>
              </div>
              <span className="wf-evidence-go">
                {evidenceTargets(r).map((t) => (
                  <Button key={t.kind} variant="plain" size="sm" onClick={() => onOpen(t)}>{gateTargetLabel(t)}</Button>
                ))}
              </span>
            </li>
          )
        })}
      </ul>
      {cut > 0 && <p className="wf-evidence-note">{cut} more are not listed: a run follows at most {rows.length} criteria.</p>}
      {rows.some((r) => evidenceState(r.state) === 'checked') && <p className="wf-evidence-note">{EVIDENCE_NOTE}</p>}
    </section>
  )
}
