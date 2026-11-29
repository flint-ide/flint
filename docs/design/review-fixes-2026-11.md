# Fixes left by the overnight reviews (November 2026)

Five small, separate fixes that the reviews of the 2026-11-28 night found, plus the tests that fail on a busy machine. Each one is its own commit with its own test; none adds a setting, a stored file, a binding or a dependency. Other branches touch `internal/agentsession` (the review step's permission path) at the same time, so the two agentsession changes stay inside the functions named here.

## 1. A defined agent's max-turns can be passed by one

**What happens now.** `newAgentManager` (`api_agent_session.go`) fans every session event out in this order: `emit`, `observeTaskStart`, `tasks.Observe`, `observeChat`, `observeUsage`, `headlessEvent`. At a `turn_end`, `observeChat` → `chatChanged` can start `go a.flushNotices(...)` (for the chat itself and for its parent). That goroutine calls `promptChat` → `usageGate` → `usageChats.turnCount`. `observeUsage` → `usageChats.turnEnded` counts the turn only after `observeChat` returns. If the notice goroutine runs first, the gate sees one turn fewer than there were, and a chat at `max-turns - 1` gets one more turn.

**Fix.** Count the turn before anything can start one: `observeUsage(e)` moves to the top of the fan-out, before `emit` too. The UI could prompt again as soon as it sees the `turn_end`, and `tasks.Observe` can move a queue. `observeUsage` reads only `usageChats` and does the slow part (writing usage) on its own goroutine, so running it first changes nothing else. The closure body becomes a method, `(a *App) agentEvent(e as.Event)`, with the comment on the order next to the call ("first: the next prompt's gate must see this turn"), so a test can drive it and a later edit can't quietly reorder it.

**Test** (`usage_state_test.go`, using the `newFamily` harness from `chat_notify_test.go`). Bind the parent as a defined agent with `MaxTurns: 1`, queue a notice for it while its first turn runs, then end that turn through `agentEvent`. The notice must be refused by the gate ("limit of 1 turn"), and the fake driver must get no second prompt. The test repeats this 50 times in a loop, because before the fix it failed only when the scheduler ran the notice goroutine first. It passes with `-race -count=50`.

**Docs.** In `docs/design/agent-profiles.md` (Limits, Turns), "counted in memory as it is emitted" becomes "counted before any other observer of the event runs (`App.agentEvent`), so nothing the turn's end sets off can start a turn the limit should have refused".

## 2. `withheld` entries outlive their requests

**What happens now.** For a profiled chat that keeps asking (`Profile.KeepsAsking`), `Manager.withhold` takes the "always allow" options out of a permission request and remembers their ids in `managed.withheld[requestID]`, so `Respond` can refuse them. Only `Respond` deletes an entry. A request that is withheld and then answered automatically (an orchestration grant, `grantedOption`, or the policy/`DecideAuto` path in `route`), or withdrawn or answered by the engine (`KindPermissionSettled`, which every driver sends when a request goes away), keeps its entry until the session closes. The memory is small but grows without bound in a long chat.

(A refused request never gets an entry: `refuse` returns before `withhold` runs.)

**Fix.** One helper in `manager.go`: `(m *Manager) forgetWithheld(s *managed, requestID string)` deletes the entry under `m.mu`. It is called:

- in `route` on `KindPermissionSettled` (next to `settleAction`). This covers requests the engine settled and the follow-up of every answer;
- in `route`'s two automatic-answer branches (the grant and the policy), right before the goroutine answers. The request will never be shown, so no `Respond` can come for it.

`Respond` keeps its own delete. Clearing on settle is safe: a late `Respond` with a withheld option for a request that was already settled reaches the driver, and all three drivers refuse an id that is no longer pending (claude `session.respond`, codex "no pending permission request", acpdriver "no pending permission request"). No standing grant can get through that way.

**Test** (`profile_test.go`, same package). A narrowed session with the fake driver. (a) A withheld request then settled by the engine (the fake emits `KindPermissionSettled`) leaves `s.withheld` empty. (b) A withheld request auto-answered under "approve everything" with `DecideAuto` leaves it empty. (c) The existing check still passes: `Respond` with the withheld option on an open request is refused, and the entry stays until the request is settled.

## 3. A literal `?key=` in an .http request goes to the agent

**What happens now.** `httpfile.AgentReport` puts the request **as written** in the agent's draft: variables are not filled in, so values that come from the environment never go along. Credential headers are redacted by name (`headerValue`). Only URLs *as sent* get their query values removed (`agentURLs`). A secret typed straight into the file, `GET https://maps.googleapis.com/…?key=AIzaSy…`, stays in the request line. `redact.String` runs over the whole draft afterwards, but `keyValue` does not treat a bare `key` as a secret name, and there is no pattern for Google API keys.

Applying `agentURLs` to the written URL would also remove harmless context the agent needs (`?page=2&q=status`), and `{{variable}}` names, which reveal nothing.

**Fix**, in two parts:

- **By name, in `httpfile`** (`agent.go`). `requestText` writes the URL through `writtenURL(u)`, which uses the existing `queryPart` matcher. A query or fragment parameter whose name matches `sensitiveParam` gets `[redacted]` as its value, unless the value is only `{{variable}}` references (`onlyVars`, as for headers). A literal user-info part (`https://user:pass@…`) becomes `[credentials]@` unless it is only variables. Other parameters stay as written. `sensitiveParam` is the header rule's idea applied to parameter names, case-insensitive: the exact names `key`, `sig`, `code`; any name containing `token`, `secret`, `passw`, `pwd`, `api-key` / `api_key` / `apikey`, `access_key` / `access-key`, `signature`, `credential`, `session` or `auth`; and the AWS presign names (`X-Amz-Signature`, `X-Amz-Credential`, `X-Amz-Security-Token`, which `signature`, `credential` and `token` already cover).
- **By shape, in `redact`.** One new entry in `secretPatterns`: `\bAIza[0-9A-Za-z_-]{35}` → `[google api key]`, with no trailing `\b` because the key may end in `-`. This catches the same key in a body, an error message or a log. The shape is specific (fixed prefix, fixed length), so it does not hit ordinary text.

**Test.** `agent_test.go`: `?key=AIza…&page=2` → `?key=[redacted]&page=2`; `?api_key={{k}}` kept; `?token=abc{{x}}` redacted (a literal part); `#access_token=…` redacted; `https://u:p@h/` → `[credentials]@h/`; `https://{{user}}:{{pass}}@h/` kept; a URL without a query unchanged. `redact_test.go`: a 39-character `AIza…` key in text and in a URL is replaced, and `AIza` followed by fewer characters, or inside a longer identifier, is not.

**Docs.** In `docs/FEATURES.md` (HTTP, Ask agent): "Literal values of query parameters named like credentials (`key`, `token`, `sig`, `signature`, `code`, `api_key`, …) and literal user info in the request as written are `[redacted]` too; `{{variable}}` references stay."

## 4. Flaky `TestStartAdapterOverStdio`: launch can be sent after configurationDone

**Reproduced.** `go test ./internal/dap -run TestStartAdapterOverStdio -count=300` on main failed once with `context deadline exceeded` from `StartAdapter`, after 30 s.

**Cause: a real bug in `Session.launch`** (`internal/dap/session.go`), not in the test. `launch` sends `initialize`, then sends `launch` **from a goroutine**, and waits for the `initialized` event. Adapters may send `initialized` as soon as they answer `initialize`, as the fake adapter and debugpy do. When that event arrives before the goroutine has written `launch`, the main path goes on to `setBreakpoints` and `configurationDone`, and `launch` hits the wire after them. The DAP order is `initialize` → `launch` → `initialized` → configuration → `configurationDone`. An adapter that holds the launch answer until `configurationDone`, like the fake and debugpy, then answers `launch` before it has seen the request (the fake replies to an empty request), or never answers. `launch` waits on `<-launched` until `startTimeout`. The goroutine exists so the launch *answer* can be awaited while the configuration happens; the *write* must not be concurrent.

**Fix.** Split `conn.Request` into a synchronous write and an asynchronous wait. `conn.start(command, args) (*call, error)` registers the response channel and writes the request, as `send` does now, and returns a `call` whose `wait(ctx, out) error` holds today's select. `Request` becomes `start` + `wait`, so its behaviour does not change. `launch` calls `start("launch", …)` before its wait loop, so `launch` is on the wire before anything that follows, and only `wait` runs in the goroutine. The dlv path (`StartDelve`) uses the same `launch`, so it gets the same ordering.

**Test.**

- The fake adapter checks the order. In `ok` mode, `configurationDone` before `launch` fails with "configurationDone before launch", instead of replying to an empty request. A regression then shows up as an immediate, clear failure, not a 30 s timeout.
- A new fake mode, `eager`, sends `initialized` *before* the `initialize` response, which widens the old race window as far as it goes. `TestStartAdapterWithEagerInitialized` must pass; before the fix it fails often.
- `conn_test.go`: `start` writes before returning (the request is readable on the other end of the pipe when `start` returns), and `wait` after `ctx` ends returns `ctx.Err()` and drops the pending entry.
- Proof: `go test ./internal/dap -run 'TestStartAdapter' -count=500` passes, and its output goes in the commit message.

## 5. Timing-bound tests that fail under load

Rule: a wall-clock bound must sit far above what the correct code takes on a loaded machine, and below what the bug it guards against would cost. Where the bug costs an unbounded or much larger amount, the bound gets a large margin. Where it doesn't, the test measures something load does not change (a ratio or a step count). Every `Date.now()`, `performance.now()` and `time.Since` in the tests was checked against that rule.

**Changed:**

- **`ui/src/chat/markdown.test.ts`, ReDoS.** An absolute 1 s bound mostly measures the machine. Measure growth instead. `perCall(n)` is the cost of one `parseLine` call on `n` spaces, the minimum over 5 rounds, each round repeating the call until at least 5 ms have passed. The minimum drops preemption spikes, and a slower machine slows both sizes alike. Assert `perCall(8n) / perCall(n) < 24` for `n = 4000`: linear gives about 8, the quadratic backtracking the test is about gives about 64. At 32,000 spaces one quadratic call takes about 1 s, so a regression fails in seconds, not minutes. The three shapes (`* …x`, `# …`, `*…`) are checked each. The helper (`growth.ts`, next to the test, test-only) is a pure function taking a clock, with its own test using a fake clock: linear and quadratic step counts give the expected verdicts.
- **`internal/cilog/resolve_test.go`, `TestResolverIsBounded`'s 2 s.** The resolver already counts its steps (`r.stats` against `MaxStats`), and that is the check. The wall-clock bound is removed if every filesystem call in `Resolve` goes through the counted stat. If one does not (a directory read), it is counted the same way, so the step count stays the whole check.
- **`internal/agentsession/acpdriver/driver_test.go`, `TestProbeWaitsForThePATHWithinItsTimeout`'s 1 s** (with a 200 ms probe timeout). The bug, waiting for the login shell's PATH on top of the timeout, costs the shell probe's own timeout (`shellenv` 10 s); in the test it blocks until cleanup. The bound becomes 5 s: below the 10 s the bug would add, and 25× the timeout.
- **Same file, `TestProbeKillsARelaunchedAgent`'s 3 s** (with a 2 s timeout). 1 s of margin for killing a process group and collecting stderr. The bug, an agent that ignores SIGTERM being killed only after the grace period, costs `acp.killGrace` (3 s). The bound becomes `timeout + killGrace - 500ms` (4.5 s), stated in the test in those terms. The implementation first checks that the path really waits `killGrace`. If it doesn't, the bound comes from whatever the path does wait.

**Checked and left as they are** (the margin is already 100× or more, or the bound is a lower bound):

- `frontend/src/lib/viewTable.test.ts`: 5,000 rows sorted in under 2 s, about 5 ms in practice.
- `internal/features/workflows/match_test.go`: 2 s for 1,000 matches that take about 10 ms; the exponential case it guards against takes years.
- Bounds of several seconds against waits of tens of milliseconds: `internal/httpfile/client_test.go` (5 s for a 50 ms timeout), `internal/agentsession/claude/driver_test.go` (5 s), `api_agent_review_test.go`, `api_agent_edit_test.go` and `internal/agenthost/server_test.go` (10 s).
- `api_orchestrate_test.go`: 0.9–5 s for a 1 s wait.
- Bounds that already add the grace periods they test, with seconds to spare: `internal/runner/runner_test.go`, `internal/acp/client_test.go`, `acpdriver` `TestStopKillsARelaunchedAgent`, `internal/shellenv`.
- Lower bounds (`internal/terminal/kill_test.go`, `internal/github/api_test.go`), and polling loops with a deadline.

## Security

- Item 2 frees memory and widens nothing: a withheld option for a settled request is still refused, by the driver.
- Item 3 sends *less* to the agent. The name list errs towards redacting (any name containing `auth` or `session`), and keeps the values that carry no secret: `{{variable}}` names and ordinary parameters.
- Item 1 closes a way past a limit the user set. Items 4 and 5 change no behaviour users can reach, except that a debug adapter now always receives `launch` before its configuration.

## Not yet

- Redacting literal secrets in a form or JSON **body** by parameter name (`key=…` in `application/x-www-form-urlencoded`). `redact`'s `keyValue` covers `api_key=`, `token=` and the like, and the new Google key shape covers the commonest bare `key`, but a literal value of a body field named just `key` still goes as written.
- More provider key shapes in `redact` (Stripe `sk_live_`, `rk_live_`, and others), each added with a test when it comes up.
- A shared test helper for growth-ratio checks in Go: no Go test needs one today.
- Gating CI on `-count=500` runs of the DAP tests. The proof is in the commit, and CI keeps running them once.
