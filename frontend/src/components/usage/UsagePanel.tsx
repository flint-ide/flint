import { useEffect, useState } from 'react'
import * as UsageAPI from '../../../bindings/flint/usageapi'
import * as models from '../../../bindings/flint/internal/usage/models'
import { errorMessage } from '../../api/backend'
import {
  barHeights, chartMetric, costLabel, cutTurnsNote, metricLabel, metricValue, projectName, shortDay, spentOf, tokensOf, totalsLabel, totalsTooltip,
  type ChartMetric, type UsageTotals,
} from '../../lib/usageView'
import { formatCost, formatTokens } from '../../lib/usage'
import { chatTabId, useAgentChat } from '../../store/agentChat'
import { showToast } from '../../store/dialog'
import { useEditor } from '../../store/editor'
import { engineTitle, planAge, planLine, planResets, planUsed, type PlanStatus } from '../../lib/planLimits'
import { refreshPlan, useUsage } from '../../store/usage'
import { Badge, IconButton, Meter, PanelHeader, Segment, StatTile, StatTiles, Table, TableBody, TableCell, TableRow } from '@flint-ide/ui'
import { Download } from '@flint-ide/ui/icons'

interface Group {
  key: string
  totals: UsageTotals
}

interface ChatRow {
  id: string
  label: string
  project: string
  agent: string
  model?: string
  task?: string
  totals: UsageTotals
}

interface View {
  summary: {
    today: UsageTotals
    week: UsageTotals
    month: UsageTotals
    days: { day: string; totals: UsageTotals }[]
    projects: Group[]
    agents: Group[]
    models: Group[]
    tasks: Group[]
    chats: ChatRow[]
    estimated: boolean
    unpriced: boolean
    cacheLeftOut: boolean
    cutTurns: number
    retentionDays: number
    problem?: string
  }
  taskTitles: Record<string, string>
}

interface Filter {
  project: string
  task: string
  days: number
}

const RANGES = [7, 30] as const
const RANGE_OPTIONS = RANGES.map((d) => ({ value: String(d), label: `${d}d` }))

/** Agent usage from usage.json: totals, a daily chart, breakdowns and top chats. */
export function UsagePanel() {
  const version = useUsage((s) => s.version)
  const plan = useUsage((s) => s.plan)
  const [filter, setFilter] = useState<Filter>({ project: '', task: '', days: 30 })
  const [view, setView] = useState<View | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let live = true
    UsageAPI.Summary(models.Query.createFrom(filter))
      .then((v) => {
        if (!live) return
        setView(v as unknown as View)
        setError('')
      })
      .catch((err) => live && setError(errorMessage(err)))
    return () => {
      live = false
    }
  }, [filter, version])

  // The ages of the plan's figures, and a window that starts again, while the panel is open.
  useEffect(() => {
    void refreshPlan()
    const timer = setInterval(() => void refreshPlan(), 60_000)
    return () => clearInterval(timer)
  }, [])

  const sum = view?.summary
  const titles = view?.taskTitles ?? {}
  const taskName = (id: string) => titles[id] || `task ${id.slice(0, 7)}`
  const metric: ChartMetric = sum ? chartMetric(sum.days) : 'tokens'

  return (
    <div className="panel usage-panel">
      <PanelHeader
        title="Usage"
        actions={
          <>
            <Segment
              size="sm"
              shape="rounded"
              className="usage-range"
              aria-label="Range"
              options={RANGE_OPTIONS}
              value={String(filter.days)}
              onValueChange={(d) => setFilter({ ...filter, days: Number(d) })}
            />
            <IconButton
              variant="ghost"
              size="sm"
              aria-label="Export the daily aggregates as CSV"
              title="Export the daily aggregates (with the current filter) as CSV"
              onClick={() => void exportCSV(filter)}
            >
              <Download />
            </IconButton>
          </>
        }
      />
      <div className="scroll usage-body">
        {error && <div className="placeholder error">{error}</div>}
        {sum?.problem && <div className="usage-problem error">{sum.problem}</div>}
        {(filter.project || filter.task) && (
          <div className="usage-filters">
            {filter.project && (
              <Badge title={filter.project} removeLabel="Clear folder filter" onRemove={() => setFilter({ ...filter, project: '' })}>
                {projectName(filter.project)}
              </Badge>
            )}
            {filter.task && (
              <Badge removeLabel="Clear task filter" onRemove={() => setFilter({ ...filter, task: '' })}>
                {taskName(filter.task)}
              </Badge>
            )}
          </div>
        )}
        {sum && (
          <>
            <StatTiles>
              <Tile label="Today" t={sum.today} />
              <Tile label="7 days" t={sum.week} />
              <Tile label="30 days" t={sum.month} />
            </StatTiles>
            <PlanLimits plan={plan} />
            <Chart days={sum.days} metric={metric} />
            {(sum.estimated || sum.unpriced || sum.cutTurns > 0 || sum.month.turns > 0) && (
              <p className="muted usage-note">
                {cutTurnsNote(sum.cutTurns)}
                {sum.estimated && '~ marks costs estimated from list prices or your prices in Settings ▸ Usage. '}
                {sum.cacheLeftOut && 'Cached input is left out of estimates for models without a cached-input price. '}
                {sum.unpriced && 'Some agents (Codex) report no cost: their turns count as tokens only until you set a price. '}
                ACP agents have no per-call figures: a turn of theirs counts only by its final total, so a stopped one is not counted.
              </p>
            )}
            {sum.month.turns === 0 && sum.days.every((d) => d.totals.turns === 0) && (
              <div className="placeholder muted">No agent usage recorded in this range. Turns of agent chats are counted here as they finish.</div>
            )}
            <Breakdown title="Folders" groups={sum.projects} name={projectName} hint={(k) => k} onPick={(project) => setFilter({ ...filter, project })} />
            <Breakdown title="Agent tasks" groups={sum.tasks} name={taskName} hint={(k) => k} onPick={(task) => setFilter({ ...filter, task })} />
            <Breakdown title="Agents" groups={sum.agents} name={(k) => k} />
            <Breakdown title="Models" groups={sum.models} name={(k) => k || 'unknown'} />
            <TopChats chats={sum.chats} taskName={taskName} />
            <p className="muted usage-note">Kept {sum.retentionDays} days on this computer only (usage.json). Budgets and prices: Settings ▸ Usage.</p>
          </>
        )}
      </div>
    </div>
  )
}

