# Keep CI green: a bounded loop that repairs a task's pull request

Status: implemented. Extends Fix CI ([FEATURES.md](../FEATURES.md), "A failing CI hands itself to the agent") and agent tasks.

## Problem

An agent task ends with a pull request, and often the first thing its checks say is that something small is broken. Today the user waits for CI, comes back, clicks **Fix CI**, sends the draft, waits, commits, pushes, and waits again. The clicks carry no decision until the end: is this change good? So Flint can take the steps in between, for as long as the user allowed, and hand over at the point where a person decides.

## What the user sees

On the row of a task that has an open pull request, **Keep CI green…** asks one native question (it says how many tries, that the failed log goes to the agent without the user reading the message first, whether the agent is sandboxed) with two answers: *Ask Before Each Push* and *Push Without Asking*. From then on the row has one quiet line (watching CI, repairing try 1 of 3, fix ready to push, why it stopped) with a button that stops it. `flint task repair`, `task repair-push` and `task repair-stop` do the same; `flint task show` prints the state.

## One loop

```
watching ── a check failed ──▶ working ── a checked commit ──▶ push ── the user says yes ──▶ watching
   │                              │                              │
   └────────── green ─────────────┴── any reason below ──────────┴──▶ stopped
```

With *Push Without Asking* a checked commit is pushed at once and `push` is skipped, unless something in it needs the user.

- **Watching** reads the pull request and its checks as the CI badge does (`BranchChecks`, conditional requests), every `ci.pollSeconds`, half as often again each time nothing changed (up to eight times the interval). GitHub cannot call a desktop app and there is no webhook, so this poll is the only event there is; it runs for a task whose loop is on and whose repository is open, and for nothing else. Nothing is decided while a check runs, so the agent gets every failure at once. Green counts when two reads in a row say it: a slow workflow may not have registered yet at the first.
- **Working** is one turn in the task's own chat: the open one, else the conversation reopened as Open does, else a new one in the worktree. So the agent, its sandbox, its budgets and its approvals are those of the task. The state is written to disk *before* the message is sent.
- **Checking.** The turn's end is not proof. Flint looks at git: the task's branch is checked out, nothing is left uncommitted, the branch has new commits on top of the pull request's head, and what they change. That exact commit is what is later pushed, by its hash.
- **The push** is `git push <remote> <commit>:refs/heads/<branch>`, never with force, after reading again that the pull request is open and its head is still the one the agent started from. If GitHub refuses because someone pushed in between, the loop stops.

### When it stops

By itself, always with the reason on the row and a notification:

| Reason | Why it needs the user |
|---|---|
| CI is green | done |
| the limit of tries is reached (`ci.repairAttempts`, 3; at most 5, a constant) | another try rarely helps |
| the same failure as before the last try | the agent did not understand it. Compared by job, step and error lines with numbers and hashes taken out |
| the agent changed nothing, or left changes uncommitted, or rewrote commits already on GitHub | nothing Flint may push |
| a changed file is a CI file or one that tools and agents run or read (`risk`'s first and third area), or outside the task's expected paths or its agent's scope | "fixing" CI by editing CI is the cheapest wrong answer, and those files run by themselves |
| someone (the user too) pushed other commits, the pull request is closed or merged | it is not the agent's branch any more |
| the failure is not the change's: cancelled, timed out, not started, a lost runner, a failure before the first own step, another service's check, no log | an agent would guess |
| a budget is spent, the agent failed or was cancelled, the worktree is not trusted any more, a workflow run took the task | as everywhere else |
| no check appeared for 10 minutes, or nothing settled for 12 hours | nothing to wait for |

A failed job next to a cancelled one (a matrix with fail-fast) is handed over without the cancelled one.

### After a restart

`agentTasks[…].ciRepair` in `state.json` is the whole state. *Watching* and *push* go on when the repository is open again. *Working* becomes *stopped* ("Flint closed while the agent worked"): the turn was cut off, and Flint never sends a message twice for one failure. Every change of the state is a compare-and-swap on what was read, so a Stop always wins.

## Whose decisions

- **Switching it on** and **each push** are the user's: a native dialog, no agent tool, and the commands are human decisions (`Human`): refused to every agent before any dialog.
- **The trade-off.** PRINCIPLES.md 4 says nothing goes to an AI provider without the user seeing it. Here the failed log is sent unseen. The user agrees to exactly that, for one pull request and a number of messages, in the question that switches it on; each message is in the chat, marked as Flint's.
- **Push without asking** is the user's explicit choice for one pull request, never a setting, and ends with the loop. It publishes text nobody read, and CI runs it with what the workflows hold. Therefore it is offered only while agents of tasks run in the sandbox, and applies only when the chat that worked was confined; and a commit that seems to hold a credential waits for the user: each commit of the push is looked through as before [every push](push-secrets.md), then what the files hold in the end by the wider rules of `redact.HasSecretValue` and `SecretFile`. So does one that could not be looked through. The question before every push names such a file too.
- Flint never merges, approves, re-runs or comments.

## Untrusted text

A CI log is written by whoever can make CI print. The prompt is Fix CI's (`ci_prompt.go`, in Go now so there is one): every name and log line in a fenced block declared to be data, redacted and bounded, plus the rules of the loop. Nobody should count on that text; what holds is the rest: the sandbox, the checks of the commit, the limit, and the user at the push.

## How it is built

- `internal/cirepair`: pure decisions (`Next` on a read of the checks, `Repairable` on the logs, `Signature`, the poll delay), tested as tables.
- `agenttask.CIRepair` on the task (state.json).
- `tasks_ci_repair.go`: one goroutine per loop that is on, started by the switch, by an opened folder and by a push; `cli_tasks_repair.go` the commands.
- `git.PushCommit`, `git.ChangedBetween`.

## Left out

- Review comments as input: other people's wishes are not a red check, and need a person to weigh them.
- Joint tasks (one agent in several repositories) and tasks a workflow run holds: whose turn it is there is the run's business. Refused with that reason.
- Re-running a flaky job: that spends the repository's CI minutes and hides the flake.
- Flint committing what the agent left uncommitted: which files belong to the fix is not Flint's to guess.
- Going on by itself after green: a later failure needs the switch again.
