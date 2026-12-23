import { Fragment, useEffect, useMemo, useState, type KeyboardEvent } from 'react'
import { attemptLabels, formatChanges, formatTaskUsage, groupRows, groupSummary, preparationNote, stateInfo, taskActions, type TaskView } from '../../lib/agentTasks'
import {
  askAgentAboutFile,
  askAgentAboutTask,
  askAgentAboutTest,
  checkTaskTests,
  createTaskPullRequest,
  followTasks,
  keepTask,
  mergeTask,
  openCompare,
  openNewTask,
  openTask,
  openTaskDiffByPath,
  openTaskFileDiff,
  prepareTask,
  readPullRequestText,
  removeTask,
  revealTask,
  revertTaskFile,
  setByRisk,
  setFileReviewed,
  startQueuedNow,
  stopTaskTests,
  toggleChanges,
  useTasks,
  type PullRequestText,
  type TaskChanges,
} from '../../store/agentTasks'
import { BrowserOpenURL } from '../../wails/runtime'
import type { risk } from '../../wails/models'
import { NewTaskForm } from './NewTaskForm'
import { PullRequestTextDialog } from './PullRequestTextDialog'
import { Icon } from '../ui/Icon'
import { STUCK_HINT, stuckTask } from '../../lib/stuck'
import { useStuck } from '../../store/stuck'
import { fileMarkers, moreFilesText, overlapEntries, overlapNote, type TaskOverlap } from '../../lib/taskOverlap'
import { MarkerBadge, TaskStateBadge } from './badges'
import { TaskCIFix, TaskCIRepair, TaskReviewComments, useTaskCIBadge } from './TaskCI'
import { CompareView } from './CompareView'
import { groupByScope, scopeWording } from '../../lib/taskScope'
import { inRiskOrder, riskNotes, riskSections, unmeasuredLabel } from '../../lib/riskOrder'
import { coverChanges } from '../../store/coverage'
import {
  BadgeProcessing,
  Button,
  Checkbox,
  ContextMenuProvider,
  IconButton,
  ListGroup,
  PanelHeader,
  Popover,
  PopoverContent,
  PopoverTrigger,
  processingState,
  TaskCard,
  TreeRow,
  TreeSection,
  useContextMenu,
  type ContextMenuItems,
} from '@flint-ide/ui'
import { Ellipsis, Plus } from '@flint-ide/ui/icons'
import { TestFact } from './TestFact'
import { hasTests, taskCheckNote, TEST_CHECK_TITLE } from '../../lib/testCheck'
import { fileLabel } from '../../lib/taskFiles'
import { markLabel, reviewLabel, reviewTooltip } from '../../lib/taskReview'
import { basename, folderName } from '../../lib/paths'

type TaskFile = TaskChanges['files'][number]

/** One row per agent task: state, branch, changes and actions; the tasks of a group stand together. */
export function TasksPanel() {
  const { tasks, changes, expanded, busy, error, newTaskOpen, compare } = useTasks()
  useEffect(() => followTasks(), [])

  return (
    <div className="panel tasks-panel">
      <PanelHeader
        title="Agent Tasks"
        actions={
          <IconButton variant="ghost" size="sm" aria-label="New Agent Task" title="New Agent Task…" onClick={openNewTask}>
            <Plus />
          </IconButton>
        }
      />
      <div className="tree scroll">
        {error && <div className="placeholder error">{error}</div>}
        {groupRows(tasks).map((row) => {
          const labels = row.group ? attemptLabels(row.tasks) : {}
          const rows = row.tasks.map((t) => (
            <TaskRow key={t.id} t={t} changes={changes[t.id]} open={!!expanded[t.id]} busy={!!busy[t.id]} label={labels[t.id]} heading={row.joint ? folderName(t.checkout) : undefined} />
          ))
          if (row.joint) {
            const lead = row.tasks[0]
            return (
              <ListGroup
                key={`joint:${row.joint}`}
                stacked
                label={lead.title}
                meta={`one agent · ${row.tasks.length} repositories · ${groupSummary(row.tasks)}`}
                tooltip={`${lead.prompt}\n\nOne agent works in the worktrees of all ${row.tasks.length} tasks; its chat is in the lead's.`}
              >
                {rows}
              </ListGroup>
            )
          }
          if (!row.group) return rows
          return (
            <ListGroup
              key={row.group}
              label={row.tasks[0].title}
              meta={groupSummary(row.tasks)}
              tooltip={row.tasks[0].prompt}
              actions={
                <Button variant="ghost" size="sm" onClick={() => void openCompare(row.group)} title="Compare what each task changed, file by file">
                  Compare
                </Button>
              }
            >
              {rows}
            </ListGroup>
          )
        })}
        {!error && tasks.length === 0 && (
          <div className="placeholder muted">
            No agent tasks. <Button variant="link" size="sm" onClick={openNewTask}>New Agent Task…</Button> gives an agent its own branch and
            worktree, so several can work in parallel.
          </div>
        )}
      </div>
      {newTaskOpen && <NewTaskForm />}
      {compare && <CompareView />}
    </div>
  )
}

