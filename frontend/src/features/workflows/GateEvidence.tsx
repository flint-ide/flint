import { useState } from 'react'
import { Button } from '@flint-ide/ui'
import { Check, Clock, MessageSquare, X, type LucideIcon } from '@flint-ide/ui/icons'
import { EvidenceImage } from './ArtifactImage'
import { checkAgainLabel, EVIDENCE_NOTE, EVIDENCE_STATES, evidenceCounts, evidenceState, evidenceTargets, otherChecks, type EvidenceState, type GateEvidenceInfo } from './evidence'
import { gateTargetLabel, type GateSummaryInfo, type GateTarget } from './gate'
import { TestFact } from '../../components/tasks/TestFact'
import { TEST_CHECK_TITLE } from '../../lib/testCheck'
import { StateBadge } from './StepParts'

const ICONS: Record<EvidenceState, LucideIcon> = { missing: X, stale: Clock, claimed: MessageSquare, checked: Check }

interface Props {
  runId: string
  summary: GateSummaryInfo
  onOpen: (t: GateTarget) => void
  /** Makes the gate's checks again. */
  onCheck: () => void
  /** Checks whether the test of a criterion fails without the change; stops that. */
  onCheckTest: (criterion: number) => void
  onStopTest: () => void
  onAskAboutTest: (row: GateEvidenceInfo) => void
}

/**
 * The acceptance criteria, each with its evidence and the way to it, what is missing first (Go sorts them), then the
 * gate's checks no criterion names.
 */
export function GateEvidence({ runId, summary, onOpen, onCheck, onCheckTest, onStopTest, onAskAboutTest }: Props) {
  const { evidence: rows, criteriaCut: cut, checks, checking } = summary
  const others = otherChecks(checks, rows)
  const testing = rows.some((r) => r.testing)
  const again = checks.length > 0 && (
    <Button variant="plain" size="sm" className="wf-evidence-again" disabled={checking} onClick={onCheck}>
      {checkAgainLabel(checks, checking)}
    </Button>
  )
  return (
    <>
      {rows.length > 0 && (
        <section className="wf-evidence" aria-label="Acceptance criteria">
          <div className="wf-evidence-head">
            Acceptance criteria <span className="muted">{evidenceCounts(rows)}</span>
            {others.length === 0 && again}
          </div>
          <ul className="wf-evidence-rows">
            {rows.map((r) => (
              <Row key={r.criterion} state={r.state} title={r.text} said={r.claim && `${r.by} says: “${r.claim}”`} detail={r.detail} answer={r.answer} image={r.image && <EvidenceImage key={r.path} runId={runId} step={r.step} path={r.path} />}
                fact={r.testCheck && !r.testing && <TestFact check={r.testCheck} onAsk={() => onAskAboutTest(r)} />}>
                {r.testing && <Button variant="plain" size="sm" onClick={onStopTest} title="Flint is running this test with and without the change. Click to stop.">Checking… Stop</Button>}
                {r.test && !r.testing && <Button variant="plain" size="sm" disabled={testing} onClick={() => onCheckTest(r.criterion)} title={TEST_CHECK_TITLE}>Check test</Button>}
                {evidenceTargets(r).map((t) => (
                  <Button key={t.kind} variant="plain" size="sm" onClick={() => onOpen(t)}>{gateTargetLabel(t)}</Button>
                ))}
              </Row>
            ))}
          </ul>
          {cut > 0 && <p className="wf-evidence-note">{cut} more are not listed: a run follows at most {rows.length} criteria.</p>}
          {rows.some((r) => evidenceState(r.state) === 'checked') && <p className="wf-evidence-note">{EVIDENCE_NOTE}</p>}
        </section>
      )}
      {others.length > 0 && (
        <section className="wf-evidence" aria-label="Checks">
          <div className="wf-evidence-head">
            Checks <span className="muted">{evidenceCounts(others)}</span>
            {again}
          </div>
          <ul className="wf-evidence-rows">
            {others.map((c) => (
              <Row key={c.id} state={c.state} title={c.title} said={`${c.file} ${c.expects}`} detail={c.detail} answer={c.answer} />
            ))}
          </ul>
        </section>
      )}
    </>
  )
}

/** One criterion or check: its state, what it is, why, and the answer Flint got (plain text, never rendered) on a click. */
function Row({ state: stored, title, said, detail, answer, image, fact, children }: { state: string; title: string; said: string; detail: string; answer: string; image?: React.ReactNode; fact?: React.ReactNode; children?: React.ReactNode }) {
  const [open, setOpen] = useState(false)
  const state = evidenceState(stored)
  return (
    <li>
      <span className="wf-evidence-state">
        <StateBadge tone={EVIDENCE_STATES[state].tone} icon={ICONS[state]}>{EVIDENCE_STATES[state].label}</StateBadge>
      </span>
      <div className="wf-evidence-body">
        <div className="wf-evidence-text">{title}</div>
        {said && <div className="wf-evidence-why">{said}</div>}
        <div className="wf-evidence-why">{detail}</div>
        {fact}
        {image}
      </div>
      <span className="wf-evidence-go">
        {answer && (
          <Button variant="plain" size="sm" aria-expanded={open} onClick={() => setOpen(!open)}>
            {open ? 'Hide answer' : 'Show answer'}
          </Button>
        )}
        {children}
      </span>
      {open && answer && <pre className="wf-output wf-evidence-answer fui-mono" aria-label="The start of the answer">{answer}</pre>}
    </li>
  )
}
