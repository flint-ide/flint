import { useState, type ReactNode, type Ref } from 'react'
import { Button } from '@flint-ide/ui'
import { CircleX, FileText, Files, Hand, ListChecks, Repeat, SquareTerminal } from '@flint-ide/ui/icons'
import { KindLabel, KindTile, LookBadge, ReworkNote } from './StepParts'
import type { StepLook } from './stepLook'
import { ArtifactImage } from './ArtifactImage'
import { FactLine } from '../../components/agent/FactLine'
import { STUCK_HINT } from '../../lib/stuck'
import {
  artifactRows,
  attemptsText,
  conditionLabel,
  costLabel,
  modelKey,
  modelLabel,
  noTextNote,
  onFailHint,
  outputLabel,
  outputNote,
  outputRows,
  questionButtons,
  sizeText,
  stepReposLabel,
  stepWho,
  type ArtifactShown,
  type OutputContent,
  type QuestionInfo,
  type StepCostInfo,
  type StepInfo,
} from './workflows'

/** What the run tab can do with a file a step left; omitted in the diagram of a definition. */
export interface FileActions {
  /** The kept copy, or a note why there is none. */
  read: (path: string) => Promise<ArtifactShown>
  /** Opens the file as it is now in the run's worktree. */
  open: (path: string) => void
}

/** What the run tab can do with a script step's kept output; omitted in the diagram of a definition. */
export interface OutputActions {
  /** The whole output of an attempt (0: the latest kept), or a note why it cannot be shown. */
  read: (attempt: number) => Promise<{ content: OutputContent | null; note: string }>
}

interface Props {
  ref?: Ref<HTMLElement>
  step: StepInfo
  index: number
  steps: readonly StepInfo[]
  defaultAgent: string
  /** The step's state in a run; omitted in the diagram of a definition. */
  look?: StepLook
  /** Buttons at the end of the head (Open chat, Open run tab). */
  actions?: ReactNode
  files?: FileActions
  /** Answers the question the step's chat waits on (the run tab); omitted, the question shows without buttons. */
  onAnswer?: (q: QuestionInfo, option: { id: string; name: string }) => void | Promise<void>
  output?: OutputActions
  /** In a run: what the step cost. In Run Workflow…: the model it would run on. */
  cost?: StepCostInfo
  modelNote?: string
  modelTitle?: string
}

/**
 * The step picked in the line, as a panel: its tile, title, kind and who takes it, its state; then what it is
 * told (prose) next to what it said or printed last (monospace). The diagram view and the run tab share it.
 */
export function StepDetail({ ref, step, index, steps, defaultAgent, look, actions, files, output, onAnswer, cost, modelNote, modelTitle }: Props) {
  const fail = onFailHint(step, steps)
  const cond = conditionLabel(step)
  const attempts = attemptsText(step)
  const said = outputLabel(step)
  const model = modelNote ?? (cost || step.modelUsed ? modelLabel(step) : modelKey(step))
  const spent = cost ? costLabel(cost.totals, cost.estimated) : ''
  const who = step.kind === 'script' && step.command ? step.command : stepWho(step, defaultAgent)
  return (
    <section ref={ref} className="wf-detail" aria-label={`Step ${index + 1}: ${step.title}`} data-status={look?.status ?? 'none'}>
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
            {stepReposLabel(step) && <span title="The repositories this step works in">{stepReposLabel(step)}</span>}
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
      {step.stuck && <FactLine icon={Repeat} hint={STUCK_HINT}>The agent {step.stuck}</FactLine>}
      <div className="wf-detail-grid">
        {step.question && <QuestionPane question={step.question} onAnswer={onAnswer} />}
        <div className="wf-pane">
          <div className="wf-pane-head">
            <FileText aria-hidden />
            Instructions
          </div>
          {step.text ? <p className="wf-prose">{step.text}</p> : <p className="wf-prose muted">{noTextNote(step.kind)}</p>}
        </div>
        {(step.checks?.length ?? 0) > 0 && (
          <div className="wf-pane">
            <div className="wf-pane-head">
              <ListChecks aria-hidden />
              Flint checks here
            </div>
            <ul className="wf-files">
              {step.checks!.map((c) => (
                <li key={c} className="wf-file fui-mono">{c}</li>
              ))}
            </ul>
            {step.server && <p className="wf-prose muted">Asked of the run configuration “{step.server}”, which Flint starts for it.</p>}
          </div>
        )}
        {step.failures && (
          <div className="wf-pane">
            <div className="wf-pane-head">
              <CircleX aria-hidden />
              Failures
            </div>
            <pre className="wf-output fui-mono" aria-label="Failures Flint found in the output">{step.failures}</pre>
          </div>
        )}
        {said && <OutputPane key={`${step.id}:${step.attempts}`} step={step} label={said} output={output} />}
        {(step.artifacts?.length ?? 0) > 0 && <FilesPane key={step.id} step={step} files={files} />}
      </div>
    </section>
  )
}