interface RowProps {
  t: TaskView
  changes: TaskChanges | undefined
  open: boolean
  busy: boolean
  /** In a group: the agent (and attempt) instead of the shared title. */
  label?: string
  /** In a joint group: the repository's folder, as the tasks of the group share one title. */
  heading?: string
}

function TaskRow({ t, changes, open, busy, label, heading }: RowProps) {
  const overlap = useTasks((s) => s.overlaps[t.id])
  const tasks = useTasks((s) => s.tasks)
  const note = t.stale || t.merged ? null : overlapNote(overlap, (id) => tasks.find((x) => x.id === id)?.title)
  const stuck = useStuck((st) => stuckTask(st.stuck, t.id))
  const s = stateInfo(t.state)
  const a = taskActions(t)
  const ci = useTaskCIBadge(t)
  const status = t.stale ? 'worktree gone' : t.merged ? 'merged' : t.state === 'queued' ? '' : formatChanges(changes)
  const usage = formatTaskUsage(t)
  const preparation = t.stale || t.merged ? null : preparationNote(t)
  const review = t.stale ? '' : reviewLabel(changes, open)
  return (
    <TaskCard
      data-task-id={t.id}
      tooltip={`${t.prompt}\n\n${t.worktree}${t.ports ? `\nPorts ${t.ports} (FLINT_PORT is the first)` : ''}`}
      onOpen={a.diff ? () => toggleChanges(t) : undefined}
      twisty={a.diff ? (open ? 'open' : 'closed') : 'none'}
      status={
        <TaskStateBadge state={t.stale ? 'stale' : s.state} title={t.stale ? 'The worktree folder is gone' : t.error || t.blocked || s.hint}>
          {t.stale ? 'stale' : s.label}
        </TaskStateBadge>
      }
      label={label ?? heading ?? t.title}
      meta={[
        <span className="fui-mono" title={`${t.branch} from ${t.base} · ${t.agent}`}><Icon name="branch" size={12} /> {t.branch}</span>,
        status,
        t.ahead > 0 && !t.merged && <span title={`Commits not in ${t.base}`}>↑{t.ahead}</span>,
        usage && <span title="Tokens (input and output) and cost of the task's chats so far">{usage}</span>,
        review && <span title={reviewTooltip}>{review}</span>,
      ]}
      notes={[
        // The markers sit under the title, not beside it, so the title keeps the row's width.
        (!!t.joint || !!note || !!ci) && {
          text: (
            <span className="task-flags">
              {t.joint && <JointMarker lead={t.lead} />}
              {note && overlap && <OverlapBadge t={t} overlap={overlap} label={note.label} tooltip={note.tooltip} />}
              {ci && (
                <BadgeProcessing size="sm" state={processingState(ci.state)} title={ci.title}>
                  {ci.label ?? 'CI'}
                </BadgeProcessing>
              )}
            </span>
          ),
        },
        !!t.ciRepair && !t.stale && { text: <TaskCIRepair t={t} repair={t.ciRepair} /> },
        t.state === 'failed' && !!t.error && { text: t.error, tone: 'danger' },
        !!stuck && { text: <span title={STUCK_HINT}>{stuck}</span> },
        t.state === 'queued' && !!t.blocked && { text: t.blocked, tone: 'danger' },
        !!preparation && { text: preparation.text, tone: preparation.failed ? 'danger' : undefined },
      ]}
      actions={<TaskActions t={t} open={open} busy={busy} keep={!!label} />}
    >
      {open && changes && <TaskFiles t={t} changes={changes} busy={busy} />}
      {open && changes?.truncated && <TreeRow depth={2} label={<span className="fui-muted">…and {changes.count - changes.files.length} more files</span>} />}
    </TaskCard>
  )
}

/** Makes a TreeRow a tab stop that Enter and Space activate, like the kit's ListItem. */
const rowButton = (open: () => void) => ({
  role: 'button',
  tabIndex: 0,
  onClick: open,
  onKeyDown: (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.target !== e.currentTarget || !(e.key === 'Enter' || e.key === ' ')) return
    e.preventDefault()
    open()
  },
})

