# Discovery: a night of building Flint with Flint (29 November 2026)

Six features were built overnight by Flint itself: six workflow runs of a personal workflow (Design → Implement → Test → Review → Approve), run on a Linux container through the server build's bindings, with Claude Code as the agent. This note records what got in the way, what that says about the product, and what is worth building next. Evidence is what happened in those runs, not opinion.

## What was built

| Run | Result | Review rounds |
|---|---|---|
| Workflows: parallel steps, per-step artifacts, conditions | merged | 1 round of fixes (group artifact bound, exponential `**` matching, condition timing) |
| Agent processes in the OS sandbox | review of fixes pending at the time of writing | 1 round of fixes (writable Claude state, unconfined Flint runs in a sandboxed worktree, git refs) |
| Ask the agent from run, SQL, HTTP and debugger panels | merged | 1 round of fixes (secret leaks on the debugger and HTTP paths) |
| GitHub Issues import, refresh and write-back for projects | merged | 1 round of fixes (closed-as-not-planned counted as done) |
| Defined agents: permission profiles, tool sets, scope, limits | merged | 1 round of fixes (always-allow undid the scope, Codex moves and grants) |
| Headless build and `flint daemon` (no GTK, no WebKit) | merged | 1 round of fixes (an agent could answer the console through tmux) |

Every first implementation passed CI and still had real problems that only an independent review found, four of them security problems. The review step is the most valuable step of the workflow, and it is the one that could not run unattended (below).

## What got in the way

1. **The review step cannot run without a person at the screen.** A reviewer chat asks the user for every tool call, including reads (`WithReviewer`: "the user answers every request"). All six reviews sat waiting for two hours. This is right in spirit (the reviewer reads code another agent wrote, and must not run it), but it makes `type: review` unusable for scheduled runs, runs started from the command line or a project item, and the new headless daemon. Reviews were done outside Flint instead.
2. **A permission question is lost when the page reloads.** The question is an event sent once. A page opened later shows "Restored after restart" and no buttons, so nobody can answer it, and the run waits forever. There is no way to see or answer a pending question from the run tab, the command line or the daemon's console.
3. **An agent step fails when the agent ends its turn while waiting for background work.** Three of six implement steps ended with "I'll wait for the background notification" (the agent started CI in the background), so the step failed "without a result line" with the work done and uncommitted. Flint's step instruction does not say that the turn ending is the end of the step.
4. **The script-step sandbox breaks ordinary test suites on Linux.** With the sandbox on, Flint's own `go test ./...` failed: no `/dev/ptmx` (terminal tests), no loopback sockets (every `httptest` server), and `/tmp` refused outright when Flint's configuration folder lives under `/tmp`. Moving `TMPDIR` into the worktree broke other tests (unix socket path length, temp folders inside a git repository). The only way out was to switch the sandbox off.
5. **The project session stops being saved once it passes 4 MB.** With a dozen agent chats open, every save failed with `restore: session is 4.8 MB, limit is 4 MB`, logged every few seconds, and the session (tabs, chats) silently stopped being persisted.
6. **Tests with tight time bounds fail on a busy machine.** `TestStartAdapterOverStdio` (30 s) and the markdown ReDoS check (200 ms) failed only while six runs shared four cores, costing test attempts.
7. **"Continue anyway" is refused to an agent operator, as designed.** Worth keeping: it stopped the orchestrating agent from skipping a failed step.

## Decisions

Worth building now, in this order:

1. **Unattended review and answerable questions** (1, 2, 3). A reviewer gets a read-only policy that Flint answers itself: reads and searches inside the worktree, and a short list of read-only git commands; everything else is refused, not asked. Pending permission questions are kept by the session manager, shown again to any page that connects, listed in the run tab, and answerable from `flint` (`flint chat questions`, `flint chat answer`) by a human caller only. Flint's step instruction says the step ends when the turn ends.
2. **A sandbox that test suites can live with** (4). Allow pseudo-terminals and loopback-only networking as explicit options, grant a private temporary folder per step (short path, outside any repository) instead of refusing `/tmp`, and say in the error which of these the failure needs.
3. **Session save over the limit** (5): drop the oldest agent transcripts from the saved session (they are kept by the agents themselves) until it fits, instead of failing; say so once.
4. **Debugging beyond Go**: the DAP client is generic, so add Python (debugpy) and Node (js-debug) adapters with run-configuration support. This is the most common reason a Python or TypeScript user leaves the window to check an agent's change.
5. **Polish left by the night's reviews**: the turn-limit race (`observeChat` before `observeUsage`), `withheld` entries that are never cleared, a literal `?key=` in an `.http` file not redacted, timing-bound tests made robust under load (6).

Not worth building now:

- **Windows support and remote development over SSH**: both large, and the headless daemon already covers the "Flint on a server" case for agents and workflows. Revisit with user demand.
- **Linear and Jira providers**: wait for use of the GitHub Issues provider first; the interface is ready.
- **Real-time collaboration and an extension marketplace**: far from the core (agents under the user's control) and expensive to run.
- **More language servers as a feature**: user-defined servers already exist (`languageServers`); presets are cheap but low impact. Leave to contributors.