/** A total in a narrow tile: the money spent ("~" when part is estimated), else tokens. */
function Tile({ label, t }: { label: string; t: UsageTotals }) {
  const spent = spentOf(t)
  const estimated = (t.estimatedUsd ?? 0) > 0
  return (
    <StatTile
      label={label}
      title={totalsTooltip(t)}
      value={spent > 0 ? `${estimated ? '~' : ''}${formatCost(spent)}` : formatTokens(tokensOf(t))}
      sub={spent > 0 ? `${formatTokens(tokensOf(t))} tokens${estimated ? ' · est.' : ''}` : 'tokens'}
    />
  )
}

/** The usage windows of the plans behind the engines, as each last reported them during a turn. */
function PlanLimits({ plan }: { plan: PlanStatus }) {
  if (plan.windows.length + plan.silent.length === 0) return null
  const now = new Date()
  return (
    <section className="usage-section">
      <h4>Plan limits</h4>
      <Table>
        <TableBody>
          {plan.windows.map((w) => (
            <TableRow key={`${w.engine}/${w.name}`} title={`${engineTitle(w.engine)}, ${planLine(w, now)}`}>
              <TableCell className="usage-name" colSpan={2}>
                <span className="usage-plan">
                  <span className="usage-label">{engineTitle(w.engine)}, {w.name}</span>
                  {!w.over && <span className="usage-value">{planUsed(w)}</span>}
                </span>
                {w.used !== null && !w.over && (
                  <Meter className="fui-meter-thin" value={Math.min(100, w.used)} aria-label={`Used of the ${w.name} window of ${engineTitle(w.engine)}`} />
                )}
                <span className="usage-when">{w.over ? planUsed(w) : [planResets(w, now), `reported ${planAge(w, now)}`].filter(Boolean).join(', ')}</span>
              </TableCell>
            </TableRow>
          ))}
          {plan.silent.map((engine) => (
            <TableRow key={engine} title={`${engineTitle(engine)} reports its plan's limits during a turn. None ran yet, or it is signed in without such limits (an API key).`}>
              <TableCell className="usage-name">
                <span className="usage-label">{engineTitle(engine)}</span>
              </TableCell>
              <TableCell className="usage-value">not reported</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </section>
  )
}

const CHART_HEIGHT = 64

function Chart({ days, metric }: { days: { day: string; totals: UsageTotals }[]; metric: ChartMetric }) {
  const values = days.map((d) => metricValue(d.totals, metric))
  const heights = barHeights(values)
  const width = 100 / Math.max(1, days.length)
  const top = Math.max(0, ...values)
  return (
    <figure className="usage-chart" aria-label={`${metric === 'cost' ? 'Cost' : 'Tokens'} per day`}>
      <svg viewBox={`0 0 100 ${CHART_HEIGHT}`} preserveAspectRatio="none" role="img">
        {days.map((d, i) => {
          const h = (heights[i] / 100) * CHART_HEIGHT
          return (
            <rect
              key={d.day}
              className={i === days.length - 1 ? 'today' : ''}
              x={i * width + width * 0.15}
              y={CHART_HEIGHT - h}
              width={width * 0.7}
              height={h}
            >
              <title>{`${shortDay(d.day)}: ${totalsLabel(d.totals)}`}</title>
            </rect>
          )
        })}
      </svg>
      <figcaption className="muted">
        <span>{days.length ? shortDay(days[0].day) : ''}</span>
        <span>max {metricLabel(top, metric)}/day</span>
        <span>today</span>
      </figcaption>
    </figure>
  )
}

function Breakdown(props: { title: string; groups: Group[]; name: (k: string) => string; hint?: (k: string) => string; onPick?: (k: string) => void }) {
  const { title, groups, name, hint, onPick } = props
  if (groups.length === 0) return null
  const metric = groups.some((g) => spentOf(g.totals) > 0) ? 'cost' : 'tokens'
  const widths = barHeights(groups.map((g) => metricValue(g.totals, metric)))
  return (
    <section className="usage-section">
      <h4>{title}</h4>
      <Table>
        <TableBody>
          {groups.map((g, i) => (
            <TableRow
              key={g.key}
              className={onPick ? 'usage-pick' : undefined}
              title={`${hint ? hint(g.key) + '\n' : ''}${totalsTooltip(g.totals)}${onPick ? '\nClick to filter' : ''}`}
              onClick={onPick ? () => onPick(g.key) : undefined}
            >
              <TableCell className="usage-name">
                <span className="usage-label">{name(g.key)}</span>
                <Meter className="fui-meter-thin" value={widths[i]} aria-label={`${name(g.key)} share of the ${metric}`} />
              </TableCell>
              <TableCell className="usage-value">{costLabel(g.totals) || `${formatTokens(tokensOf(g.totals))} tok`}</TableCell>
            </TableRow>
          ))}
        </TableBody>
      </Table>
    </section>
  )
}

function TopChats({ chats, taskName }: { chats: ChatRow[]; taskName: (id: string) => string }) {
  const open = useAgentChat((s) => s.sessions)
  if (chats.length === 0) return null
  return (
    <section className="usage-section">
      <h4>Top chats in this range</h4>
      <Table>
        <TableBody>
          {chats.map((c) => {
            const isOpen = !!open[c.id]
            return (
              <TableRow
                key={c.id}
                className={isOpen ? 'usage-pick' : undefined}
                title={`${c.label}\n${c.agent}${c.model ? ` · ${c.model}` : ''} · ${projectName(c.project)}${c.task ? ` · ${taskName(c.task)}` : ''}\n${totalsTooltip(c.totals)}${isOpen ? '\nClick to show the chat' : ''}`}
                onClick={isOpen ? () => useEditor.getState().setActive(chatTabId(c.id)) : undefined}
              >
                <TableCell className="usage-name">
                  <span className="usage-label">{c.label || `${c.agent} chat`}</span>
                </TableCell>
                <TableCell className="usage-value">{totalsLabel(c.totals)}</TableCell>
              </TableRow>
            )
          })}
        </TableBody>
      </Table>
    </section>
  )
}

async function exportCSV(filter: Filter): Promise<void> {
  const q = models.Query.createFrom(filter)
  try {
    const path = await UsageAPI.ExportCSV(q)
    if (path) showToast(`Saved ${path}`)
  } catch {
    // No save dialog (the browser build): download it instead.
    try {
      const csv = await UsageAPI.CSV(q)
      const a = document.createElement('a')
      a.href = URL.createObjectURL(new Blob([csv], { type: 'text/csv' }))
      a.download = 'flint-usage.csv'
      a.click()
      setTimeout(() => URL.revokeObjectURL(a.href), 1000)
    } catch (err) {
      showToast(errorMessage(err), 'error')
    }
  }
}
