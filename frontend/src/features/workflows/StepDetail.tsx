import { useState, type ReactNode } from 'react'
import { Button } from '@flint-ide/ui'
import { FileText, Files, SquareTerminal } from '@flint-ide/ui/icons'
import { KindLabel, KindTile, LookBadge, ReworkNote } from './StepParts'
import type { StepLook } from './stepLook'
import { artifactRows, attemptsText, conditionLabel, costLabel, modelKey, modelLabel, noTextNote, onFailHint, outputLabel, sizeText, stepWho, type StepCostInfo, type StepInfo } from './workflows'

/** What the run tab can do with a file a step left; omitted in the diagram of a definition. */
export interface FileActions {
  /** The kept copy as plain text, or a note why there is none. */
  read: (path: string) => Promise<{ text: string; note: string }>
  /** Opens the file as it is now in the run's worktree. */
  open: (path: string) => void
}

interface Props {
  step: StepInfo
  index: number
  steps: readonly StepInfo[]
  defaultAgent: string
  /** The step's state in a run; omitted in the diagram of a definition. */
  look?: StepLook
  /** Buttons at the end of the head (Open chat, Open run tab). */
  actions?: ReactNode
  files?: FileActions
  /** In a run: what the step cost. In Run Workflow…: the model it would run on. */
  cost?: StepCostInfo
  modelNote?: string
  modelTitle?: string
}

/**
 * The step picked in the line, as a panel: its tile, title, kind and who takes it, its state; then what it is
 * told (prose) next to what it said or printed last (monospace). The diagram view and the run tab share it.
 */
export function StepDetail({ step, index, steps, defaultAgent, look, actions, files, cost, modelNote, modelTitle }: Props) {
  const fail = onFailHint(step, steps)
  const cond = conditionLabel(step)
  const attempts = attemptsText(step)
  const said = outputLabel(step)
  const model = modelNote ?? (cost || step.modelUsed ? modelLabel(step) : modelKey(step))
  const spent = cost ? costLabel(cost.totals, cost.estimated) : ''
  const who = step.kind === 'script' && step.command ? step.command : stepWho(step, defaultAgent)
  return (
    <section className="wf-detail" aria-label={`Step ${index + 1}: ${step.title}`} data-status={look?.status ?? 'none'}>
      <header className="wf-detail-head">
        <KindTile kind={step.kind} size={36} />
        <div className="wf-detail-names">
          <h3 className="wf-detail-title">
            <span className="wf-detail-no">Step {index + 1}</span>
            <span>{step.title}</span>
          </h3>
          <div className="wf-detail-sub">
            <KindLabel kind={step.kind} />
            <span className={step.kind === 'script' && step.command ? 'fui-mono' : undefined}>{who}</span>
            {step.takenBy && step.agent && <span title="This agent reached its usage limit">instead of {step.agent}</span>}
            {attempts && <span>{attempts}</span>}
            {model && <span title={modelTitle ?? 'The model this step runs on'}>{model}</span>}
            {spent && <span title={costTitle(cost)}>{spent}</span>}
            {cond && <span title="The step runs only when this holds">{cond.charAt(0).toUpperCase() + cond.slice(1)}</span>}
            {step.parallel && <span title="These steps run at the same time">At the same time: {step.parallel}</span>}
            <ReworkNote text={fail} />
          </div>
        </div>
        {look && <LookBadge look={look} />}
        {actions && <div className="wf-detail-actions">{actions}</div>}
      </header>
      <div className="wf-detail-grid">
        <div className="wf-pane">
          <div className="wf-pane-head">
            <FileText aria-hidden />
            Instructions
          </div>
          {step.text ? <p className="wf-prose">{step.text}</p> : <p className="wf-prose muted">{noTextNote(step.kind)}</p>}
        </div>
        {said && (
          <div className="wf-pane">
            <div className="wf-pane-head">
              <SquareTerminal aria-hidden />
              {said}
            </div>
            <pre className="wf-output fui-mono">{step.output}</pre>
          </div>
        )}
        {(step.artifacts?.length ?? 0) > 0 && <FilesPane key={step.id} step={step} files={files} />}
      </div>
    </section>
  )
}

/**
 * The files a step must leave: each path and, after the step, its size, Show (the copy Flint keeps, as plain text:
 * never rendered) and Open in worktree.
 */
function FilesPane({ step, files }: { step: StepInfo; files?: FileActions }) {
  const [shown, setShown] = useState<{ path: string; text: string; note: string } | null>(null)
  const show = async (path: string) => {
    if (!files) return
    if (shown?.path === path) return setShown(null)
    setShown({ path, ...(await files.read(path)) })
  }
  return (
    <div className="wf-pane">
      <div className="wf-pane-head">
        <Files aria-hidden />
        Files it must leave
      </div>
      <ul className="wf-files">
        {artifactRows(step).map(({ path, left }) => (
          <li key={path} className="wf-file">
            <span className="fui-mono truncate" title={path}>{path}</span>
            {left && <span className="muted">{sizeText(left.size)}</span>}
            {left && !left.kept && <span className="muted">{left.note}</span>}
            {files && left?.kept && (
              <Button variant="plain" size="sm" aria-pressed={shown?.path === path} onClick={() => void show(path)}>
                {shown?.path === path ? 'Hide' : 'Show'}
              </Button>
            )}
            {files && (
              <Button variant="plain" size="sm" onClick={() => files.open(path)}>
                Open in worktree
              </Button>
            )}
          </li>
        ))}
      </ul>
      {shown && (shown.note ? <p className="wf-prose muted">{shown.note}</p> : null)}
      {shown && shown.text && <pre className="wf-output fui-mono" aria-label={`The copy of ${shown.path}`}>{shown.text}</pre>}
    </div>
  )
}

/** The details behind a step's cost: its chats, turns, and token kinds. */
function costTitle(cost?: StepCostInfo): string {
  if (!cost) return ''
  const t = cost.totals
  const lines = [`${cost.chats} chat${cost.chats === 1 ? '' : 's'}, ${t.turns} turn${t.turns === 1 ? '' : 's'}`, `Input: ${t.inputTokens.toLocaleString()} tokens (incl. cache)`, `Output: ${t.outputTokens.toLocaleString()} tokens`]
  if (cost.models.length > 0) lines.push(`Models: ${cost.models.join(', ')}`)
  return lines.join('\n')
}