/**
 * How the files are ordered, a click away from the other order, and whether tests ran on this code: what nobody
 * measured is said, not taken as fine.
 */
function OrderLine({ t, byRisk, order, tests }: { t: TaskView; byRisk: boolean; order: risk.File[] | string | undefined; tests: boolean }) {
  const testing = useTasks((s) => !!s.testing[t.id])
  const unmeasured = byRisk && Array.isArray(order) ? unmeasuredLabel(order) : ''
  const [prText, setPrText] = useState<PullRequestText | null>(null)
  return (
    <div className="order-line">
      <Button
        variant="ghost"
        size="sm"
        onClick={() => setByRisk(!byRisk)}
        title={byRisk ? 'Ordered by where a person is needed, by fixed rules. Click for the plain file order.' : 'In plain file order. Click to see first where a person is needed.'}
      >
        {byRisk ? 'By risk' : 'By file'}
      </Button>
      {byRisk && typeof order === 'string' && <span className="fui-muted" title={order}>could not be read</span>}
      {unmeasured && (
        <Button
          variant="ghost"
          size="sm"
          onClick={() => void coverChanges(t.worktree, t.base)}
          title="Flint does not know which changed lines the tests run. Click to run the tests of what changed, with coverage."
        >
          {unmeasured}
        </Button>
      )}
      {testing ? (
        <Button variant="ghost" size="sm" onClick={() => stopTaskTests(t)} title="Flint is running the changed tests with and without the change. Click to stop.">
          Checking tests… Stop
        </Button>
      ) : (
        tests && <Button variant="ghost" size="sm" onClick={() => void checkTaskTests(t)} title={TEST_CHECK_TITLE}>Check tests</Button>
      )}
      {taskActions(t).pr && (
        <Button variant="ghost" size="sm" onClick={() => void readPullRequestText(t).then(setPrText)} title="Read the title and the description Create PR would publish">
          PR text
        </Button>
      )}
      {prText && <PullRequestTextDialog text={prText} onClose={() => setPrText(null)} />}
    </div>
  )
}

/** Whether each changed test fails without the change, once the user asked. */
function TestChecks({ t }: { t: TaskView }) {
  const check = useTasks((s) => s.testChecks[t.id])
  if (!check) return null
  const note = taskCheckNote(check)
  return (
    <div className="test-checks" aria-label="Tests without the change">
      {note && <div className="fui-muted">{note}</div>}
      {check.tests?.map((c) => (
        <div key={`${c.file} ${c.test}`}>
          <div className="test-check-name" title={c.file}>{c.test}</div>
          <TestFact check={c} onAsk={() => void askAgentAboutTest(t, c)} />
        </div>
      ))}
    </div>
  )
}

/**
 * The task's changed files. With files outside its expected paths (or, without them, its defined
 * agent's scope), those come first. The rest is in the sections of the risk order, or in plain file order: folded
 * under a second section then, or one flat list when nothing is outside.
 */
function TaskFiles(props: { t: TaskView; changes: TaskChanges; busy: boolean }) {
  // One menu for the rows of this change list: right-click, Shift+F10, the menu key or a row's ⋯ button.
  return (
    <ContextMenuProvider>
      <TaskFileRows {...props} />
    </ContextMenuProvider>
  )
}

