# Limits and progress: what is left of the plan

Status: implemented.

Flint has budgets, pauses after a limit and can go on with another agent. It did not say that a limit was near. Everything here is computed by Flint from what it already sees; no model is asked and nothing is stopped.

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