/**
 * The permission question the step's chat waits on: the tool call and its input as plain text (never rendered),
 * and its options as buttons, which answer it through the chat.
 */
function QuestionPane({ question, onAnswer }: { question: QuestionInfo; onAnswer?: Props['onAnswer'] }) {
  const [busy, setBusy] = useState(false)
  const answer = async (option: { id: string; name: string }) => {
    if (!onAnswer || busy) return
    setBusy(true)
    try {
      await onAnswer(question, option)
    } finally {
      setBusy(false)
    }
  }
  return (
    <div className="wf-pane" role="group" aria-label="Waiting for your answer">
      <div className="wf-pane-head">
        <Hand aria-hidden />
        Waiting for your answer
      </div>
      <p className="wf-prose">{question.title}</p>
      {question.input && <pre className="wf-output fui-mono">{question.input}</pre>}
      {onAnswer && (
        <div className="wf-detail-actions">
          {questionButtons(question).map((o) => (
            <Button key={o.id} variant={o.primary ? 'primary' : 'plain'} size="sm" disabled={busy} onClick={() => void answer(o)}>
              {o.name}
            </Button>
          ))}
        </div>
      )}
    </div>
  )
}

/**
 * What a step said or printed last; for a script step whose whole output is kept, Full output shows it (plain text,
 * never rendered) with a choice of attempt, and Back to the end returns.
 */
function OutputPane({ step, label, output }: { step: StepInfo; label: string; output?: OutputActions }) {
  const rows = output ? outputRows(step) : []
  const [full, setFull] = useState<{ content: OutputContent | null; note: string } | null>(null)
  const show = async (attempt: number) => {
    if (output) setFull(await output.read(attempt))
  }
  return (
    <div className="wf-pane">
      <div className="wf-pane-head">
        <SquareTerminal aria-hidden />
        {full ? 'Full output' : label}
        {rows.length > 0 && (
          <span className="wf-pane-tools">
            {full && rows.length > 1 && (
              <select
                aria-label="Attempt"
                value={full.content?.attempt ?? rows[0].attempt}
                onChange={(e) => void show(Number(e.target.value))}
              >
                {rows.map((o) => (
                  <option key={o.attempt} value={o.attempt}>
                    Attempt {o.attempt}
                  </option>
                ))}
              </select>
            )}
            <Button variant="plain" size="sm" aria-pressed={!!full} onClick={() => (full ? setFull(null) : void show(0))}>
              {full ? 'Back to the end' : 'Full output'}
            </Button>
          </span>
        )}
      </div>
      {full ? (
        <>
          <p className="wf-prose muted">{full.content ? outputNote(full.content) : full.note}</p>
          {full.content && <pre className="wf-output wf-output-full fui-mono" aria-label={`The whole output of attempt ${full.content.attempt}`}>{full.content.text}</pre>}
        </>
      ) : (
        <pre className="wf-output fui-mono">{step.output}</pre>
      )}
    </div>
  )
}

/**
 * The files a step must leave: each path and, after the step, its size, Show (the copy Flint keeps: an image, else
 * plain text, never rendered) and Open in worktree.
 */
function FilesPane({ step, files }: { step: StepInfo; files?: FileActions }) {
  const [shown, setShown] = useState<(ArtifactShown & { path: string }) | null>(null)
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
      {shown?.image && <ArtifactImage path={shown.path} url={shown.image} />}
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