function TaskFileRows({ t, changes, busy }: { t: TaskView; changes: TaskChanges; busy: boolean }) {
  const g = groupByScope(changes.files, changes.outside)
  const byRisk = useTasks((s) => s.byRisk)
  const order = useTasks((s) => s.orders[t.id])
  const ranked = byRisk && Array.isArray(order) ? order : null
  const notes = useMemo(() => riskNotes(ranked ?? []), [ranked])
  const overlap = useTasks((s) => s.overlaps[t.id])
  const tasks = useTasks((s) => s.tasks)
  // Only the shared files the data lists are marked; a file without a marker may still be shared (`more`).
  const markers = useMemo(
    () => (t.stale || t.merged ? new Map() : fileMarkers(overlap, (id) => tasks.find((x) => x.id === id)?.title)),
    [t.stale, t.merged, overlap, tasks],
  )
  const menu = useContextMenu()
  // The same entries for the right-click menu and the row's ⋯ button, so the menu is reachable without a mouse.
  const reviewed = new Set(changes.reviewed ?? [])
  const fileMenu = (f: TaskFile): ContextMenuItems => [
    { label: 'Show diff', onSelect: () => openTaskFileDiff(t, f) },
    { label: markLabel(f.path, reviewed.has(f.path)).menu, onSelect: () => void setFileReviewed(t, f.path, !reviewed.has(f.path)) },
    { label: '✦ Ask agent why', onSelect: () => void askAgentAboutFile(t, f) },
    'separator',
    { label: 'Revert file in worktree…', danger: true, disabled: busy, onSelect: () => void revertTaskFile(t, f) },
  ]
  const rows = (files: TaskChanges['files'], depth: number) =>
    files.map((f) => (
      <Fragment key={f.path}>
        <TreeRow
          depth={depth}
          title={notes.has(f.path) ? `${fileLabel(f)}\n${notes.get(f.path)!.why}` : fileLabel(f)}
          {...rowButton(() => openTaskFileDiff(t, f))}
          onContextMenu={menu.onContextMenu(fileMenu(f))}
          // Named by the file alone: the mark and the ⋯ button inside the row have names of their own.
          aria-label={`${fileLabel(f)}, ${f.binary ? 'binary' : `+${f.added} −${f.deleted}`}: show diff`}
          leading={
            <Checkbox
              aria-label={markLabel(f.path, reviewed.has(f.path)).control}
              title={reviewed.has(f.path) ? 'Reviewed by you (clears when the file changes again)' : 'Mark reviewed by you'}
              checked={reviewed.has(f.path)}
              onCheckedChange={(on) => void setFileReviewed(t, f.path, on)}
            />
          }
          label={<span className={f.untracked ? 'change-untracked' : undefined}>{basename(f.path)}</span>}
          file
          hint={f.path.includes('/') ? f.path.slice(0, f.path.lastIndexOf('/')) : ''}
          badge={<span className="fui-mono fui-muted">{f.binary ? 'bin' : `+${f.added} −${f.deleted}`}</span>}
          actions={
            <IconButton variant="ghost" size="sm" aria-label={`More actions for ${f.path}`} title="More actions" aria-haspopup="menu" onClick={menu.onOpenUnder(fileMenu(f))}>
              <Ellipsis />
            </IconButton>
          }
        >
          {markers.has(f.path) && (
            <span className="file-also" title={markers.get(f.path)!.tooltip} aria-label={markers.get(f.path)!.tooltip}>
              {markers.get(f.path)!.label}
            </span>
          )}
        </TreeRow>
        {notes.get(f.path)?.look && <div className="risk-why">{notes.get(f.path)!.look}</div>}
      </Fragment>
    ))
  const line = (
    <>
      <OrderLine t={t} byRisk={byRisk} order={order} tests={hasTests(changes.files)} />
      <TestChecks t={t} />
    </>
  )
  // Until the order is there the list would only jump.
  if (byRisk && order === undefined) return line
  const inside = ranked && riskSections(g.inside, ranked).map((s) => (
    <TreeSection key={s.title} depth={2} title={s.title} count={s.files.length} defaultOpen={!s.mechanical}>
      {rows(s.files, 3)}
    </TreeSection>
  ))
  if (!g.scoped) return <>{line}{inside ?? rows(g.inside, 2)}</>
  const words = scopeWording(changes.scope, changes.scopeFrom)
  return (
    <>
      {line}
      <TreeSection depth={2} title={words.outside} count={g.outside.length}>
        {/* Below the header, where it can wrap: beside the title the globs were cut to two letters. */}
        <div className="scope-hint" title={words.tooltip}>{changes.scope.join(', ')}</div>
        {rows(ranked ? inRiskOrder(g.outside, ranked) : g.outside, 3)}
      </TreeSection>
      {inside ?? (g.inside.length > 0 && (
        <TreeSection depth={2} title={words.inside} count={g.inside.length} defaultOpen={false}>
          {rows(g.inside, 3)}
        </TreeSection>
      ))}
    </>
  )
}

/**
 * The overlap badge: a button that opens the other tasks and the shared files, each leading to a
 * diff or to the other task. File level only: the wording says "may conflict", never "conflicts".
 */
