import { useEffect, useState } from 'react'
import { Button } from '@flint-ide/ui'
import { GateEvidence } from './GateEvidence'
import { gateLines, gateTargetLabel, type GateSummaryInfo, type GateTarget } from './gate'
import { askAboutTest, checkGate, checkNamedTest, followGateSummary, showTaskChanges, stopNamedTest } from './store'
import type { RunInfo } from './workflows'

/**
 * What you are approving: the acceptance criteria with their evidence, the run's changes and what its steps did, under the Approve button while the run waits at
 * a gate. Information only: it never enables, disables or takes the approval (that stays the header's Approve).
 */
export function GateSummary({ run, active, onStep }: { run: RunInfo; active: boolean; onStep: (index: number) => void }) {
  const [summary, setSummary] = useState<GateSummaryInfo | null>(null)
  const [error, setError] = useState('')
  // git runs in the worktrees: read while the tab is shown, again when the run or the tasks change.
  useEffect(() => {
    if (!active) return
    return followGateSummary(run.id, (s, e) => {
      setSummary(s)
      setError(e)
    })
  }, [active, run.id])
  const open = (t: GateTarget) => (t.kind === 'changes' ? void showTaskChanges({ task: t.task }) : onStep(t.index))
  return (
    <section className="wf-card wf-gate" aria-label="What you are approving">
      <div className="wf-pane-head">What you are approving</div>
      {error && <p className="wf-prose muted">This summary could not be read: {error}</p>}
      {!error && !summary && <p className="wf-prose muted">Reading the changes…</p>}
      {summary && <GateEvidence runId={run.id} summary={summary} onOpen={open} onCheck={() => void checkGate(run.id)}
        onCheckTest={(n) => void checkNamedTest(run.id, n)} onStopTest={() => void stopNamedTest(run.id)} onAskAboutTest={(r) => void askAboutTest({ task: r.task }, r.testCheck!)} />}
      {summary && (
        <ul className="wf-gate-lines">
          {gateLines(summary).map((l) => (
            <li key={l.key} data-attention={l.attention || undefined}>
              <span className="wf-gate-label">{l.label}</span>
              <span className="wf-gate-text">{l.text}</span>
              {l.target && (
                <Button variant="plain" size="sm" className="wf-gate-go" onClick={() => open(l.target!)}>
                  {gateTargetLabel(l.target)}
                </Button>
              )}
            </li>
          ))}
        </ul>
      )}
    </section>
  )
}
