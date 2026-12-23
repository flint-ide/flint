import { useEffect, useState } from 'react'
import { useSettings } from '../../store/settings'
import { DEFAULT_USAGE, formatPrices, parsePrices, USAGE_LIMITS, type UsageSettings } from '../../lib/usageSettings'
import { NumberField, Row } from './fields'
import { Button, Switch, Textarea } from '@flint-ide/ui'

/** Settings ▸ Usage: how long usage is kept, budgets, and prices for estimates. */
export function UsageSection() {
  const u = useSettings((s) => s.settings.usage)
  const update = useSettings((s) => s.update)
  const set = (change: Partial<UsageSettings>) => update((s) => ({ usage: { ...s.usage, ...change } }))
  const usd = USAGE_LIMITS.budgetUsd
  const tok = USAGE_LIMITS.budgetTokens
  return (
    <section>
      <h2>Usage</h2>
      <p className="muted settings-note">
        Flint counts the tokens (and the cost, when the agent reports it) of every agent turn per day, folder, agent, model and agent
        task, in usage.json in its configuration folder. Nothing leaves this computer. See the Usage panel (∑).
      </p>
      <Row label="Keep daily totals for" hint="Older days are dropped.">
        <NumberField value={u.retentionDays} {...USAGE_LIMITS.retentionDays} step={1} suffix="days" onCommit={(v) => set({ retentionDays: Math.round(v) })} />
      </Row>

      <h3>Budgets</h3>
      <p className="muted settings-note">0 turns a budget off. When one is reached, the chat shows a warning and a notification tells you once per day (or per task).</p>
      <Row label="Daily budget" hint="All agent chats of the day. Costs Codex doesn't report count only with a price below.">
        <NumberField value={u.dailyBudgetUsd} min={usd.min} max={usd.max} step={1} suffix="USD" onCommit={(v) => set({ dailyBudgetUsd: v })} />
      </Row>
      <Row label="Daily token budget" hint="Input plus output tokens; cached input only if counted below.">
        <NumberField value={u.dailyBudgetTokens} min={tok.min} max={tok.max} step={100000} suffix="tokens" onCommit={(v) => set({ dailyBudgetTokens: Math.round(v) })} />
      </Row>
      <Row label="Budget per agent task" hint="Everything one agent task's chats used, over the days kept.">
        <NumberField value={u.taskBudgetUsd} min={usd.min} max={usd.max} step={1} suffix="USD" onCommit={(v) => set({ taskBudgetUsd: v })} />
      </Row>
      <Row label="Token budget per agent task">
        <NumberField value={u.taskBudgetTokens} min={tok.min} max={tok.max} step={100000} suffix="tokens" onCommit={(v) => set({ taskBudgetTokens: Math.round(v) })} />
      </Row>
      <Row
        label="Count cached input in token budgets"
        hint="Off: token budgets leave out input read from the prompt cache, which a long Claude chat re-reads on every call and which costs a fraction of fresh input."
      >
        <Switch checked={u.countCacheReads} onCheckedChange={(checked) => set({ countCacheReads: checked })} />
      </Row>
      <Row label="Pause new turns over budget" hint="A chat over budget doesn't send new messages until you choose Continue anyway in its warning.">
        <Switch checked={u.pauseOverBudget} onCheckedChange={(checked) => set({ pauseOverBudget: checked })} />
      </Row>

      <h3>Plan limits</h3>
      <Row
        label="Warn when a plan window is used to"
        hint="Claude Code and Codex report during a turn how much of the plan's 5-hour and weekly windows is used. Flint tells you once per window; 0 turns it off. Without a report (an API key) there is nothing to show."
      >
        <NumberField value={u.planWarnPercent} {...USAGE_LIMITS.planWarnPercent} step={5} suffix="%" onCommit={(v) => set({ planWarnPercent: Math.round(v) })} />
      </Row>

      <h3>Prices</h3>
      <PricesField />
      <div className="settings-actions">
        <Button variant="plain" disabled={JSON.stringify(u) === JSON.stringify(DEFAULT_USAGE)} onClick={() => update({ usage: DEFAULT_USAGE })}>Reset to Defaults</Button>
      </div>
    </section>
  )
}

function PricesField() {
  const prices = useSettings((s) => s.settings.usage.prices)
  const update = useSettings((s) => s.update)
  const saved = formatPrices(prices)
  const [draft, setDraft] = useState(saved)
  useEffect(() => setDraft(saved), [saved])
  const { prices: parsed, invalid } = parsePrices(draft)
  const commit = () => {
    if (invalid.length === 0 && formatPrices(parsed) !== saved) update((s) => ({ usage: { ...s.usage, prices: parsed } }))
  }
  return (
    <Row
      label="Model prices"
      hint={'One "model input output [cacheRead [cacheWrite]]" per line, in USD per million tokens. Claude models have built-in list prices that a line here overrides; add a line for agents that report no cost (Codex). The model name must match the Usage panel. Without a cache-read price, cached tokens are left out of the estimate; without a cache-write price, they cost as input. Costs computed from prices are marked as estimates.'}
    >
      <div className="settings-control settings-control-stack">
        <Textarea
          className="settings-text settings-multiline"
          aria-invalid={invalid.length > 0 || undefined}
          value={draft}
          spellCheck={false}
          placeholder={'gpt-5-codex 1.25 10 0.125'}
          onChange={(e) => setDraft(e.target.value)}
          onBlur={commit}
        />
        {invalid.length > 0 && <span className="error">Not a price line: {invalid.join(', ')}</span>}
      </div>
    </Row>
  )
}