function OverlapBadge({ t, overlap, label, tooltip }: { t: TaskView; overlap: TaskOverlap; label: string; tooltip: string }) {
  const tasks = useTasks((s) => s.tasks)
  const titleOf = (id: string) => tasks.find((x) => x.id === id)?.title
  const entries = overlapEntries(overlap, titleOf)
  const [open, setOpen] = useState(false)
  // Each action closes the popover: it would otherwise cover the rows the action leads to.
  const act = (fn: () => void) => () => {
    setOpen(false)
    fn()
  }
  return (
    <Popover open={open} onOpenChange={setOpen}>
      <PopoverTrigger
        render={<button type="button" className="overlap-badge" title={tooltip} aria-label={`${label}. ${tooltip} Activate to choose a task or file.`} />}
      >
        <MarkerBadge tone="warn">{label}</MarkerBadge>
      </PopoverTrigger>
      <PopoverContent align="start" side="bottom" className="overlap-popup">
        <div className="overlap-intro">Also changed by other tasks; may conflict when merged (file overlap only, not a merge preview).</div>
        {entries.map((e) => {
          const other = tasks.find((x) => x.id === e.task)
          return (
            <div key={e.task} className="overlap-task">
              <div className="overlap-task-head">
                <span className="overlap-task-title" title={e.title}>{e.title}</span>
                {other && (
                  <Button variant="ghost" size="sm" onClick={act(() => revealTask(other))} title="Expand this task's changes and scroll to it">
                    Go to task
                  </Button>
                )}
              </div>
              {e.files.map((f) => (
                <div key={f} className="overlap-file">
                  <button type="button" className="overlap-file-open" title={`Open this task's diff of ${f}`} onClick={act(() => void openTaskDiffByPath(t, f))}>
                    {f}
                  </button>
                  {other && (
                    <Button variant="ghost" size="sm" onClick={act(() => void openTaskDiffByPath(other, f))} title={`Show diff in “${e.title}”`} aria-label={`Show diff of ${f} in ${e.title}`}>
                      Their diff
                    </Button>
                  )}
                </div>
              ))}
              {e.more > 0 && <div className="overlap-more fui-muted">{moreFilesText(e.more)}</div>}
            </div>
          )
        })}
      </PopoverContent>
    </Popover>
  )
}

function JointMarker({ lead }: { lead: boolean }) {
  return lead ? (
    <MarkerBadge title="One agent works in the worktrees of this task's group; its chat is in this task's worktree">lead</MarkerBadge>
  ) : (
    <MarkerBadge title="No chat of its own: the group's one agent works here from the lead's chat. Open shows that chat">lead's chat</MarkerBadge>
  )
}

/** The task's buttons. `keep`: in a group, Merge and Create PR choose the winner and offer to remove the others after. */
function TaskActions({ t, open, busy, keep }: { t: TaskView; open: boolean; busy: boolean; keep: boolean }) {
  const a = taskActions(t)
  return (
    <>
      {a.startNow && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void startQueuedNow(t)} title="Start this task now, although the limit of working tasks is reached">Start now</Button>}
      {a.open && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void openTask(t)} title={t.joint && !t.lead ? "Open the group's chat (in the lead task's folder)" : 'Open the folder and the agent chat'}>Open</Button>}
      {a.diff && <Button variant="ghost" size="sm" onClick={() => toggleChanges(t)}>{open ? 'Hide diff' : 'Show diff'}</Button>}
      {a.prepare && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void prepareTask(t)} title="Run the repository's command that prepares the worktree (.flint/run.json)">{a.prepare}</Button>}
      {a.askAgent && <Button variant="ghost" size="sm" onClick={() => void askAgentAboutTask(t)} title="Put the error in the task's chat for the agent">✦ Ask agent</Button>}
      {a.merge && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void (keep ? keepTask(t, 'merge') : mergeTask(t))} title={`Merge into ${t.base} where it is checked out${keep ? ', then offer to remove the other tasks of the comparison' : ''}`}>{keep ? 'Keep: Merge' : 'Merge'}</Button>}
      {a.pr && <Button variant="ghost" size="sm" disabled={busy} onClick={() => void (keep ? keepTask(t, 'pr') : createTaskPullRequest(t))} title={`Push the branch and create a pull request on GitHub (asks first)${keep ? ', then offer to remove the other tasks of the comparison' : ''}`}>{keep ? 'Keep: PR' : 'Create PR'}</Button>}
      {t.pullRequest && <Button variant="ghost" size="sm" onClick={() => BrowserOpenURL(t.pullRequest)} title={t.pullRequest}>PR ↗</Button>}
      <TaskCIFix t={t} busy={busy} />
      <TaskReviewComments t={t} />
      <span className="fui-grow" />
      <Button variant="ghost" size="sm" disabled={busy} title="Remove the task" onClick={() => void removeTask(t)}>
        Remove
      </Button>
    </>
  )
}
