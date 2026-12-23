# Limits and progress: what is left of the plan, and agents that go nowhere

Status: implemented.

Flint has budgets, pauses after a limit and can go on with another agent. It did not say that a limit was near, nor that an agent had been running the same failing test for half an hour. Everything here is computed by Flint from what it already sees; no model is asked and nothing is stopped.

## What is left of the plan

Both engines report their plan's usage windows on the connection Flint already has, during a turn:

- **Claude Code**: `rate_limit_event` in the stream-json output. Documented are `status` (`allowed`, `allowed_warning`, `rejected`), `resetsAt` and `utilization` of the window that matters now. Newer versions add `unifiedWindows` with every window. That part is not documented, so it is used when it is there and nothing depends on it. An event that names a window without a figure is no figure.
- **Codex**: the app-server's `account/rateLimits/updated` with `primary` and `secondary`. Flint used to opt out of it.

The drivers turn both into one `plan_limits` event. `internal/usage` keeps the last figure per engine and window, with the time it was reported.

Rules:

- **Never a guess.** No report is "not reported". After its reset time a window's old figure is not shown; nothing is known of the new one until the engine speaks again. The time of the report is always shown, because work outside Flint is not in the figure.
- **Told once.** At `usage.planWarnPercent` (80) the user is told once per window, remembered in `usage.json`. The dialogs and commands that start much work name a low window. They do not ask again and do not refuse: the budget settings are the place to stop things.
- **Per account, not per chat.** The figure belongs to the engine's login. Every chat on that engine shows the same one.
- **Cheap.** One event per model call at most, and `usage:changed` only when what is shown changes.

Left out: reading the CLIs' login files or calling the providers' usage endpoints (the user's credentials are not Flint's to use), a forecast of when the window will be full (a guess), and several accounts per provider.

## "This agent may be stuck"

`internal/progress` follows a chat's running turn and states a fact, for example "ran `go test ./x` 6 times with the same result". It is pure logic: calls and times in, a sentence out. `progress_state.go` feeds it once per finished tool call, never per token, and `chat:stuck` tells the window to ask for the list (`AgentChatAPI.Stuck`).

Three things count, all within one turn:

| Fact | When |
|---|---|
| The same call, the same result | Five times. An edit or another command that ran in between starts the count again: checking after a change is normal work. Reading in between does not. |
| The same failure | Five times, also with edits in between: that is the case where an agent tries and nothing helps. Tests are compared by the names that fail and by the message. |
| No file changed | At least 40 calls and 10 minutes between two looks at the code that find the same state. Only for a chat in one agent task's worktree whose agent may edit; not for reviewers. |

What keeps false alarms low:

- What differs between two runs of the same thing is ignored: durations as test runners write them, times, colors, temporary paths, line numbers, `2>&1`, `| tail`. A number in the message itself is the result: "20 failed", then "19 failed" is progress.
- Commands and tools that wait or poll (`sleep`, `curl`, `gh run`, `BashOutput`, …) never count, and neither does a failure that says nothing (`grep` without a match).
- The first look at the code comes after 40 calls and is only the baseline, so reading a lot at the start is silent. A long build is one call.
- A fact is dropped when another 15 calls went by without it, and with the end of the turn.

The state of the code is `git.WorkState`: HEAD and a hash of every changed file, read on a goroutine, at most once per 40 calls and 10 minutes.

It is shown as one muted line in the chat, on the agent task and on the workflow step, and by `flint chat list`, `flint task show` and `flint run show`. With Flint in the background there is one notification per episode, through the path every finished turn uses. The command goes through redaction before it is shown. `noticeStuck: false` switches all of it off.

Left out: stopping or telling the agent (the fact may be harmless, and the user decides), a count across turns (the user has just answered in between), and thresholds in the settings. A workflow step that only plans may be told that it changed no file: that is true, and the line goes with the step.
