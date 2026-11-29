# Usage accounting: every turn counts, also the ones that never finish

Status: implemented. Where the code and this text disagree, fix one of them in the same pull request.

## Problem

Measured overnight: `usage.json` recorded 89 chats and 2.18 M output tokens (≈ $161), while Claude Code's own transcripts of the same chats (`~/.claude/projects/*/*.jsonl`, per-message `usage`) add up to 5.55 M output tokens, 795 M cache-read and 18.2 M cache-write tokens on the same model. The usage budget (`usage.pauseOverBudget`), the defined agents' `daily-usd` / `daily-tokens`, the Usage panel and workflow holds all read `usage.json`, so the undercount defeats them.

The cause, confirmed in the code and in the recorded wire transcripts (`internal/agentsession/claude/testdata`):

- **Usage is recorded only from a turn's final figure.** `App.observeUsage` (`usage_state.go`) records one `usage` event per turn. The Claude driver emits it only from the `result` line (`claude/translate.go`, `onResult`); the Codex driver only in `finishTurn` (`codex/session.go`) from the thread totals; ACP agents send nothing.
- **An interrupted Claude turn reports zero.** `testdata/interrupt.out.jsonl`: the model call streamed 2 + 5,154 cache-write + 27,781 cache-read input tokens, then Stop was pressed; the `result` that follows has `terminal_reason: "aborted_streaming"`, `total_cost_usd: 0` and all-zero `usage`, and the next turn's `model_usage_since_last_result` does not include the cut call. Those tokens are billed and reported nowhere.
- **A turn that ends without any result records nothing**: the process is killed when Flint quits or restarts (`App.shutdown` closes the agents and `usage.json` in parallel), the engine crashes (`claude/session.go` `finish` ends the turn with `StopError`, no `result`), a usage-limit error ends the process, a reviewer turn is cancelled after waiting.
- **Writes are off the event goroutine** (`go a.recordUsage(...)`), so even a recorded turn can be lost if Flint exits in the next instant, and per-call events written that way could be applied out of order.

Claude Code itself carries the information needed: every model call is visible as it streams. `stream_event` `message_start` and every `assistant` line carry `message.usage` (input, cache write, cache read, and an output count that is partial until the end), and `stream_event` `message_delta` carries the call's final cumulative `usage`. Taking, per API message id, the largest value seen for each field gives exactly the figures of the `result` in every recorded transcript (`bash_allow`, `bash_deny`, `readedit` ×2, `tasks`, `text`, `todo`, `interrupt` second turn, `interrupt_perm`), and gives the real spend of the aborted call where the result says zero. Codex sends `thread/tokenUsage/updated` after every model call with the thread total.

## What the user sees

- The Usage panel, the chat budget warnings and the budget pauses count every model call of every turn: finished, stopped, failed, cut off by a quit or a crash.
- When the agent reports the turn's totals (Claude Code's `result`, Codex's turn end), those totals are what is stored, as today: nothing is counted twice.
- A turn that ended without totals keeps the tokens counted call by call. Its cost is an **estimate**, shown with the existing `~` and "est." marks: computed from a small built-in table of list prices for Claude models, or from the user's own prices in Settings ▸ Usage, which override the table. Tokens of a model with no price at all stay "unpriced tokens", as today (Codex's models unless the user gives a price).
- The Usage panel's footnote says how much of the range is estimated and how many turns ended without the agent's totals ("4 turns were stopped or cut off: their tokens are counted from each model call and their cost is estimated"). The tile tooltips split reported and estimated cost (they already do: `usageView.ts` `costTooltip`), with the wording changed from "from your prices" to "from list prices or your prices".
- Budgets use the same numbers. An alert whose money includes an estimate already says "partly estimated"; nothing else changes in the gate, the override or the workflow hold wording.

## How it is built

### One new event kind: the usage of one model call

`internal/agentsession`:

```go
KindUsageCall = "usage_call" // tokens of a model call as it streams, an increment
```

An `Event{Kind: KindUsageCall, Usage: &Usage{...}}` carries an **increment**: tokens spent since the previous `usage_call` of the same session. Fields used: `InputTokens` (including the cached parts, as in `Usage` today), `OutputTokens`, `CacheReadTokens`, `CacheWriteTokens`, `Model` (the model that answered the call; empty when the engine doesn't say, then the chat's model is used). `CostUSD` is always 0: engines report no per-call cost. Increments are never negative.

`KindUsage` keeps its meaning: the turn's totals, as the engine reports them. A separate kind instead of a flag on `Usage`, because every existing consumer of `KindUsage` (the chat header, the context bar, the headless console, the reducer) means turn totals and must not change.

`App.agentEvent` (`api_agent_session.go`) passes a `usage_call` event to `observeUsage` and returns: it is not sent to the web view, the task tracker, the orchestration ring or the headless console. Nothing there needs it, and a chat's transcript stays as it is.

### Drivers

**Claude Code** (`claude/translate.go`, `claude/wire.go`):

- `streamEvent` gains `Message.Model`, `Message.Usage` (for `message_start`) and a top-level `Usage` (for `message_delta`); `apiMessage` gains `Model` and `Usage`. One small `apiUsage` struct holds `input_tokens`, `cache_creation_input_tokens`, `cache_read_input_tokens`, `output_tokens`.
- `translator.calls map[string]callUsage` keeps, per API message id, the largest value seen of each field and the call's model. `observeCall(id, model, u)` raises the stored maxima and, when any rose, emits `usage_call` with the difference. Sightings: `message_start` (id from `event.message.id`), `message_delta` (id from `api_message_id`, else the current message), every `assistant` line (`message.id`). A message seen three times with the same figures emits once.
- Sub-agent lines (`parent_tool_use_id` set) count: their calls are billed too and the result's `modelUsage` includes them. `observeCall` runs before the `fromSubagent` return in `onStreamEvent` and `onAssistant`.
- `calls` is reset when a `result` arrives (like `streamed`) and capped at 4,096 ids per turn: when full, the oldest id is forgotten. Only a later sighting of a forgotten id could count it again, and a message's sightings come within seconds of each other; the cap only bounds memory.
- `onResult` is unchanged: it still emits `KindUsage` from the result, including the all-zero one of an aborted turn. Deciding which figure wins is not the driver's job.

**Codex** (`codex/notifications.go`, `codex/session.go`):

- `turn.lastTotal` starts at `usageBase`. `onTokenUsage`, for a running turn, emits `usage_call` with `total.minus(t.lastTotal)` (input incl. cached and cache-written, output, cache read, cache write; `Model` the session's model) and moves `lastTotal` to `total`. The first event after a resume, whose base is set to `total − last`, therefore emits `last`. By construction the increments of a turn add up to exactly what `turnUsage` reports at its end.
- `finishTurn` is unchanged (it already runs for completed, failed, cancelled and exited turns).

**ACP** (`acpdriver`): ACP has no per-call usage, and the driver maps none today, so ACP chats record nothing. When an ACP agent's usage is mapped, a turn records only its final total (`usage`): a stopped or crashed ACP turn is not counted. The Usage panel's footnote says so.

### Store: per-call rows and a turn ledger (`internal/usage`)

Per-call usage goes into the rows **as it arrives**, as unpriced tokens. The store remembers, in memory, what each running turn added (its ledger), so that the turn's totals can replace it when they come. A turn that never gets totals needs no extra step: its tokens are already in the rows, and already written to disk on the usual schedule.

```go
// AddCall adds one model call's increment to e's row as unpriced tokens and
// to turn's ledger. The first call of a turn counts the turn (Turns 1).
func (s *Store) AddCall(turn string, e Entry) error

// Settle records a turn's totals (the parts of a KindUsage, as Add takes
// them). Without a ledger they are added as today. With one, the totals
// replace what the ledger added when they report at least as many tokens
// (input + output, cache included) as the ledger holds; otherwise the
// ledger stays, the totals are dropped and the turn counts as cut.
// Returns whether the totals were used.
func (s *Store) Settle(turn string, parts []Entry) (bool, error)

// EndTurn closes turn's ledger without totals: its tokens stay as counted
// and the turn counts as cut. A turn without a ledger is a no-op.
func (s *Store) EndTurn(turn string) error
```

- `turn` is the live session id: a session runs one turn at a time, and its `usage` always comes before its `turn_end` (see Tests, order). The ledger is `map[string]*ledger`, `ledger{parts map[Key]Totals, tokens int64}`; keys include the day, so a turn across midnight is subtracted from the rows it was added to. Ledgers are never stored.
- Replacement subtracts each ledger part from its row (`Totals.sub`, clamped at zero field by field), then adds the totals as `Add` does today (`Turns` 1 on the first part). The turn's net `Turns` stays 1.
- The ≥ rule is what keeps both endings right: complete totals are always at least the per-call maxima (equal in every recorded transcript), and Claude's aborted result is all zeros. The rule compares whole turns, not models, because Claude names the models of a result by `modelUsage` keys and those of calls by `message.model`; they agree in the transcripts, and if they ever don't, the totals still replace the ledger row for row.
- `Close` marks every open ledger cut (`CutTurns` +1, ledger kept with `cut` set) and writes. The ledgers stay: a result that still arrives afterwards replaces the calls (and takes back the cut) instead of being added on top; a late `turn_end` is a no-op; `AddCall` after `Close` is ignored (the turn is already counted). `shutdown` closes the store after the agents stop.
- `Settle` replaces the ledger when the result reports a cost (`CostUSD` > 0) even with fewer tokens; only a result without cost and with fewer tokens than the ledger is dropped.
- A crash loses at most the last ~2 s of calls (the existing write delay). On the next start there is nothing to recover: the cut turn's calls up to then are in `usage.json` as unpriced tokens and are estimated like any other. That is how a chat whose turn was cut is accounted "on the next start".

`Totals` gains two stored fields (additive, `omitempty`; the file stays `version: 1`, an older Flint ignores them):

```go
UnpricedCacheWriteTokens int64 `json:"unpricedCacheWriteTokens,omitempty"`
// CutTurns are turns that ended without the agent's totals: their tokens
// come from the per-call figures and their cost is estimated.
CutTurns int `json:"cutTurns,omitempty"`
```

`Summary` gains `CutTurns int` (summed over the range) for the footnote; `Totals.CutTurns` reaches every group and chat.

### Prices: built-in table, settings override, four token kinds

`Price` gains `CacheWrite float64 \`json:"cacheWrite,omitempty"\``. An estimate is

`(input − cacheRead − cacheWrite) × In + cacheRead × CacheRead + cacheWrite × CacheWrite + output × Out`, per million.

A missing `CacheRead` keeps today's rule (cached input left out, `CacheLeftOut`); a missing `CacheWrite` prices cache writes as fresh input (an underestimate, and what the code does today).

`internal/usage/prices.go` holds the built-in table, keyed by model id prefix, USD per million tokens, Anthropic first-party list prices as of 2026-11:

| Model id (exact) | In | Out | Cache read | Cache write 5 min | Cache write 1 h |
|---|---|---|---|---|---|
| `claude-fable-5-2`, `claude-mythos-5-2` | 8 | 40 | 0.20 | 10 | 16 |
| `claude-fable-5-1`, `claude-mythos-5-1` | 10 | 50 | 0.25 | 12.5 | 20 |
| `claude-fable-5`, `claude-mythos-5` | 10 | 50 | 1.00 | 12.5 | 20 |
| `claude-opus-5-5` | 4 | 20 | 0.20 | 5 | 8 |
| `claude-opus-5`, `claude-opus-4-8`, `-4-7`, `-4-6` | 5 | 25 | 0.50 | 6.25 | 10 |
| `claude-sonnet-5-5` | 2 | 10 | 0.10 | 2.5 | 4 |
| `claude-sonnet-5` | 2 | 10 | 0.20 | 2.5 | 4 |
| `claude-sonnet-4-6` | 3 | 15 | 0.30 | 3.75 | 6 |
| `claude-haiku-5-5` | 0.10 | 0.50 | 0.01 | 0.125 | 0.20 |
| `claude-haiku-4-5` | 1 | 5 | 0.10 | 1.25 | 2 |

Cache writes cost 1.25 × input for the 5-minute lifetime and 2 × input for the 1-hour one. When the engine reports the split (Claude's `usage.cache_creation.ephemeral_5m_input_tokens` / `ephemeral_1h_input_tokens`, per call and in the result; stored as `unpricedCacheWrite1hTokens`), each part is priced at its rate; otherwise all cache writes use the 5-minute rate. A turn Claude reports per model (`modelUsage`) carries no split, so it uses the 5-minute rate too. A price from settings has a single write price, used for both. Haiku 5.5 costs 0.50 / 2.50 for prompts above 100K tokens; the store does not know a call's prompt size, so the base tier is used (an underestimate for long prompts). Check of the table against Claude Code's own cost: `testdata/tasks.out.jsonl` (Haiku 5.5: 10 in, 1,219 out, 177,214 cache read, 12,453 cache write, all 1 hour) gives $0.00487324, exactly its `total_cost_usd`. A model that is not in the table is unpriced, never matched by prefix to a parent (`claude-opus-5-1` is not `claude-opus-5`).

Claude Code may report an alias instead of an id; only the documented ones are mapped (`opus`, `sonnet`, `haiku` to `claude-opus-5-5`, `claude-sonnet-5-5`, `claude-haiku-5-5`).

Rows written before the 1-hour split existed keep their cache-write tokens inside the unpriced input and have no split: they are priced at the 5-minute rate. Estimates for old rows are approximate.

Lookup (`Prices.lookup`, replacing the exact-name one):

1. The user's prices (`usage.prices`), exact model name ignoring case, as today. They win, for any model, also over the table.
2. The model name normalised: lower case, a provider prefix up to `claude-` dropped (`us.anthropic.`, `anthropic.`), a `[...]` suffix dropped (`claude-opus-5-5[1m]`), a trailing `-YYYYMMDD` or `@YYYYMMDD` dropped; then the user's prices again on the normalised name, then the built-in price of the **exact** normalised id (or of the id a documented alias stands for). No prefix matching.
3. Nothing matched: no estimate; the tokens are unpriced, as today.

No OpenAI (Codex) rows: their prices cannot be checked here, and Codex has its own price list per plan. Codex turns stay unpriced unless the user gives a price, as today.

### Settings

- `usage.prices` entries take an optional `cacheWrite` (0–10,000, validated like the others in `settings/usage.go` `checkPrice`; `sanitize` keeps it).
- The built-in table is code, not a setting: it is a default, and any row can be overridden per model by `usage.prices`. No switch to turn estimates off: an estimate is always labelled, and an unlabelled undercount is what this change removes.
- Settings ▸ Usage: the prices hint says that Claude models have built-in list prices and that a line here overrides them; `lib/usageSettings.ts` `parsePrices` / `formatPrices` accept a fourth number (`model in out cacheRead cacheWrite`).

### Package main (`usage_state.go`)

- `observeUsage` handles three things **synchronously** on the event goroutine (the store only changes memory under its lock; the file is written by its timer):
  - `usage_call`: resolve the chat's attribution (`usageChat`, project via `usageProject`, task via `taskByFolder`) once per turn and keep it in `usageChats` for the turn; then `usage.AddCall(sessionID, entry)`.
  - `usage`: `usage.Settle(sessionID, parts)` with `usage.Parts(e.Usage)` turned into entries as `recordUsage` does today.
  - `turn_end`: `usageChats.turnEnded` (as today), then `usage.EndTurn(sessionID)` (a no-op after `Settle`).
- After `Settle` or `EndTurn`, a goroutine emits `usage:changed` and runs `usage.Fire` for the alerts, as `recordUsage` does today. Per-call events do not emit or fire: budgets are checked when a turn's usage settles and at the next prompt (`usageGate`), which already sees every call recorded so far.
- `unbind` (a chat closed or its session replaced) calls `usage.EndTurn` for the session, so a ledger never outlives its session.

### Background host (`internal/agenthost`)

Agent chats still run in Flint's process (`App.agents = agentMgr`), so nothing goes through the host today. To keep the host's promise that usage survives a closed window, `Server.deliverLocked` keeps `usage_call` events in the usage backlog as it does `usage` events (`e.Kind == as.KindUsage || e.Kind == as.KindUsageCall`), and its test covers both kinds. Consuming the backlog stays part of the step that moves chats into the host.

### UI

- `lib/usageView.ts`: `UsageTotals` gains `unpricedCacheWriteTokens` and `cutTurns`; the cost tooltip's estimate line reads "Estimated from list prices or your prices: ~$…", and a line "N turns ended without the agent's totals" when `cutTurns > 0`. `hasUnpricedTokens` counts cache-write tokens too.
- `UsagePanel.tsx` footnote: the existing sentences, with "~ marks costs estimated from list prices or your prices in Settings ▸ Usage", plus the cut-turns sentence when `sum.cutTurns > 0`. The Codex sentence stays for unpriced tokens.
- Bindings regenerated for the changed `usage.Totals`, `usage.Price` and `usage.Summary`.

### Documentation

- `docs/FEATURES.md`, *Usage and budgets*: usage is recorded per model call and reconciled to the turn's totals; cut turns keep their tokens with an estimated cost; the built-in price table and its override; replace "No invented prices" with the rule above (list prices for known Claude models, always labelled; unknown models stay tokens).
- `docs/ARCHITECTURE.md`, `usage.json` row: "tokens, cache tokens, reported cost, unpriced tokens (incl. cache writes), turns and turns cut short"; that per-call usage is written as it arrives, so a crash loses at most the last write delay.
- `site/guides/ai-agents.md`, *Usage and budgets* and *Budgets*: what counts (every call, also stopped and cut-off turns), what `~` means now, the built-in prices and how to override one. `site/reference/settings.md`: `cacheWrite` in `usage.prices`, the built-in table. `site/reference/files-and-data.md`: the `usage.json` row.

## Security

- No new input reaches a command line, a path or the network. The new wire fields are integers and a model name from the agent's stdout; the model name goes through `clean` (`maxField`) like today's.
- Increments are clamped at zero and added as `int64`; an agent that reports absurd numbers inflates its own usage (it can today), never wraps or corrupts other rows.
- Per-turn memory is bounded: the Claude translator's `calls` map is capped and reset every result; a ledger holds one entry per key the turn touched and is dropped at the turn's end, on unbind and on `Close`.
- `usage.json` keeps its mode (`0600`), atomic writes, caps and retention; nothing new is stored that identifies anything beyond what rows already hold.
- `usage_call` events don't reach the web view, so no new data crosses the binding boundary; the only binding changes are additional numeric fields.
- The settings price is validated in Go (range, count) like the existing ones.

## Tests

Go, table-driven, no network; fake drivers and recorded transcripts as the existing tests use them.

- **Claude translator** (`claude/usage_test.go`): replaying every `testdata/*.out.jsonl` emits `usage_call` increments whose sum equals the turn's `result` usage, for every turn that completed; for `interrupt.out.jsonl`'s aborted turn the sum is 2 / 5,154 / 27,781 / 1 while the result is zero. A message seen in `message_start`, two `assistant` lines and `message_delta` emits only increments (no repeat). A sub-agent `assistant` line with another model emits a call for that model. The cap holds.
- **Codex** (`codex/usage_test.go`, fake app-server): three `thread/tokenUsage/updated` notifications in a turn emit three increments that add up to the turn's `KindUsage`; the first turn after a resume emits `last`.
- **Store** (`usage/usage_test.go`, `usage/ledger_test.go`), one test per ending:
  - **result**: calls then complete totals → the rows equal the totals exactly (no double count), `Turns` 1, cost reported, no unpriced tokens left, `CutTurns` 0.
  - **no double count**: the same with totals equal to, and larger than, the ledger, over several turns of one session and two models; `Settle` then `EndTurn` changes nothing more.
  - **order**: both drivers emit a turn's `usage` before its `turn_end`, and the Claude driver drops a result that arrives after its turn ended (`onResult` with no turn), so totals never arrive after `EndTurn` closed a ledger (driver tests assert the order; without that guarantee a late total would be added on top of the kept ledger).
  - **cancel**: calls then all-zero totals (Claude's aborted result) → the ledger's tokens stay, unpriced, `CutTurns` 1, estimated cost from the table.
  - **error**: calls then `EndTurn` without totals → same as cancel.
  - **kill/restart**: calls, a flush, no `Close`, a new `Open` of the file → the rows hold the calls as unpriced tokens and the estimate is computed; with `Close` instead → `CutTurns` 1.
  - a turn across midnight is subtracted from the previous day's rows; subtraction never goes below zero.
- **Prices** (`usage/prices_test.go`): the Haiku 5.5 example reproduces $0.00487324; exact matching only (`claude-opus-5-1` and `claude-opus-5x` unpriced), aliases, the split of cache writes by lifetime, normalisation (`us.anthropic.claude-sonnet-5-5`, `claude-opus-5-5[1m]`, `claude-haiku-4-5-20251001`); a user price overrides the table for the exact and the normalised name; an unknown model stays unpriced; missing `cacheWrite` prices writes as input; missing `cacheRead` sets `CacheLeftOut`.
- **Settings** (`settings/usage_test.go`): `cacheWrite` validated and kept.
- **Package main** (`usage_state_test.go`, fake driver through `agentEvent`): for each ending (result, cancel, kill by closing the session, error) the Usage summary and `usage.Blocked` show the expected tokens and estimate; `usage_call` events are not emitted to the web view; a budget pause triggers on the estimated spend of a cancelled turn; `max-turns` counts the cut turn once.
- **Host**: `usage_call` kept in the backlog and acknowledged like `usage`.
- **Frontend** (`lib/usageView.test.ts`, `lib/usageSettings.test.ts`): tooltip lines for estimated cost and cut turns; four-number prices parse and format.

## Not yet

- **Scanning Claude Code's transcripts** (`~/.claude/projects`) to recover the seconds a crash lost, or turns run while Flint was not running. The per-call rows bound the loss to the write delay.
- **OpenAI / Codex prices** in the built-in table, and per-plan pricing (subscriptions bill differently from the API list prices; the estimate is what the API would cost).
- **Price variants**: Haiku 5.5's higher price above 100K prompt tokens, fast mode (`usage.speed: "fast"`), the 5-minute cache-write price, partner platforms (Bedrock, Vertex). The table uses one price per kind; a user price overrides it.
- **Live mid-turn refresh** of the Usage panel and mid-turn budget alerts: rows update per call, but `usage:changed` and the alerts still come when a turn settles. Stopping a turn that is running over budget is not part of this change.
- **The chat header and status bar** keep showing the engine's turn totals (`usage` events); a cut turn adds nothing there yet.
- **ACP usage** (`usage_call` from ACP's usage updates) and consuming the background host's usage backlog, both with the steps that bring those agents usage reporting and chats into the host.
- **Repricing history**: estimates are computed when shown, so a changed price (built-in or yours) changes past estimates too, as it does today.
- A `flint usage` command: the Usage panel has none today either; it belongs to a separate change that gives the panel's actions to the command line.
