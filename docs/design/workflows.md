# Workflows

A workflow is a repeatable way to deliver a change: a short list of steps that agents, scripts and you take in order, the same way every time. It answers "the agent skipped the plan, forgot the tests and reviewed its own code": the plan, the tests, an independent review and your approval are steps of the file, not hopes.

This document is the design. The reference is [FEATURES.md](../FEATURES.md#workflows), the guide is `site/guides/workflows.md`.

## What the user sees

- **A workflow is one Markdown file**, `.flint/workflows/<name>.md` in a repository (shared through git), in `workflows/` of the config directory (personal), or built in. Each `## Heading` is a step.
- **Run Workflow…** asks for the workflow, what to do (the task) and the agent. Flint makes one agent task (a branch and a worktree, like New Agent Task) and takes the steps in order there.
- **The run view** is one row of cards, one per step, with its state. It is the only place a run is steered from: **Approve**, **Send back…**, **Check again**, **Retry**, **Continue anyway**, **Pause**, **Stop**.
- **The Workflows panel** lists the runs, the ones that wait for you first, and the workflows. Its badge counts the runs that need you.

Nothing about a run is hidden: every agent step is an ordinary chat tab in the task's worktree, every script step is an ordinary run in the run panel, and the result is an ordinary agent task with Show diff, Merge and Create PR.

## The file

```markdown
---
description: Plan, implement, test, review, then wait for approval
---

## Plan
agent: planner

Write the plan to PLAN.md. Do not change code.

## Implement

Implement PLAN.md. Commit your work.

## Test
type: script
run: test
on-fail: Implement

## Review
type: review
on-fail: Implement

## Approve
type: gate

Check the diff and the test run.
```

A step starts at a `## Title` line. The lines right after it, up to the first empty line, are its keys; the rest is its text. Front matter has one key, `description`.

| Key | Meaning |
|---|---|
| `type` | `agent` (default), `script`, `review`, `gate` or `workflow` |
| `agent` | who takes an `agent` or `review` step; default: the agent chosen for the run |
| `model` | the model of an `agent` or `review` step: a tier (`fast`, `balanced`, `strong`) or a model name (needs `agent:`) ([Models and cost](#models-and-cost)) |
| `run` | a `script` step's run configuration, by name |
| `on-fail` | an earlier `agent` step the work goes back to when a `script` or `review` step fails |
| `workflow` | the workflow a `workflow` step runs in its place |
| `parallel` | a group name: consecutive `script` and `review` steps with the same one run at the same time ([Parallel steps](#parallel-steps)) |
| `artifacts` | files an `agent` or `script` step must leave in the worktree, comma-separated ([Artifacts](#artifacts)) |
| `if` | when an `agent`, `script` or `review` step runs: `changed <patterns>`, `not changed <patterns>`, or `<earlier step> passed`, `continued` or `skipped` ([Conditions](#conditions)) |
| `repos` | the repositories an `agent` or `review` step works in, comma-separated names, in a run across several ([The file: `repos` and `repo`](#the-file-repos-and-repo)) |
| `repo` | the repository a `script` step runs in; required when the run has several ([The file: `repos` and `repo`](#the-file-repos-and-repo)) |
| `request` | a request Flint sends itself at a `gate`, and what it expects; may stand several times ([Checks at the gate](evidence.md#checks-at-the-gate)) |
| `query` | the same for a query of a `.sql` file on a read-only connection |
| `server`, `environment` | the run configuration that serves a `gate`'s requests, and the HTTP environment they use |

| Type | What happens | Passes when |
|---|---|---|
| `agent` | A new chat in the task's worktree gets the step's text. | The agent ends with `RESULT: DONE`. |
| `script` | The run configuration runs in the worktree, in the run panel. | It exits with 0. |
| `review` | A fresh chat reviews the change (set `agent:` to use a different agent). | The reviewer ends with `RESULT: PASS`. |
| `gate` | The run waits for you. | You click Approve. |
| `workflow` | The named workflow's steps take this step's place. | They pass. |

Limits: 30 steps after sub-workflows are put in (at most 3 levels, no cycles), 64 KiB per file, 16,000 characters per step, 50 workflows per folder. The first step is an `agent` step. A workflow's file name (its name) is lowercase letters, digits and dashes, 64 characters at most; another file name is listed as a problem ("name.md: the file name must be lowercase letters, digits and dashes"). Step ids are the titles as slugs and must differ. The character rules are those of project items (no control or invisible characters). A file that breaks a rule is listed as a problem with the reason and is not offered.

## How a run moves

A run is a small state machine (`run.go`, pure and tested without Flint):

- `running`: the current step is being taken.
- `waiting`: a gate waits for you.
- `failed`: a step failed and nothing sends the work back by itself; it waits for you.
- `paused`: you paused it; the step that was running ended, the next one has not started.
- `done`, `stopped`: over.

A step that fails with `on-fail` sends the work back to that step with the reason (the end of the script's output, or the reviewer's findings), and the steps from there are taken again. This happens at most `workflows.maxAttempts` times per step (default 3); after that the run is `failed` and waits for you. An agent or review step whose turn ends without a result line is not failed at once: Flint prompts the same chat to finish (`Host.PromptStepChat`, Flint's message), at most `workflows.nudges` times per attempt (default 2, counted in the step's record and logged), and reads the next turn's end the same way; a first step taken by its task's chat is asked the same way when the task is seen finished. That bound, the usage budget (`usage.pauseOverBudget`) and Stop are what keep a loop from running away.

An agent step ends with a result line because a turn that ends is not a step that is done: an agent may end its turn with a question. `RESULT: BLOCKED`, or no result line, makes the run wait for you with the agent's last lines; you answer in that chat and then choose **Check again**: it reads the end of that chat once more (`Run.Rechecked`, with the same decision as the first evaluation, `Decide` in `outcome.go`), so DONE or PASS passes the step (it is not marked continued), a reviewer's FAIL sends the work back as usual, and BLOCKED or still no result line leaves the run failed. **Retry** starts a new chat that never saw your answer; **Continue anyway** passes the step unchecked.

**The step ends with the turn.** Flint's fixed instruction to every agent step says so (`prompt.go`, `turnRules`): Flint reads the last message when the turn ends and goes on, so the agent must not start background jobs or wait for notifications, CI or other processes, and commits what it changed before the result line. A review step is told what the reviewer policy lets it do (`reviewerRules`): read and search files, run `git diff`, `log`, `show`, `status` and `blame`, and that it need not run the tests.

What you can do, and when:

| Action | When | Effect |
|---|---|---|
| Approve | `waiting` | The gate passes. |
| Send back… (with a note) | `waiting`, `failed`, `paused` | The steps from the chosen one are taken again; the note goes to its agent. |
| Check again | `failed` at an agent or review step with a chat | The end of the step's chat is read again and judged as the first time. |
| Retry | `failed` | The failed step is taken again; in a parallel group, every step of it that did not pass. |
| Continue anyway | `failed` | The failed step counts as passed (marked continued); in a group, every failed step of it; a pause asked for earlier ends. |
| Pause / Resume | `running` / `paused` | The run stops before the next step / goes on. |
| Stop | any but `done` | The running chat's turn or script is stopped; the run is over. The agent task stays. |
| Resume (after a limit) | `paused` by a limit | The step a limit stopped is taken again; that start was not counted as an attempt. Send back and Stop work as for any paused run. |

Taking over needs no feature: the step's chat is a chat. Pause the run, work with the agent, Resume.

## Limits

A step can be stopped by a limit rather than by its work: Flint's own usage budget (`usage.pauseOverBudget`: "paused: today's budget … is spent"), or the agent's provider refusing for its quota (a subscription's usage limit, a rate limit, no credits left, "Quota exceeded"). A limit is not a failure, so it neither counts against `maxAttempts` nor sends the work back:

- **A hold.** The run is `paused` with a `hold` (`kind`: `budget` or `limit`, the reason, how many times the step was held). The step goes back to pending and its start is not counted. **Resume** takes it again. `limits.go` classifies the text (`LimitKind`): the error of a step's chat start, the error and the last 5 lines of a failed turn, a first step's task error, and and, for a finished turn without a result line, the last 5 lines read by the stricter `LimitInOutput`: only the providers' own announcements at the start of a line ("You've hit your limit", "usage limit reached", "insufficient_quota", "429 Too Many Requests", "credit balance is too low"), so an agent that worked on a rate limiter and ends with "Added the rate limit middleware" is not held. `LimitKind` is for error texts only. Only whole phrases count, so "limited", "a line limit" or "line 429" do not.
- **`workflows.fallbackAgent`.** When the step's agent reached its own limit (not Flint's budget), this agent takes the step again at once if it can start and is not the one that hit the limit. The step's record keeps the agent that took it (shown in the run view) until it passes or you send the work back. If the fallback hits a limit too, the run is held.
- **`workflows.resumeAfterMinutes`.** When above 0 (at most 720), a held run resumes by itself after that many minutes: one timer per held run, armed again from the stored time after a restart, cancelled by Resume, Stop, Remove and quitting. At most 12 automatic resumes per step; after that it waits for you. A resume into a worktree that is no longer trusted fails like any refused start.

Not done: Flint does not read when the provider's limit resets (its wording differs per agent and changes), so the wait is the one you set.

## After a restart

Quitting Flint ends the engine's wait on a step's chat (and, with the window, the agent's process), so until now a step that was running when Flint quit failed at the next start: "Flint quit while this step was running: Retry takes it again". Retry starts a **new** chat that knows nothing of the work in progress, and the user had to explain it again by hand (a Send back note "continue from where it stopped"). With `flint daemon`, restarts are routine (systemd, upgrades, reboots), and overnight runs met this on every one ([discovery, 2026-11-29](../discovery/2026-11-29-dogfooding.md)).

### What it does

At launch, a run whose **agent or review step** was running when Flint quit **continues that step's chat** instead of failing it: Flint reopens the step's own conversation with the engine's session id (the id the record already keeps, `Record.Chat`, as Open does for an agent task's chat), sends it one short message from Flint, and waits for the end of its turn as if it had never stopped. The step's attempt is **not counted again**, its chat, worktree and log are the same, and the end of that turn is judged like any other (`chatOutcome`: the result line, a limit, a failure, the artifacts).

The message (constant text, no user content, shown as from Flint like a step's prompt):

```
Flint restarted while you were working on this step. Check the state of the worktree (git status, your last changes) and continue the step from where it stopped.
End your answer with one line, exactly: "RESULT: DONE" when the step is done, or "RESULT: BLOCKED" when you cannot finish it, after saying why.
```

The second line is the step's own result-line instruction (`prompt.go`'s, so a review step gets PASS/FAIL), taken from the same function so the two never drift.

**When a step is continued** (`Run.Continuable`, pure), all of these hold; otherwise the step gets today's behaviour, with the reason in the log:

| Condition | Otherwise |
|---|---|
| `workflows.resumeInterrupted` is on (the default) | "Flint quit while this step was running: Retry takes it again" (today's text, unchanged) |
| The run is `running` and **no pause was asked for** (`!r.Paused`): a run you paused, or asked to pause, is never continued by Flint | "Flint quit while this step was running (you had asked to pause, so its chat was not continued): Retry takes it again" |
| The current step is an `agent` or `review` step, outside a parallel group | Scripts: re-run with Retry, as today. A group: every running member fails as today (`interruptedGroup`), see Not yet |
| Its record is running and has a chat (`Record.Chat != ""`) | A first step whose task never reported its chat is still followed through its task, as today (`firstStep`) |
| The step was continued fewer than 3 times in this attempt (`Record.Restarts < maxRestarts`) | "Flint restarted 3 times during this step: Retry takes it again" (a step that brings Flint down, or a crash loop, does not loop for ever) |

A run that is `paused` (by you or by a limit), `waiting` at a gate, `failed`, `done` or `stopped` has no running step and is untouched, exactly as today: a gate stays a gate, a held run keeps its timer, a run waiting between two steps is still paused with "Flint restarted: Resume to go on" (`restarted`).

**When the chat cannot be continued**, the step fails as today, with the reason the host gave (Retry, Continue anyway and Send back work as for any failed step; Check again reads the old chat if it could be opened):

- the agent's engine cannot resume a conversation (a custom ACP agent: `agentsession.ErrNoResume`, "this agent cannot resume earlier conversations");
- the conversation is gone, or the engine refuses it (the driver's error, redacted and bounded);
- the worktree is gone or not trusted (Restricted Mode), or the task was removed (the checks of `StartStepChat`);
- the message was refused: the usage budget is spent (`usage.pauseOverBudget`), or the agent's usage limit;
- the resumed turn fails at once (a session the engine opened but cannot continue): the step fails with "the step's chat could not be continued after the restart: <error>".

The log line is then "Could not continue the step's chat after the restart (<reason>): Retry takes it again" and `Run.Error` says the same. A limit is reported as a reason here, not turned into a hold: the start being refused is a resume, not an attempt (see Not yet).

**The run log says what happened**, one line each:

- at launch: "Flint restarted while this step was running: continuing its chat";
- once the chat took the message: "Continued the step's chat after the restart";
- or the failure line above.

**A run across several repositories** looks for every repository's task before anything else: a task that is gone, a worktree that is gone (`Stale`) or a task that left the lead's joint group fails the run (`Run.ReposLost`, `reposProblem`) with the reason, whatever its state (running, paused, waiting or failed), without continuing a chat and with `Attempts` kept. A run that is done or stopped is not looked at. Details: [One run across several repositories](#one-run-across-several-repositories).

### How it is built

- **`run.go`, pure.**
  - `Record.Restarts int` (`json:"restarts,omitempty"`): how many times this attempt's chat was continued after a restart. `Started` makes a fresh record, so a new attempt starts at 0. `validate.go` bounds it (0 to `maxRestarts`).
  - `(Run) Continuable() (ok bool, reason string)`: the table above, without the setting (the engine checks that).
  - `(Run) Continuing(now) Run`: the record stays running with the same `Attempts`, `Restarts++`, `Exec++` (a new execution of the same attempt: a stale completion of the old one cannot apply, and a first step leaves `byTask`, so it is followed by its chat, not by its task's state, which reads "interrupted" after a restart), logs the launch line.
  - `(Run) ContinueFailed(reason, now) Run`: the step fails like `Interrupted`, with the reason; `Attempts` unchanged. `Interrupted` keeps its text and is still what the setting off, a pause asked for, a script and a group get.
- **`lifecycle.go`.** `start` decides per stored run: `Continuable` and the setting → `Continuing`; else `Interrupted` then `restarted`, as today (a first step by task without a chat keeps today's path). After the runs are stored and saved, `start` calls `e.launchContinue(r)` for each continued run: like `launch` for one step (`track`, `wg`, `untrack`, so Close cancels it), running `continueChat` instead of `take`, without evaluating the step's condition again (it held when the step started).
- **`exec.go`.** `continueChat(ctx, r, s)` calls `Host.ContinueStepChat(ctx, task, r.memberAgent(m), rec.Chat, continueMessage(r, m), {Reviewer: kind == review})`. On error (and `ctx` not ended): `completeStep` with `limited` when `LimitKind(err)` is a limit (Flint's budget or the agent's usage limit: a hold, as `takeChat`'s `failure`, no attempt counted), else `ContinueFailed`. On success: `addChat` (Stop ends it), `withChat` when the engine forked the conversation under a new id, the "Continued" log line, then the same tail as `takeChat`: `WaitChat`, `ChatOutput`, `chatOutcome`, `withArtifacts`, `completeStep`. That tail moves out of `takeChat` into `followChat(ctx, r, s, chat)`, shared by both, so the judging is one code path. A `Failed` turn of a continued chat gets the "could not be continued" prefix.
- **`settings.go`.** `ResumeInterrupted bool` (`json:"resumeInterrupted"`), **true** in `defaultSettings` (a missing key keeps the default; `false` turns it off). Settings ▸ Workflows gets one checkbox, "Continue an agent step's chat after Flint restarts", with the setting's description; `frontend/src/features/workflows/settings.ts` (with its test) and `site/reference/_settings/workflows.md` list it.
- **`feature.Host.ContinueStepChat(ctx, taskID, agent, chat, prompt string, opts StepChatOptions) (string, error)`**, next to `StartStepChat`, with the same contract for the arguments (every one from the feature's Go code, never from the UI). It returns the chat's id (the resumed one, which may differ) or an error saying why it could not continue. `featuretest.Host` implements it: records the call, opens the chat under the same id (or `SetContinueChat`'s id, to test a fork) bound to the task, or returns `SetContinueError`'s error.
- **The app (`features_steps.go`).** `ContinueStepChat`:
  1. validates `chat` (non-empty, at most 128 bytes, no control characters: it is a stored value, checked like the engine name of `AgentChatAPI.Resume`) and the prompt (`checkStepPrompt`);
  2. finds the task and its worktree as `StartStepChat` does (`stepTask`, `chatTask`, `checkStepFolder`: gone or untrusted refuses);
  3. when the orchestration registry already knows the chat (the page or a client resumed it first), uses it as it is; else reopens it with `resumeChat` (below) on the agent ("" = the task's agent) with the step's reviewer mark on the context (`as.WithReviewer`), under `agentStartTimeout`;
  4. sends the message through `promptChat` with the step's origin (usage budget, redaction, "from Flint"), so a spent budget is the error returned with the id.
- **`chat_open.go` `resumeChat(ctx, agent, cwd, sessionID, engine)`**: what `AgentChatAPI.Resume` does after its checks (`resumeChatWith` with the definitions read now, `bindTaskChat`, `usageChats.bind`, `adoptChat`), moved into one function that both call, so a continued step's chat is adopted, counted and bound to its task exactly like a chat the user reopens (the restored tab becomes the live chat through `chat:opened`, no second tab; when the engine forks the conversation under a new id, the fork is adopted as a new tab and the old tab stays as it was, while the fork's usage and turns count for the old conversation, `usageChat.chat`). Reopening one session id is serialized (`reopenedChats`, a lock per id and the info each reopening returned): the window's `Resume` and a step's `ContinueStepChat` of one conversation at the same time attach one session, and the second gets the first's chat (a fork's id too) while it is open. The engine is "" (resolved now): the record does not keep it (see Not yet), so a defined agent whose engine changed since fails to resume and the step falls back.
- **`agents_defined.go` `resumeChatWith`** takes the session manager's path for a reviewer too (`|| as.Reviewer(ctx)`), as `startChat` does, so the mark always reaches the driver and the manager whichever `sessions.Agents` is set.
- **Nothing new in the UI beyond the checkbox**: the log lines show in the run view's log, and the step card is running as before. No new action, so no new CLI command or agent tool; `flint run show` prints the log as it does.

### Security

- **Nothing starts that was not running.** Only a step that was running when Flint quit is continued, and only in a run that was running without a pause asked for. A paused, held, waiting (gate), failed or stopped run is untouched; no gate is approved and no step is started; a run between two steps is still paused at launch. Continuing is not a new decision: the user (or the user's schedule, or an approved agent call) started that step, and the agent is asked to finish the same work.
- **The same checks as a step's start.** The worktree must exist and be trusted (Restricted Mode refuses), the task must exist, the message takes `promptChat`'s path (usage budget, redaction), and the agent is the one that took the step (`memberAgent`, the fallback agent included).
- **A reviewer stays a reviewer.** A review step's chat is reopened with `WithReviewer`: Claude Code with `--setting-sources user`, Codex with its reviewer arguments, and the approval policy answers none of its requests, as when it started. `resumeChatWith` routes a reviewer through the session manager so the mark is not lost ([The reviewer is not configured by the code it reviews](#security)).
- **The id is Flint's own.** The session id comes from the run's stored record, written by the engine from the id Flint's driver returned, never from the UI; `validRun` already bounds stored records, and `ContinueStepChat` checks the id before it reaches a driver (Claude's driver checks it is a UUID, Codex's that it is not empty). A run file edited by hand can only name a conversation of the same agent in the same trusted worktree.
- **Bounded.** At most 3 continuations per attempt (`maxRestarts`, a constant: it protects against a loop, it is not a preference); the message is a constant of a few hundred bytes.
- **The setting can turn it off**, and off is exactly today's behaviour.

### Tests

- `run_test.go`: `Continuable` for each row of the table (paused, pause asked for, waiting, held, failed, over, script, group, no chat, the restarts bound) and its reasons; `Continuing` keeps `Attempts`, bumps `Exec` and `Restarts`, leaves `byTask`, logs once; `ContinueFailed` fails with the reason and keeps `Attempts`; `Started` after continuations resets `Restarts`; `Interrupted` unchanged.
- `engine_test.go` (fake host), restarting an engine over stored runs:
  - **resume succeeds:** an agent step running with a chat → one `ContinueStepChat` call with the task, the step's agent, the stored chat id and the message; the turn ends with DONE → the step passes with `Attempts` 1 and the next step starts; the log has the launch and "Continued" lines; no `StartStepChat` call.
  - a review step → `Reviewer` set on the call; FAIL sends the work back as usual (attempts counted by the rework, not by the restart).
  - a forked id → the record's chat is the new one, and Stop ends it.
  - **resume fails:** `SetContinueError` → the run is failed with the reason in `Error` and the log, `Attempts` unchanged; Retry then starts a new chat (attempt 2).
  - the continued turn fails → the "could not be continued" reason.
  - **paused runs untouched:** a run paused by the user, a run held by a limit (its timer armed again), a run waiting at a gate → no `ContinueStepChat` call and the stored run unchanged; a running run with a pause asked for → today's failure with the pause reason, no call.
  - a script step running → today's failure, no call; a group → today's failure for each running member.
  - the setting off → today's behaviour for every case.
  - a first step by task with its chat → continued and judged by its chat (not by the task's "interrupted"); without a chat → followed by its task as today.
  - the restarts bound: a record at `maxRestarts` → today's failure with the bound's reason.
  - Close while the resume waits → nothing recorded; the next start continues again (counting it).
- `settings_test.go`: default on, `false` read, unknown types refused like the other booleans. `validate`/`state_test.go`: `restarts` bounds; a stored run without it validates.
- App (`features_steps_test.go`, with a fake driver that implements `Resumer` and records its context): continues a stored session in the task's worktree and sends the message from Flint; a driver without `Resume` → `ErrNoResume` returned; an untrusted or missing worktree, an unknown task, an invalid id → refused before any driver call; a chat the registry already has → no resume, only the message; a reviewer's resume reaches the driver with `Reviewer(ctx)` true; a spent budget → the id and the budget error; the window's resume and a step's continue at once → one driver resume, both get the chat (same id and fork); a fork → registered, adopted, usage bound to the old conversation. Engine: a continue refused by the budget or the agent's limit → a hold, attempt not counted, Resume starts a new chat. `api_agent_session_test.go` keeps passing over the shared `resumeChat`.

### Docs

`docs/FEATURES.md` (Workflows: what survives a restart, the setting), `site/guides/workflows.md` ("If Flint restarts"), `site/reference/_settings/workflows.md` (`workflows.resumeInterrupted`), and in this document the launch bullet of [How it is built](#how-it-is-built) and the `Interrupted` mention in [Parallel steps](#parallel-steps).

### Not yet

- **Parallel groups.** A group's running review members are failed as today. Continuing them means continuing some members while failing the scripts next to them in one settle; worth doing once groups are common in daemon runs.
- **Script steps** are re-run with Retry: a process does not survive its parent, and re-running it by itself could repeat side effects.
- **A hold instead of a failure** when the budget or the agent's limit refuses the message: today's failure (with the reason) is kept so a resume never looks like a new attempt; a later increment can hold the run and continue the chat on Resume.
- **Remembering the engine** a step's chat started on (`SessionInfo.Engine`, as an agent task's `Engine`): a defined agent whose default engine changed between quit and start fails to resume and falls back.
- **Agent tasks outside workflows** (a plain New Agent Task whose chat was working) are not continued by themselves; the user reopens them with Open, as today.
- **A permission question pending at quit** is not asked again; the continued turn asks anew if it needs it.

## Project items

A [project](projects.md) item can name a workflow: `workflow: bug-fix` in its front matter (with `together: true` it is one run across the item's repositories: [One run across several repositories](#one-run-across-several-repositories); without it, one run per repository, as follows). **Delegate** then makes the item's agent tasks as usual, one per repository, and a run of the workflow takes each of them:

- The route goes through `feature`, not an import (feature packages never import each other). `feature.NewAgentTask.Workflow` names the workflow; `CreateAgentTasks` (`features_tasks.go`) asks the module that takes workflows (`Instance.TaskWorkflow`, found by `feature.Set.TaskWorkflow`; none: "workflows are switched off (Settings ▸ Extensions ▸ Built-in)") to plan the run of **every** such request **before any task is made**. Planning is the same function as Run Workflow… (`checkRun`/`planRun`: the folder is in the workspace and trusted, the workflow is offered there and resolves, its agents are available) and stores the run, invisible until it has a task. The task's agent is the first step's (the item's agent is the run's).
- All or nothing: a refused request, or a task that cannot be made, drops every planned run (`PlannedWorkflow.Drop`). Once every task exists, still held from the queue, each run is bound to its task (`PlannedWorkflow.Bind`), so when Flint starts the task's chat, `TaskContext` finds the run by the task (`TaskStart.TaskID`; the run's own tasks are still found by their `workflow:<id>` origin) and answers with the first step's prompt, only for step 1's first start. `CreateJointAgentTasks` refuses a request with a workflow.
- The first message is the project's block (Projects is listed before Workflows, and `Set.TaskContext` joins in list order), then the step's block, then the item's text, which closes the step block's "===== The task =====" section: `===== Project context … ===== Your task =====`, `===== Workflow step … ===== The task =====`, the text. Every part is fenced as before.
- The item follows the **run**, not the task's turns (a task finishes a turn after every step): `feature.AgentTask.Run` (`ID`, `Workflow`, `State`, from `Instance.TaskRun`) is working while the run is `running` or `paused`, needs review when it is `done` or waits at an approval step that is the run's last (`TaskRun.AtLastStep`; an approval with steps after it leaves the item in doing),  failed when it `failed` or was `stopped`. Every change of a run's state calls `Host.TasksChanged`, so Projects reconciles at once. The panel gets `ItemView.workflow` and `TaskView.workflow`, `run`, `runState`.
- An item an agent delegated (`delegate_project_item`, [The coordinator](#the-coordinator)) carries `feature.NewAgentTask.DelegatedBy`: its run has `Origin: "agent"`, its log starts "Run started for a project item, delegated by an agent in <folder> (chat <id>), approved by you", and its script steps take `start_workflow`'s consent rule (refused, never asked, until the user ran such a workflow in that checkout). Before the user is asked, the agent's call is checked by `Instance.TaskWorkflowCheck` (`taskWorkflowCheck`: `checkRun` and that consent, planning nothing).
- Trust: the item may come from an untrusted project, but the workflow is only ever read from the built-ins, the user's personal folder or the trusted checkout the task branches from, never from the project's folder; Delegate's confirmation for an untrusted project says "The item runs the workflow …".

## Schedules

A run can start by itself at a time the user wrote into their **own** settings (`workflows.schedules`), never from a repository file:

```json
"schedules": [
  { "name": "nightly-deps", "workflow": "feature", "folder": "/abs/path/to/repo",
    "task": "Update the dependencies and fix what breaks.", "agent": "", "at": "02:30", "days": ["mon","tue","wed","thu","fri"] }
]
```

- **The fields.** At most 20 schedules. `name` is unique and has the workflow-name pattern (`^[a-z0-9][a-z0-9-]{0,63}$`: lowercase letters, digits and dashes, `textsafe.ValidSlugName`, the rule of workflow file names and of a project item's `workflow` key); `workflow` is a workflow's name; `folder` an absolute, clean path; `task` 1 to 8,000 bytes with the hidden-character rule; `agent` empty (the default agent) or an agent's name; `at` is `HH:MM`, 24 hours, local time; `days` a subset of `mon` … `sun`, empty for every day. Saving refuses a bad entry with a message that names the schedule and the field; loading drops it.
- **When.** `NextDue` (`schedule.go`, pure and table-tested) is the first time after an instant at which a schedule is due in a time zone. A time the clock skips (the spring change) is skipped to the next valid day; a time that happens twice (the autumn change) is due once, at the first.
- **The timer** (`schedule_timer.go`). One timer, armed for the earliest next due time of all schedules: at Start, after every change of the settings, and after it fired. A timer counts the time the computer is awake, so each arm is at most 3 minutes (`maxArm`): one that fires before its time arms again, and the local time zone is read again at each arm (`$TZ`, else `/etc/localtime`). No ticker. Close stops it, and nothing is armed or started after that.
- **The fingerprint** (`schedule_trust.go`). The first time the scheduler sees a schedule after it was saved or changed (Start, a change of the settings, a folder opened), it keeps in `state.json` (`workflowSchedules`, not in the settings) a hash of the schedule's entry and a fingerprint of what it runs: the resolved steps (ids, kinds, agents, run configurations, on-fail, text) and, for each script step, the launch of its run configuration as the checkout resolves it (programs, arguments, working folder, environment; `Host.RunLaunch`). When it is due and the fingerprint differs, it starts nothing: "the workflow or a run configuration it uses changed since this schedule was saved: open Settings ▸ Workflows and save the schedule again to accept it", with `ScheduleView.changed`. `API.AcceptSchedule(name)` takes the current definition; saving the schedule again does too.
- **Starting.** A due schedule starts a run through `startRun`, the path of Run Workflow… and `start_workflow`, with `Origin: "schedule:<name>"`; the run's log says "Started by the schedule <name>" and `RunView.origin` shows it. Nothing on that path asks the user; a schedule never shows a dialog (script steps without a sandbox in a checkout the user has not allowed skip it: [Sandbox](#sandbox)).
- **Skipping.** The schedule starts nothing, and keeps one line for the UI, when its folder is not an open workspace folder ("… is not open in Flint") or is not trusted ("… is in Restricted Mode"), when its previous run is not over ("the last run is still going": no overlap), when the usage budget pauses new turns (`usage.pauseOverBudget`, the budget's own message), or when the start refuses (the workflow is missing or cannot run, an agent is not available, the task cannot be made).
- **Missed times are not caught up.** When Flint was not running at the time, nothing starts later. When the computer slept through it, the timer fires late (timers do not count sleep); more than 5 minutes late, the schedule starts nothing and says "missed at …".
- **The UI.** `API.Schedules()` lists each schedule with `next` (unix seconds; 0 when it cannot start a run now: its folder is not open or not trusted), `lastRun`, `lastSkipped` and `lastAt`: what happened the last time it was due, kept in memory only (not in `state.json`). Every new outcome emits `workflows:changed`.

## Sandbox

(The private temporary folder per step, the `"off"` / `"loopback"` / `"on"` network levels, Unix sockets, pseudo-terminals and the failure hint that names the cause are designed in [script-sandbox.md](script-sandbox.md), and built.)

A script step runs a run configuration of the user's on code an agent wrote. With `workflows.sandbox: "on"`, the default (a missing or unknown value is on; only an explicit `"off"` turns it off), it runs confined, in the operating system's sandbox that extensions already run in (`internal/extensions/sandbox`; no Docker, no new dependency, works offline):

- **What a sandboxed script may do.** Read what the user can read, except the places `sandbox.ProtectedPaths` lists for extensions (SSH and GPG keys, cloud and registry credentials, `.netrc`, password stores, shell and tool history, keychains and browser profiles, Flint's own folder) and the background session host's run directory. Write only inside the task's worktree, a temporary folder of its own (`/tmp/flint-step-…`, `0700`, `TMPDIR`, `TMP` and `TEMP`, removed when the step ends), the system's temporary folders that can be granted (`$TMPDIR`, `/tmp`, and `/dev/shm` on Linux; not one that holds Flint's folder) and the folders in `workflows.sandboxWritable`, plus its terminal, and with `sandboxTerminals` the pseudo-terminals (its own, a private `devpts`, on Linux where user namespaces are allowed; elsewhere the computer's, with the user's other terminals, which the run tab says). Run any program it can read. Reach what `workflows.sandboxNetwork` allows: `"off"` nothing; `"loopback"`, the default, its own loopback (a network namespace of its own on Linux where the system allows it, else no network; `localhost` on macOS); `"on"` the Internet and Unix sockets. Unix sockets otherwise only with `sandboxLocalSockets`, which never opens the network (macOS included) and, from Linux 6.12, never reaches other programs' abstract sockets.
- **How.** `sandbox.BuildScript` is the second kind of policy next to an extension's `Build`, pure and tested on every system; launching is the extensions' (`sandbox.Command`, Flint itself as the launcher). On macOS `sandbox-exec` with a generated profile: everything stays readable except the protected places, writes are closed except the folders above. On Linux the Landlock and seccomp launcher: Landlock can only allow, so the policy lists what is readable around the protected places (every entry of `/`, and inside a folder that holds a protected place, its other entries).
- **Where it plugs in.** The engine passes `feature.RunOptions{Sandbox}` to `Host.RunConfiguration`; `featureHost.RunConfiguration` resolves the launch as before (the configuration still comes from the checkout) and wraps each command of it (`features_steps_sandbox.go`). The run tab's first line says the step is sandboxed, by what, where it may write (its temporary folder by path), what network, sockets and terminals it has, and lists what was asked for but not granted (a writable folder that does not exist, or is, holds or sits in a protected place).
- **Without it, the user's OK once per checkout.** Only after the user switched `workflows.sandbox` off, a script step runs the user's run configuration on code an agent wrote, with the user's access to the computer. So that is the user's decision, taken once per checkout like trusting a folder (`unsandboxed.go`). When a run is about to start (`planRun` after `checkRun`, the one path of Run Workflow…, `flint workflow run`, a project item's Delegate through `TaskWorkflow`, `start_workflow` and schedules) and the resolved workflow has a script step and the setting is off and the checkout (the repository root, `Run.Dir`) is not in `state.json`'s `workflowUnsandboxed` list (clean absolute paths, at most 200, the oldest dropped):
  - Run Workflow…, `flint workflow run` and Delegate ask once in the native dialog the web view cannot answer (`Host.Choose`), outside the engine's lock and one question at a time (a start that waited reads the answer): "Run scripts without a sandbox?", the folder, each script step with its resolved command line (redacted, 300 characters at most) and "These commands run on code an agent wrote, with your access to this computer. A sandbox limits them to the run's folder (Settings ▸ Workflows)." **Run without a sandbox** adds the checkout to the list; **Cancel**, the default, starts nothing: "not started: script steps need your OK to run without a sandbox, or switch the sandbox on in Settings ▸ Workflows". A Delegate that waited for its dependencies asks too (its untrusted-project question does the same).
  - `start_workflow` shows no second dialog: it is refused, before the user is asked to approve the call and again when it runs, telling the agent to ask the user to run the workflow once themselves. An agent is never the first to run scripts without a sandbox in a checkout.
  - A schedule never asks: it is skipped with "script steps here still need your OK to run without a sandbox: run this workflow once yourself, or switch the sandbox on" (`ScheduleView.lastSkipped`).
  - `Listing.unsandboxedOK` says the folder's checkout is in the list; `API.ForgetUnsandboxed(dir)` takes it out (the next start asks again). With the sandbox on and available, nothing is asked and the list is not read; on and unavailable, the step fails closed as below.
- **Fails closed.** When the sandbox is on and this system has none (another system, a kernel without Landlock, `sandbox-exec` missing or refusing), the step fails before anything starts: "the sandbox is not available here (<reason>): switch off “Run script steps in a sandbox” in Settings ▸ Workflows to run it without one (Flint asks you once per folder)" (`SANDBOX_TEXT.unavailable` in the frontend says the same). It never runs unconfined.
- **The first failure a new user meets.** With the sandbox on by default, a build that writes a cache outside the worktree (Go's `~/Library/Caches/go-build` or `~/.cache/go-build`, npm's `~/.npm`) or needs the network fails with a permission or network error. No folder is writable by default: the user adds it explicitly (`sandboxWritable`) and allows the network (`sandboxNetwork: "on"`); the docs name the common paths. To make that findable, a script step that ran sandboxed (the engine knows from the `RunOptions` it passed, not from the settings at failure time) and exited non-zero gets a hint, `sandboxHint` in `exec.go`. `featureHost.RunConfiguration` reads the end of the step's output with `sandbox.Explain` (a refused pseudo-terminal, network socket, Unix socket, host beyond its loopback, write outside the writable folders, or protected place: `RunResult.SandboxCauses`), and the hint names each cause with the setting that allows it, e.g. "It could not open a pseudo-terminal (/dev/ptmx): turn on “Pseudo-terminals in the sandbox” (workflows.sandboxTerminals) in Settings ▸ Workflows."; with no cause found: "This step ran in a sandbox: it writes only in the run's folder, its temporary folder and the folders you added, and its network is <none | its own loopback | full>. If the command needs a cache folder, the network, Unix sockets or a terminal, allow it in Settings ▸ Workflows." The network it names is the one the step actually had (`RunResult.SandboxNetwork`), not the one asked for. It follows the reason in the run's `error`; when the step's `on-fail` sends the work back by itself it goes to the log only, so the agent's feedback stays the reason and the script's output. Not for an unsandboxed step, a passed one, a stopped one or one that did not start.
- **What it is not.** It confines the script step's processes only: agent steps (the agent CLIs and what they run) are not sandboxed by this setting, but by `agentTasks.sandbox` ([agent-sandbox.md](agent-sandbox.md)). A build that writes a global cache (Go's build cache, npm's) needs that folder in `sandboxWritable`. On macOS, `sandbox-exec` is deprecated by Apple but present and used by the system's own tools, the same caveat as for extensions; system services (Mach, XPC) stay reachable there, so a script can still ask another program to act (open a URL, say). On Linux, `/proc` stays readable (the user's other processes' command lines), the folders that hold a protected place (the home folder, `~/.config`) cannot be listed though what is in them can be read, files and folders created there after the step started cannot be read by it, and an older kernel closes less (the run tab lists the gaps: without seccomp, or before Linux 6.7, the network stays open). Landlock's own network rules filter TCP by port, never by address, and see neither UDP nor (before ABI 9) a connection to a Unix socket by path: that is why `"loopback"` is a network namespace and Unix sockets are a switch of their own. On macOS `"loopback"` is the computer's `localhost`, with every service listening there.

## The coordinator

An agent can start and steer runs, never approve them, and (with the Projects feature) delegate a project's ready items. Five tools on Flint's MCP server (`agenttools.go`, `agentsteer.go`), offered only while the server and **Settings ▸ Agent Context ▸ Actions ▸ Run and steer workflows** (`mcpServer.actions.workflows`, off by default) are on and the chat's folder is trusted; unknown arguments are refused:

| Tool | Acts | What |
|---|---|---|
| `list_workflows {}` | no | The workflows the folder offers: name, source, description, steps with kinds. |
| `get_workflow_runs {run?}` | no | The runs the caller reaches, newest first: id, workflow, title, state, the current step, the hold, the error, what the agent may ask for, the last 5 log lines; text redacted (`internal/redact`) and bounded (60 KB). |
| `wait_for_workflow_run {run, timeoutSeconds?}` | no | Blocks without polling (`engine.waitRun`, woken by every change) until the run needs the user, is paused or is over; capped by `orchestration.maxWaitSeconds` and the MCP server's cap on a call, like `wait_for_agent`. |
| `start_workflow {workflow, task, agent?}` | yes | Starts a run in the caller's folder through `startRun`, the path of Run Workflow…. Its `Plan` shows the workflow, its steps, the agents, the folder and the first 600 characters of the task. The run has `Origin: "agent"` and its log says which chat in which folder started it, approved by the user. One chat starts at most 10 runs (by `mcpserver.CallerFrom`). |
| `steer_workflow_run {run, action, step?, note?}` | yes | `action` is `pause`, `resume`, `retry`, `send_back` (with `step` and an optional `note`) or `stop`, and nothing else. The log says it was asked by an agent and approved. |

- **No approval, no "Continue anyway".** Approving a gate and continuing past a failed step are the user's decisions and the point of a gate: `steer_workflow_run` refuses them ("only the user can approve …: tell the user"), and nothing in the tools' files names `Approve` or `Skip` (`TestNoToolReachesApproveOrSkip` checks the source of the workflow tools, `taskrun.go`, Projects' agent tools with `delegate.go`, and `feature.go`, and every tool with every such action; `TestNoToolReachesApproveOrSkipAcrossProjects` does the same through the project scope).
- **Every acting call needs the user's yes to that one call**, as `add_project_item` does (`mcpserver.Tool.Acts`: no "always allow", no approval policy answers it, a native dialog when the agent did not ask in the chat). What runs after the yes checks everything again.
- **Scope.** A chat reaches the runs whose checkout (`Run.Dir`) is its folder (its token's workspace folder) or inside it, or the repository its folder is in. **The project scope:** a chat in a workspace folder (not an agent task's worktree) also reaches the runs whose agent task is linked to an item of a project its folder is in (the project's folder is that folder or inside it, or the folder's checkout is one of the project's repositories) and whose folder is trusted, wherever their repository is: `Host.FolderProjects`, answered by Projects (`Instance.FolderProjects`), gives the items' task ids, and `toolCaller.reaches` takes them. Others are not listed, waited for or steered ("no workflow run … in this folder or of its projects' items"). `start_workflow` starts only from a workspace folder, never from an agent task's worktree.
- **No recursion.** A chat that is a step of a run is refused every workflow tool ("a workflow step cannot start or steer workflows"): its task's origin is a run's, it is the chat of a run's step, or it works in the worktree of a run's task (a project item's run has the project's origin; the worktree tells). So a run cannot un-pause or stop itself and a step cannot start workflows.
- **Delegating items.** Above several repositories the coordinator hands out a project's ready items with the Projects feature's `delegate_project_item {project?, item}` (acts; Settings ▸ Agent Context ▸ Actions ▸ **Delegate project items**, `mcpServer.actions.delegate`, off by default): the same function as the Delegate click, every check included, with the user's yes to each call. An agent can delegate a ready item only when "Delegate project items" is on, only with the user's yes to that one call, never an item that waits for others, never from a project whose folder is untrusted, and never from inside handed-out work (an agent task's chat or worktree, or a workflow step). At most 10 per chat ([projects.md](projects.md#delegating-delegate_project_item)). `get_project` shows each item's runs ("bug-fix · waiting for the user's approval").
- **Coordinate with Agent…** (`API.CoordinatePrompt(dir, goal)`) returns the text for a chat's draft (the user sends it), `toolOn` ("Run and steer workflows") and `delegateOn` ("Delegate project items"). When the folder is in a Flint project (`Host.FolderProjects`): read the project with `get_project`, delegate READY items with `delegate_project_item` one at a time (each needs the user's yes; never an item that waits), start plain runs with `start_workflow` only for work that is not an item, wait with `wait_for_workflow_run`, tell the user plainly when a run waits for approval and never try to approve or continue it, stop when the user says so. Otherwise: list the workflows, start runs for the goal, wait, the same rules. The goal is 1 to 2,000 characters with the hidden-character rule; the folder must be trusted; project names in it are one line, at most 80 bytes each, at most 10.

## Command line

Everything the Workflows panel and the run view do is also a command ([site/reference/cli.md](../../site/reference/cli.md)), declared in `cli.go` (`Instance.CLI`) and calling the same functions as the bound API:

- `flint workflow list | show <name> | new <name> | run <name> --task <text> [--agent <a>] | coordinate --goal <text>` work in the folder of `--folder` or the current directory, checked like the UI's (`workspaceDir`, trust). `--task-file <path|->` reads the task from a file or standard input in the client.
- `flint run list | show | wait | approve | send-back --step <s> [--note <text>] | check | retry | continue | pause | resume | stop | remove <run>`: one scheme, `workflow` for definitions and starts, `run` for runs. `run wait` is `wait_for_workflow_run`'s wait (`engine.waitRun` with `settled`, no polling) without its cap: it ends when the run needs the user (exit 3: waiting for approval, failed, paused by the user, or paused by a limit that does not resume by itself), is done (0), stopped or removed (1), after `--timeout` (4), or when the client goes away. A run paused by a limit that resumes by itself keeps it waiting (`waitDone`). Every command has `--json` with the run view (`RunView`; `run wait` wraps it as `{timedOut, run}`).
- **A step that waits for a permission answer.** The session manager keeps every permission question it shows until it is answered or its turn ends ([unattended-runs.md](unattended-runs.md), part 2). A running step whose chat has one carries it in `StepView.question` (`Host.ChatQuestions`, redacted and bounded): the run tab shows "Waiting for your answer" on its card with the tool call and its one-time options as buttons, the Workflows panel counts the run as needing you (`needsYou`), and `flint run show` adds "Waiting for an answer in chat 7c1e0a92: Run: npm install (flint chat allow|deny 7c1e0a92 toolu_01)". `flint chat questions | allow | deny` list and answer it (a human only).
- A run the command line starts is the user's, like Run Workflow…; there is no origin or log line of its own. Like Run Workflow…, `workflow run` may ask in Flint first: the first script steps without a sandbox in a checkout ([Sandbox](#sandbox)).
- **Your decisions are asked in Flint.** `run approve` and `run continue` are human decisions (`cli.Command.Human`, `clidecide.go`): whoever runs them, a person in a terminal included, Flint asks first in its own native dialog, which the web view cannot answer ("Approve this step?" / "Continue past the failed step?", the run, the workflow, the step and the process that asked; Cancel the default), and decides only after a yes for the same run at the same step and attempt; otherwise `flint: not approved in Flint`, exit 1. **That dialog is what protects an approval step on this path.** As a second line, commands that act (start, approve, send back, check, retry, continue, pause, resume, stop, remove, new) are refused, before any dialog, when the process that sent them descends from an agent Flint runs, from a workflow step's chat or script, or from an agent CLI anywhere, or does not come from a terminal (no controlling terminal, or it left the session it was started in) ([ARCHITECTURE.md, "Command-line socket"](../ARCHITECTURE.md#command-line-socket)). Ancestry can be hidden (a program that gives itself a new terminal, a running `tmux` server), so that check alone would not protect a decision. Reading (`list`, `show`, `wait`, `coordinate`) works for agents.

## How it is built

`internal/features/workflows`, a feature module like Projects:

- `format.go`: the file format, pure. `load.go`: the three folders, project over personal over built-in, as for prompts.
- `run.go`: the run and its transitions, pure. `prompt.go`: the text an agent step gets.
- `engine.go`: takes the steps through `feature.Host`. `api.go`: the bound service. `state.go`: the `workflowRuns` key of `state.json`; `unsandboxed.go`: the `workflowUnsandboxed` key and the question.

The engine uses the paths Flint already has, through narrow additions to `feature.Host` (and `Host.TasksChanged`, which a run's change of state calls so the tasks' views and Projects follow it):

- The run's agent task is made with `CreateAgentTasks`, so the branch, the worktree, the queue (`agentTasks.maxParallel`), trust and the budget pause are those of New Agent Task. The first step's chat is the task's own first chat: Flint asks `TaskContext` when it starts, and the engine answers with the step's text.
- `StartStepChat(task, agent, prompt, opts)` opens a later step's chat in the task's worktree through `openChat`, the one place a chat is opened; the prompt takes `promptChat`'s path (usage budget, redaction, shown as "from Flint"). A review step's chat is started with `opts.Reviewer` ([Security](#security)).
- `Instance.TaskChatStarted(start, chat)` tells the engine which chat Flint opened for the task's start, after it registered and before its first message: that is the first step's chat (its record), whose last lines are the step's result and which Stop ends, never "the task's latest chat", which could be one the agent or the user opened in the worktree. `Instance.TaskStartCheck(start)` lets the engine refuse the start of the task of a run that is over, removed or unknown: the queue, Start now, a feature's create and a restart take the task off the queue without a chat ("its workflow run was stopped" in the log).
- `WaitChat(chat)` blocks until the chat's turn ended (the orchestration registry's wait, no polling); `ChatOutput(chat, lines)` reads its last lines, redacted.
- `StopChat(chat)` ends a chat. Stop ends every chat the run's steps opened that is still open, not only the running one.
- `RunConfiguration(task, name, opts)` runs a run configuration in the task's worktree and waits for it; `opts.Sandbox` confines it ([Sandbox](#sandbox)); `RunResult.Changed` lists what the script changed of what later steps run ([Security](#security)). `RunLaunch(checkout, name)` resolves a configuration without running it, with the same checks, for what the user sees and for a schedule's fingerprint; `ScriptSandbox()` says whether this system has the sandbox.
- **One change per transition.** A change that leaves the run with a step to start applies `Started` in the same change (`engine.change`), so a step's end and the next step's start (or the wait at an approval step) are saved and told to the UI once; after Close nothing starts. At launch a stored run is validated (`validate.go`: kinds, ids, names, agents, records, bounds) and dropped when it does not validate, and a run that would start a step at once (Flint quit between two steps) is paused: "Flint restarted: Resume to go on". An agent or review step that was running is continued in its own chat ([After a restart](#after-a-restart), `launchContinue`); any other running step fails (`Interrupted`).
- `BudgetPause()` says whether the usage budget pauses new turns now, which a schedule asks before it starts a run.

## Security

- **Trust.** Repository workflows are read only from trusted folders; in Restricted Mode they are counted and not offered. A run starts only from a trusted checkout, and a step never starts in an untrusted worktree.
- **Who starts things.** A run starts on the user's click (Run Workflow…, or Delegate of a project item that names a workflow), on a schedule the user wrote in their own settings, or on an agent's `start_workflow` or `delegate_project_item` call the user approved for that one call. Opening a folder starts nothing.
- **Agents steer, the user approves.** Agent tools are off by default, offered only in trusted folders, each acting call needs the user's yes to that call, a chat reaches only its folder's runs and, from a workspace folder, those of the items of the trusted projects it is in, at most 10 starts and 10 delegations per chat, and a step of a run or an agent task's chat or worktree gets no delegation and no project scope (a step gets none of the tools). No tool can approve a gate, continue past a failed step or check it again.
- **Delegation is the user's click, approved per call.** `delegate_project_item` runs Delegate's own function with every check: never an item that waits, never from an untrusted project, never from inside handed-out work, script steps without a sandbox only where the user already allowed them; its runs are marked as the agent's (`Origin: "agent"`, the log).
- **A project names, it does not define.** An item's `workflow` is a name; the steps come from the built-ins, the user's folder or the trusted checkout, never from the project's folder, which may be untrusted.
- **The definition is frozen at the start.** The steps are copied into the run. An agent that edits `.flint/workflows` in its worktree changes nothing about the run it is part of.
- **What a script step runs.** A `script` step names a run configuration, and only that entry comes from the checkout the run was started from (never from the task's worktree), so an agent cannot rename or rewrite the command line a later step runs. **What that command runs is the agent's code**: the package's scripts, the Makefile, the tests, the program built from the worktree, even which package manager runs (`npm`, `pnpm`, `yarn`, `bun` are picked by the worktree's lock file). Without the sandbox that code runs with your rights: it can read your keys and credentials and use the network. So Run Workflow… (`StepView.command`, `Listing.sandbox`) and the confirmation of `start_workflow` show each script step's run configuration, its command line and whether the sandbox confines it. The sandbox is on by default, so the script reads no keys, credentials, history or Flint's folder, writes only its worktree, its own and the shared temporary folders and the folders you add, and reaches only its own loopback unless you allow more; builds and tests that need a global cache or the network fail until the user adds the folder or allows the network ([Sandbox](#sandbox)). Running script steps without the sandbox needs the user to switch it off, and is then the user's explicit decision, asked once per checkout in a native dialog, never taken by an agent's call or a schedule. Agent steps are not sandboxed by this setting.
- **A script cannot plant what later steps run.** In the worktree a later agent step (or the reviewer) runs `.claude`'s settings and hooks, reads `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md`, `AGENTS.override.md`, `.mcp.json`, `.codex`'s configuration, and git follows the worktree's `.git` file; `.flint`, `.vscode` and `.idea` hold more of the same (`sandbox.WorktreeProtected`). On macOS the sandbox profile denies writing, creating, renaming or removing them at the worktree's top, in any letter case (`Policy.DenyWrite`, after the worktree's write allowance). Landlock cannot deny inside an allowed folder, so on every system, sandboxed or not, Flint takes a fingerprint of them before the script (kind, permissions, link target, content hash up to 1 MiB per file and 16 MiB in all, then size and inode change time; more than 4,096 entries cannot be checked and the step fails before it runs) and compares it after: any change stops the run, "the script changed <path>, which later steps would run: the run stopped", with no rework. Not covered: the same names deeper in the tree (a nested `CLAUDE.md`, which Claude Code reads when it works in that folder) and everything else the next agent reads as code.
- **The reviewer is not configured by the code it reviews.** A review step's chat runs in the implementer's worktree, so it starts as a reviewer's (`feature.StepChatOptions.Reviewer`, `agentsession.WithReviewer`): Claude Code with `--setting-sources user` (no project `.claude` settings or hooks and no project `CLAUDE.md`, as in Restricted Mode), Codex with `project_doc_max_bytes=0` (no `AGENTS.md`; Codex has no switch for a project's `.codex/config.toml`, which it reads only for a project trusted in Codex itself), both without the user's extra arguments; a custom ACP agent has no such switch and starts as usual. Its engine runs under `agentsession.ReviewerProfile` (read only, no shell, the default permission mode or Codex's `read-only` sandbox with `untrusted` approvals, deny rules for `.git` and secret files), and the approval policy answers none of its requests: Flint answers them itself with a fixed read-only policy ([unattended-runs.md](unattended-runs.md), part 1). Reads and searches inside the worktree (never in `.git`, never a secret file, never outside) and Flint's review tools (`review_status`, `review_diff`, `review_log`, `review_show`, `review_blame`: Flint runs a hardened git for it in the verified worktree, see [unattended-runs.md](unattended-runs.md), "Review tools") are allowed once; every command, git included, and everything else is refused at once with a reason the reviewer reads, so a review needs nobody at the screen. Running the tests is not the reviewer's: a `script` step does that in its sandbox. `workflows.reviewerAsks` (off) brings back the old behaviour, where the user answers every request. A reviewer does not run on Codex, which runs the commands it considers read-only without asking Flint: the session manager refuses it whichever name led there (directly, a defined agent's engine, the fallback agent) unless `workflows.codexReview` is `"allow"` ([unattended-runs.md](unattended-runs.md), "Codex reviewers").
- **No new way to run a command.** A workflow file cannot hold a command line, an environment, a tool or a permission: only names of agents and run configurations the user already has.
- **Text is bounded and fenced.** What goes to an agent (the task, the step, feedback from a failed step) is redacted, bounded, and a line that starts with `=====` is quoted, so a script's output or a reviewer's finding cannot close Flint's block and open its own.
- **Approval policy is unchanged, except for the reviewer.** A step's chat asks for permission like any chat; a reviewer's is answered by the reviewer policy (or, with `workflows.reviewerAsks`, asks for everything). A workflow grants nothing. An agent's edit in `.flint` (workflows, run configurations, agents, roles, prompts) asks, like one in `.git`, `.claude`, `.codex`, `.vscode` or `.idea`.
- **Stop stops.** Stop ends the running script and every chat the run opened that is still open, the first step's included (by the id Flint reported when it opened it), and a queued task of a run that is over never starts an agent, also after a restart.
- **Schedules are the user's, and run what the user saved.** They live only in the user's settings, start only in an open, trusted workspace folder, never overlap with their own previous run, respect the usage budget and never ask anything (script steps without a sandbox only where the user already said yes). A repository's workflow file overrides a built-in or personal one and the checkout's `.flint/run.json` says what a script runs, so a schedule runs only the definition it was saved with ([Schedules](#schedules)).
- **Bounded.** 30 steps, `maxAttempts` per step, 12 automatic resumes per step after a limit, 100 runs kept, 200 log entries per run, 20 schedules (8,000 bytes of task each), 10 writable folders for the sandbox, 200 checkouts allowed to run scripts without it.

## Parallel steps, artifacts and conditions

Three optional keys of a step (and `repos`/`repo`, see [One run across several repositories](#one-run-across-several-repositories)): `parallel` (consecutive steps that run at the same time), `artifacts` (files a step must leave), `if` (a step that runs only when a condition holds). The key table of [The file](#the-file), the action table of [How a run moves](#how-a-run-moves) and [FEATURES.md](../FEATURES.md#workflows) list them; this section is how they work. Code: `keys.go` (format), `group.go` (a group's transitions), `artifacts.go`, `condition.go`, `match.go`.

**Backward compatible by construction.** Every new key is optional and has no default effect: a file without them parses to the same `Step` values (the new fields empty and left out of JSON with `omitempty`), a run without them takes exactly the transitions it takes today (a step outside a group is a group of one), the built-ins are not changed, a stored run without the new fields validates and resumes as before, and a schedule's fingerprint hashes the new fields only when they are set, so the fingerprints of existing schedules stay the same and no schedule says "changed" after the update. Format, run and fingerprint tests pin all of this: every existing test passes (four of them compare steps and records with `reflect.DeepEqual` instead of `==`, since a step now holds a slice), and `compat_test.go` runs the built-ins and the example of [The file](#the-file) through `Parse`, `Resolve`, a full run with a rework and the user's actions, comparing a hash of every step, prompt and run state with the one taken before the change.

### What the user writes

```markdown
## Plan
artifacts: PLAN.md

Write the plan to PLAN.md. Do not change code.

## Implement

Implement PLAN.md. Commit your work.

## Test
type: script
run: test
parallel: checks
artifacts: reports/junit.xml
on-fail: Implement

## Lint
type: script
run: lint
parallel: checks
on-fail: Implement

## Review
type: review
parallel: checks
on-fail: Implement

## Docs review
type: review
if: changed docs/**, *.md
on-fail: Implement

## Second look
type: review
if: Test continued

## Approve
type: gate
```

| Key | Steps | Meaning |
|---|---|---|
| `parallel` | `script`, `review` | A group name (made a slug like a title). Consecutive steps with the same name run at the same time. |
| `artifacts` | `agent`, `script` | Files the step must leave in the worktree, comma-separated paths relative to its top. |
| `if` | `agent`, `script`, `review` (not the first step) | `changed <patterns>`, `not changed <patterns>`, or `<earlier step> passed`, `continued` or `skipped`. |
| `repos` | `agent`, `review` (not the first step) | Repository names, comma-separated, 1 to 10 ([One run across several repositories](#one-run-across-several-repositories)). |
| `repo` | `script` | One repository name; required when the run has several. The same `run` may stand twice in a group with different `repo`. |

A key given to a step kind it is not for is refused like `run` on an agent step today ("a gate step has no if"), so a typo never changes what runs silently.

### Parallel steps

**The rule of the format.** Steps with the same `parallel` name form a group; they must stand next to each other ("the steps of the group \"checks\" must stand next to each other"), a group has 2 to 6 steps ("a group needs at least two steps": a lone `parallel` is a mistake, not a no-op), and two groups have different names. Members are `script` and `review` steps only:

- An `agent` step is refused ("agent steps run one at a time: they would edit the same worktree"). One worktree has one writer; parallel agents need worktrees of their own and a merge (Not yet).
- A `gate` is refused: a gate waits for you alone, and never next to work that goes on without you.
- A `workflow` step is refused; a sub-workflow's own groups keep working when it is put in (their names are prefixed with the naming step's id, like ids and `on-fail`), so a group never spans the edge of a sub-workflow.
- Two scripts of one group may not name the same run configuration ("two steps of the group run test"): the same command twice at once in one worktree is never meant, and the two would write the same outputs.
- Each member keeps its own `on-fail` (an earlier agent step, as today; the steps before a group are the only candidates since agent steps are never members). Members count against the 30 steps.

**How a group runs.** `Run.Current` points at the group's first member; `Run.group(i)` returns the half-open range of the group step `i` is in (one step for a step without `parallel`). Every step outside a group behaves as today, because a group of one is today's step.

- `Started` starts every pending member of the current group in one change: each record goes running and gets `Record.Exec`, the run's `Exec` of that start (bumped once per member). `launch` takes each member in its own goroutine. A completion applies only while its member's record is running with that `Exec` (`complete(id, member, exec, …)`), so a member restarted by the fallback agent never makes its siblings' completions stale, and a stored record without `Exec` (an older run) is never running after a restart anyway (`Interrupted`; a group's members are failed, not continued: [After a restart](#after-a-restart)).
- The engine's `execution` for a run holds one context and the set of member starts in flight: `track` adds one, `untrack` removes one and cancels the context when none is left; Stop and Close cancel it for all members.
- `Ended(member, outcome)` marks the member's record (done, failed, or back to pending for a limit, with its output) and changes nothing else while another member still runs. A failing member does not stop its siblings: their results are part of what the work gets back, and a script half-way is not worth killing.
- When no member runs any more, `settle` decides for the group, in this order:
  1. **A hard failure waits for you.** Some member failed without rework (a reviewer's BLOCKED or no verdict, a script stopped in its tab or that could not start, a failure with no `on-fail`, or one whose attempts reached `maxAttempts`): the run is `failed` and its `Error` names each failed member with its reason ("2 of 3 steps failed: Test: it exited with code 1 · Review: the review found problems").
  2. **Rework goes to the earliest target.** Every failed member has `on-fail` and attempts left: the work goes back to the earliest of their `on-fail` steps (everything after it is taken again anyway, the whole group included), and `Feedback` joins each failed member's "The step %q failed: …" and its output, each part cut to an equal share of the stored bound, so the agent sees every finding at once.
  3. **A limit holds the group.** No member failed and a member was stopped by a limit (with no fallback): the run is held as today (`Hold`, the count being the member's), the members that passed keep their result, and **Resume** starts only the members that did not pass.
  4. **Otherwise the group passed** (every member done, or not run by its condition) and the run advances past the group's last member: done, paused if a pause was asked for, or the next step.
- **The user's actions on a group:** **Retry** starts the members that did not pass (failed or pending) again, keeping the feedback; the passed ones keep their result, since nothing changed the code in between. **Continue anyway** passes every failed member (each marked continued) and goes on; the command line's dialog names them ("Continue past the failed steps Test, Lint?"). **Check again** reads every failed review member's chat again and settles once more. **Send back** to a member of the current group means its first member. **Pause** while a group runs holds the run after the group settles. **Stop** fails every running member, cancels the scripts and stops every chat.
- **The fallback agent** after a member's own usage limit restarts that member at once, as for a step today; while a pause was asked for, the member gets the fallback agent and stays pending, and the group settles as a plain pause (no `Hold`), as `Fallback` does outside a group. A hold would be wrong here: nothing limits the fallback agent, so there is nothing to wait for, and `workflows.resumeAfterMinutes` would resume the run by itself, undoing the pause you asked for. **Resume** takes the member with the fallback agent. A member the fallback agent takes again while its siblings still run keeps its condition (it held when the group started).
- **What a member's record keeps.** While a group runs, a member's failure is kept on its record (`Record.Reason`, `Record.Rework`) and a limit that stopped it (`Record.Limit`, the member pending), because the group decides only once none runs; outside a group these stay empty and `Run.Error` and `Run.Hold` say it as before.
- **Prompts.** `stepList` joins the members of a group with " + " instead of " · " ("4. Test (script) + 5. Lint (script) + 6. Review (now)"), and a review member's prompt adds one line: "Other steps run in this folder at the same time as this one (Test, Lint): files may change while you read." `TaskRun.AtLastStep` looks at the end of the current group.
- **Host.** Nothing new: several `StartStepChat` and `RunConfiguration` calls for one task at once, each with its own chat or run tab. The implementation checks that two run tabs of one task's different configurations run side by side and that `RunConfiguration`'s fingerprint is taken per call (each run's window is checked on its own, so a change at any moment of the group falls in at least one member's window).

### Artifacts

**The rule of the format.** `artifacts: PLAN.md, reports/junit.xml`: at most 8 paths per step, each relative to the worktree's top with `/` between folders, no empty, `.` or `..` part, no leading `/`, no `\`, no comma (the separator), not `.git` or inside it, at most 200 bytes, with the character rules of titles. Only `agent` and `script` steps: a reviewer does not change files, and a gate is yours. No patterns in this version: a step names the files it must leave.

**The check.** When a step that declares artifacts would pass (`RESULT: DONE`, exit 0), the engine checks each file before it passes it, outside the lock, in the task's worktree (`Host.AgentTasks` gives its folder): opened through `os.OpenRoot(worktree)`, so a path that leaves the worktree, also through a link in a folder on the way, is refused; the file itself must not be a link, must be a regular file, not empty, and at most `workflows.artifactMaxKiB` (default 1024, 1 to 16384). The step fails otherwise, with the reason naming the file: "the step did not leave PLAN.md", "PLAN.md is empty", "PLAN.md is a link: an artifact must be a file in the worktree", "reports/junit.xml is larger than 1024 KiB (workflows.artifactMaxKiB)".

- A **script** step that misses an artifact fails like a non-zero exit: with `on-fail`, the work goes back with that reason and the script's output.
- An **agent** step that misses one waits for you, and its `Feedback` says what is missing, so **Retry** starts a chat that is told; **Check again** reads the end of the chat again and checks the files again (you may have asked the agent in its chat to write the file).

**Kept with the run.** A step that passed its check has its files copied, for its latest attempt, to `<config dir>/workflow-artifacts/<run id>/<step id>/<n>` (`n` the path's place in its list; folders 0700, files 0600, a temporary file and a rename), copied from the file the check opened. `Record.Artifacts` lists `{path, size, sha256, kept}`. A run keeps at most 32 MiB of copies (a constant: it bounds what 100 runs keep); a file over what is left is not kept (`kept: false`, "not kept: a run keeps at most 32 MiB") and the step still passes. Members of a group that end at the same time share the bound: each copy's bytes are reserved under the engine's lock before it is written (what other records keep and what is reserved count), and the reservation ends once the step's end is recorded; the transition that records the files marks any copy past the bound not kept too. A stored run is never dropped over the sum: Start marks the copies past it not kept, in step order. The copies are removed with the run (Remove, and the pruning to 100 runs), and at Start every folder there that names no stored run is removed. They are a record for you, not an input of the run: a later step reads the file in the worktree, which may have changed since.

**Named in its own prompt and later ones.** The step's own prompt says which files to leave ("Before you end, leave these files in this folder (Flint checks them): PLAN.md."). A step's prompt gets, after the intro, a block "===== Files earlier steps left =====" listing each passed step's artifacts: "- PLAN.md (from Plan)". Only names: Flint never puts a file's content in a prompt; the agent reads it in the worktree.

**Seen in the run tab and from the command line.** `StepView.artifacts` are the declared paths, `StepView.kept` the record's (`ArtifactView{path, size, kept, note}`). `API.Artifact(run, step, path)` returns the kept copy of a path the record lists (nothing else; text up to 1 MiB with `cut`, or `binary` with the size), shown as plain text in the step's detail; **Open in worktree** opens the worktree's file in the editor while the worktree exists. `flint run artifact <run> --step <s> --path <p>` writes the kept copy to standard output (a reading command: agents may use it, as `run show`); `run show --json` and `get_workflow_runs` list the artifacts with the step.

**A script step's whole output** is kept in the same folder and the same 32 MiB per run, with the failures recognised in it: [script-output.md](script-output.md).

### Conditions

**The rule of the format.** One `if` per step, one of:

- `if: changed <pattern>, <pattern>…` (at most 10 patterns, each at most 200 bytes): the step runs when a changed file matches one of them. `not changed …` runs it when none does. Patterns follow `.gitignore`'s simple part: `*` and `?` within a name, `**` across folders, a pattern without `/` matches a name in any folder (`*.md`), one with `/` matches from the top (`docs/**`). No `!`, `[…]` or `\` (refused, so a pattern means what it reads). The matcher is ours, pure and table-tested (`match.go`), about fifty lines.
- `if: <step> passed`, `continued` or `skipped`, optionally with `not` before the step: `<step>` is the title or id of an **earlier** step that is not in the same group (any kind; for a gate, `passed` is approved). `passed` means it passed by its own result (DONE, PASS, exit 0, your approval), `continued` that you chose Continue anyway, `skipped` that its own condition did not hold. After `Resolve` the step's id is prefixed like `on-fail`. When the condition is read, every earlier step is done (a send-back resets the target and everything after it), so the answer is always defined.
- Not on a `gate` ("a gate always waits for you": no work of an agent decides whether you are asked), not on a `workflow` step (Not yet), not on the first step (it is the task's own first chat).

**When it is read.** Each time the step is started, so after a send-back it is read again on the new work. The start is a step start as today (record running, `Exec`), and the condition is read before the step is taken: the step outcome conditions from the run, a `changed` condition from git. Outside a group the step's goroutine reads it first; for a group, the conditions of every member are read once, together, before any member is taken (one read of the changed files), so a sibling's script never changes what a member's condition sees. Matching is linear in the pattern's parts times the path's (consecutive `**` fold into one, dynamic programming over both), and Stop ends a long read between paths. When it does not hold, `NotRun(member, why)` marks the record done with `NotRun` and the reason as its output ("no changed file matches docs/**, *.md"), takes back the counted attempt (as a limit's `unstarted` does), checks no artifacts, and the run (or the group, for which it counts as passed) goes on. The log says "Skipped Docs review: no changed file matches docs/**, *.md".

**What changed.** The task's worktree against its merge base with the task's base branch (`AgentTask.Base`): commits, uncommitted edits and untracked files that are not ignored, a deleted file and both names of a rename included. A new `git.Repo.ChangedPaths(ctx, base, max)` (`internal/git/changed.go`, its own file: `diff --name-only -z --no-renames --no-ext-diff <merge base> --` and `ls-files --others --exclude-standard -z`, through the package's safe configuration), at most 20,000 paths. **When Flint cannot tell, the step runs**: no worktree, no merge base, a git error or more paths than that runs the step, with a log line saying why ("could not tell which files changed (…): the step runs"). A condition can only ever leave out a step on an answer Flint is sure of.

### UI

- **The diagram and the run tab** (`StepFlow.tsx`, `flowLayout.ts`, `stepLook.ts`, `StepDetail.tsx`, pure helpers in `workflows.ts`): a group is one column of stacked cards under a label "At the same time" with the group's name; `flowLayout` counts columns, not steps, so a row's width and the vertical stepper's switch follow; in the vertical stepper the members are indented under the label. The arrow keys still move through the steps in their order. A card shows "if changed docs/**" or "if Test continued" and "leaves PLAN.md"; in a run a step not run by its condition shows a muted "Skipped" state with its reason, and a failed group marks each failed member. The step detail lists the declared files and, after the step, each kept file with its size, **Show** (the kept copy, plain text in the detail; never rendered as HTML) and **Open in worktree**. The Run Workflow… preview and the Workflow diagram tab use the same component, so they show it too.
- **Settings ▸ Workflows** gains "Largest file a step may leave (KiB)" (`workflows.artifactMaxKiB`).
- **The guide** (`site/guides/workflows.md`) gets three sections: "Run checks at the same time", "Ask a step for a file", "Run a step only when it is needed" (with the warning below on `changed` conditions on checks). `docs/FEATURES.md` gets the keys; `site/why-flint.md` keeps only "across several repositories" in its reason to choose another tool; `docs/ARCHITECTURE.md` lists `workflow-artifacts/`.

### Security

- **Still names, not commands.** The new keys hold a group name, paths, patterns and step titles. A path is only ever read by Flint, inside the worktree, through `os.OpenRoot`, never through a link, bounded; Flint executes nothing because of a key, and no key reaches a command line (patterns are matched in Go; git gets fixed arguments, the merge base as a hash and the base as `refs/heads/…`).
- **Gates and decisions are unchanged.** A gate cannot be in a group or have a condition, so it always waits for you, alone. Approving and Continue anyway stay the user's on every path (`steer_workflow_run` refuses them, `run continue` asks in Flint's dialog, which names every failed member); `TestNoToolReachesApproveOrSkip` keeps covering the files. A condition never passes a failed step: it is read before the step starts, and a step it leaves out is "skipped", which a later `if: X passed` does not take for passed.
- **One writer per worktree.** Agent steps never run in parallel; members are scripts and reviewers, and a reviewer can neither edit nor run any command (the reviewer policy; it reads git through Flint's review tools). A reviewer that runs beside a script reads a worktree that may change: the prompt says so, and its chat is still started as a reviewer's (no project settings or instruction files).
- **A script still cannot plant what later steps run.** Each member script's `RunResult.Changed` stops the whole run at once, as today, and also cancels its siblings and stops their chats.
- **A `changed` condition is decided by the agent's work.** An agent that moves its change outside a pattern leaves out a step that names it. That is the workflow author's choice, and the guide says so: use `changed` for extra checks (a docs review), never for the check that must always run; and when Flint cannot tell what changed, the step runs.
- **Artifacts.** The copies live in Flint's folder with owner-only permissions, are bounded (`artifactMaxKiB` per file, 32 MiB per run, 8 per step) and removed with the run; `API.Artifact` serves only a path the record lists, of a run that exists, and the UI shows it as text. Their content goes to no agent and no provider.
- **Stored runs** are validated for the new fields: group names of the id form, members consecutive, of the allowed kinds and 2 to 6, `Current` at a group's first member; artifact paths of the format's form and at most 8; records' artifact paths, sizes and hashes (the 32 MiB sum is restored at Start, not refused); a condition's kind, patterns and step id (an earlier step); `Record.Exec` at most `Run.Exec`. A run that does not validate is dropped, as today.
- **Bounded.** 6 steps per group, 8 artifacts per step, `artifactMaxKiB` per file (at most 16 MiB), 32 MiB of copies per run, 10 patterns per condition, 20,000 changed paths read.

### Tests

- `format_test.go`: every new key, each refusal (kind, adjacency, group size, duplicate run, bad paths, patterns with `!`, `[` or `\`, `if` on a gate, a workflow step and the first step, a later or same-group step in `if`), groups and conditions through `Resolve` (prefixed names and ids), and the golden comparison of the built-ins and the guide's examples.
- `match_test.go`: the matcher's table (`*`, `?`, `**` at the start, middle and end, names in any folder, anchored patterns, dot files).
- `run_test.go`: a group that passes; one member failing with rework (the earliest target, joined feedback, attempts); a hard failure next to a rework failure; a limit in a group (Resume starts only that member); the fallback inside a group; Retry, Continue anyway, Check again, Send back to a member, Pause and Stop on a group; `Interrupted` with running members; `NotRun` in and outside a group; artifact failures of agent and script steps; every transition of a run without the new keys unchanged.
- `engine_test.go` (fake host): members start at once and complete in any order; a stale completion of a fallback-restarted member is ignored; Stop cancels every member; a member's `Changed` stops the run and its siblings; artifacts checked, copied, bounded, removed with the run and at Start; a link and a path out of the worktree refused; `changed` conditions with a fake changed-paths function, and an error that runs the step.
- `internal/git/changed_test.go`: commits, edits, untracked, ignored, deletions, renames, the bound.
- `prompt_test.go`, `views_test.go`, `validate`/`state_test.go`, `schedule_trust_test.go` (fingerprints of files without the keys unchanged), `cli_test.go` (`run artifact` is reading), `security_test.go` (no `if` on a gate, no gate in a group).
- Frontend: `flowLayout.test.ts` (columns), `stepLook.test.ts` (skipped, group failure), `workflows.test.ts` (labels of conditions and artifacts).

### Not yet (after this increment)

- Parallel agent steps: each would need its own worktree and a merge of their branches.
- A run across several repositories: a [project item](projects.md) already starts one run per repository; a run whose steps work in several repositories (a joint group's worktrees) is designed in [One run across several repositories](#one-run-across-several-repositories).
- Other rules for a group: pass when some members pass, or stop the siblings as soon as one fails.
- Patterns in `artifacts` (`reports/*.xml`), artifacts of review steps, and comparing a step's files between attempts.
- Conditions that combine (`and`, `or`), conditions on a `workflow` step, and outcomes beyond passed, continued and skipped (a failure that lets the run go on).

## Step metrics

Per-step facts recorded as the run goes, and an aggregation over the stored runs. Nothing new is stored apart from three `omitempty` fields of `Record`, so older `state.json` files load and read as zero.

- `Record.SentBack`: how many times work was sent back to the step: `SendBack` (the user), the automatic rework of `Failed`, and a group settling back to an earlier step. `Retry` and `Continue anyway` are not send-backs. Never reset.
- `Record.Duration` (seconds) and `Record.Started`: `Started` sets `Started` to its `now`; passing, failing or stopping the attempt adds the elapsed seconds (at least 1, so 0 can only mean "not recorded"). A start a limit refused, a step interrupted by Flint quitting (how long it was down is unknown) and a gate add nothing; after a restart continues the chat, the clock starts again, so the time before the restart is lost. Time paused between two steps or waiting at a gate belongs to no step.
- `stepMetrics` (`metrics.go`, pure; `API.Metrics`, `flint workflow metrics`, the Metrics card of the workflow tab) makes one row per (workflow, step, agent) with agent from `Run.memberAgent`: runs, attempts, send-backs, the share of runs with at least one, the average time over the runs that recorded one (older runs are left out, not counted as zero) and the usage of the step's chats from `runCost`, every `usage.Totals` field kept. Gates are left out.
- Limits, said in the UI and the command: only the stored runs (at most `MaxRuns`) and the usage Flint still keeps are covered; a run that forgot its oldest chats makes the row partial.

## Models and cost

Measured overnight, before this increment: every step of every run ran on the account's default model, the strongest, because neither a built-in workflow nor a workflow file could choose a model per step. 96 agent sessions, 5.5 M output tokens, all on the strongest model, and the subscription's 5-hour limit was hit. Flint already has model tiers (`agent.Tiers`: `fast`, `balanced`, `strong`, mapped per engine in Settings ▸ Agents, [agent-definitions.md](agent-definitions.md#model-tiers)) and defined agents with a `model:` key; a step could only name an agent. This increment lets a step choose a model, makes the built-ins choose, and shows what a run cost.

### What the user writes

```markdown
## Plan
model: strong

Write the plan to PLAN.md. Do not change code.

## Implement
model: balanced

Implement PLAN.md. Commit your work.

## Review
type: review
model: strong
on-fail: Implement

## Quick look
type: review
agent: claude
model: claude-haiku-4-5
```

| Key | Steps | Meaning |
|---|---|---|
| `model` | `agent`, `review` | A tier (`fast`, `balanced`, `strong`), mapped to a model on whichever engine takes the step, or a model name, which needs the step's `agent:` pinned to one engine. |

**The rule of the format** (`keys.go`, `parseModel`):

- The value is checked with `agent.CheckModel` (the pattern of model names, never a flag, at most 128 bytes). A tier name (exactly `fast`, `balanced`, `strong`) is a tier; any other value is a model name, as in an agent definition.
- A model name needs `agent:` on the step: "model claude-haiku-4-5 needs agent: model names belong to one engine (or use a tier: fast, balanced or strong)". The run's agent is chosen when the run starts, so a file cannot know its engine.
- `model` on a `script`, `gate` or `workflow` step is refused like any key given to a kind it is not for ("a gate step has no model"). A sub-workflow's steps keep their own `model` when it is put in.
- `Step.Model string \`json:"model,omitempty"\``. A file without the key parses to the same `Step` values as before.

**When the run is checked** (`checkRun`, the one path of Run Workflow…, `flint workflow run`, Delegate, `start_workflow` and schedules), every step with a model name is resolved with the step's agent (`Host.ChatModel`, below): the agent must run on one engine, the one the name is for. `claude` and `codex` pin themselves; a defined agent pins one with `engine:`; an unpinned defined agent or a custom (ACP) agent is refused: "step Quick look: model claude-haiku-4-5 needs an agent that runs on one engine (claude, codex, or a defined agent with engine:)". A tier never refuses a start.

### Which model a step's chat runs on

Precedence, first that applies:

1. **The step's `model`**, when `workflows.useStepModels` is on (the default). A tier is the tier's model on the engine the chat runs on (`agent.Config.Tiers`: settings over `agent.DefaultTiers`); a tier without a model on that engine (Codex has no defaults) does not apply, and the next layer decides. A model name applies on the engine its agent pins.
2. **The defined agent's `model`** (`definedModel`, unchanged), when the step's agent (or the run's) is a defined agent with one.
3. **The run's agent default**: the engine's `model` from Settings ▸ Agents, else the CLI's own default.

With `workflows.useStepModels` off, layer 1 is left out for every step: each chat runs as it did before this increment (a defined agent keeps its own model). The setting is read at each step's start, so switching it during a run changes the steps not yet started, and the run tab shows what each started step got.

A **custom (ACP) agent** chooses its own model: a tier does not apply to it (the preview says "its own model"), and a model name with such an agent is refused (above). **The fallback agent** (`workflows.fallbackAgent`) is resolved again with the step's model: a tier maps on its engine; a model name for another engine does not apply there (no error: the step must go on), and the log says "Codex takes Implement on its own model: claude-haiku-4-5 is a Claude Code model".

**One function decides.** `agent.ChooseModel(k Kind, c Config, step string, stepEngine Kind, defined string, definedEngine Kind) ModelChoice` (pure, `tiers.go`; `stepEngine` is the engine the step's model name belongs to, "" for a tier) returns `{Model, From}` with `From` one of `step`, `agent`, `settings`, `cli` (the CLI's own default: `Model` is ""). `definedConfig` keeps its current behaviour by calling it with no step model. The host's `ChatModel` and the start of a step's chat both call it, so the preview, the check and the start agree.

### How it is built

- **Host** (`feature.Host`, `features_steps.go`; fake in `featuretest`):
  - `ChatModel(agent, stepAgent, model string) (feature.ModelChoice, error)`: the model a chat of `agent` ("" = the default agent) runs on with step model `model` ("" = none); `stepAgent` is the agent that pins the engine of a model name (the step's `agent:`, else `agent`), so a fallback agent knows which engine a name is for, resolved now from the settings and the agent definitions (`agentView.native`, `ChooseModel`). `ModelChoice{Agent, Engine, Model, From, Note}`; `Note` says why a step model did not apply ("strong has no model on codex: map it in Settings ▸ Agents"). Errors only for a model name on an agent that does not pin its engine.
  - `StepChatOptions.Model` is the model the engine chose for the chat (`ModelChoice.Model`, "" = no override) and `StepChatOptions.Engine` the engine it was chosen for. `StartStepChat` checks it with `agent.CheckModel` and applies it only when the chat resolves to that engine (an agent definition changed in between: it starts without the override and logs why). It goes into the chat's context, `as.WithModel(ctx, model)` (`internal/agentsession/model.go`, next to `WithReviewer`), and the Claude Code and Codex drivers read it in `Start` after `Options.current()`, replacing the model of the settings (Claude `--model`, Codex `thread/start`'s `model`). `startChat` sends such a chat through the in-process manager (as for a reviewer's mark; agent chats are in-process today anyway). `SessionInfo.Model` is then the model the chat really runs on, which `usageChats` records on every usage row of the chat.
  - The first step's chat is the task's own (`startTaskChat`), not `StartStepChat`. A new optional `Instance.TaskChatModel func(start TaskStart) feature.ModelChoice`, asked by `startTaskChat` after `TaskContext`, gives its model (the engine decides the chat's model by `stepChatContext`, as for `StartStepChat`); the workflows module answers for step 1's first start of its run and nothing else (a later start of step 1 is a `StartStepChat`). The model is put on the chat's context before `openChat` (no new `ChatRequest` field).
  - `TaskUsage(taskID string) feature.TaskUsage`: the usage rows of the task, all kept days, priced with the settings' prices: `{Chats map[string]usage.Totals, ChatModels map[string][]string, Total usage.Totals, Estimated, Unpriced bool}`. Backed by a new `usage.Store.TaskUsage(task, prices)` (`query.go`, next to `TaskTotals`, one pass over the rows; `priced` decides estimated and unpriced as for the Usage panel).
- **The run** (`run.go`, `validate.go`):
  - `Record.Model` is the model the step's latest attempt was asked to run on (`ModelChoice.Model`, "" = its agent's own) and `Record.ModelFrom` the layer that chose it.
  - `Run.Chats []StepChat{Step, Chat, Model}` lists every chat a step opened, every attempt included (a send-back resets records, not this list), the first step's chat from `TaskChatStarted`. At most 200 (the oldest dropped, `Run.ChatsCut` set: the per-step cost is then partial and says so). A stored run without it validates; its cost falls back to each record's latest `Chat`. Validation: step ids of the run, chat ids of the chat pattern, models through `CheckModel`, the bound.
- **Settings** (`settings.go`): `workflows.useStepModels`, a boolean, default `true` (the section is decoded over its default, so a missing key is on). Settings ▸ Workflows: "Use each step's model (fast, balanced, strong)", with the line "Off: every step runs on the run's agent and its model".
- **The cost of a run** (`cost.go`, pure): `runCost(r Run, u feature.TaskUsage) RunCost`. Each step's totals are the sum of its chats' (`Run.Chats`); `Other` is the task's total minus the steps' (chats the user or an agent opened in the task's worktree, a step's sub-agents); `Total` is the task's total. `RunCost{Steps []StepCost{Step, Totals, Models, Estimated}, Other, Total, Estimated, Unpriced, Partial}`: `Estimated` when some of the money is an estimate from the settings' prices (the agent reported no cost), `Unpriced` when some tokens have neither, `Partial` when `ChatsCut` or rows are older than `usage.retentionDays`. Script and gate steps have no row. `API.RunCost(run) (RunCost, error)` is bound; the run's task may be removed, the usage rows stay.
- **Views** (`views.go`): `StepView.Model` (the file's key), `StepView.ModelUsed` and `ModelFrom` (the record's). `API.StepModels(dir, workflow, runAgent string) ([]StepModelView, error)`: for each `agent` and `review` step of the resolved workflow, `ChatModel` of its agent (the step's, else `agent`, else the default) and its model with the current settings: `{Step, Agent, Engine, Model, From, Note, Off}` (`Off`: `useStepModels` is off, so the step's own model is left out), after the same checks as `checkRun` but planning nothing. Bound, and reused by the command line.
- **Built-ins** (`builtin/feature.md`, `bug-fix.md`): Plan and Reproduce `model: strong`, Implement and Fix `model: balanced`, Review `model: strong`. Nothing else in them changes. (They got a Test step later: [evidence.md](evidence.md#the-built-in-workflows-test-step).)

### UI

- **Run Workflow…** (`Dialogs.tsx`): the preview's cards and the step detail show each agent and review step's model for the chosen agent, from `API.StepModels`, fetched again when the agent changes: "strong · opus", "balanced · sonnet", "agent's model · gpt-5-codex", "Codex's default", with `Note` as the title. With `useStepModels` off, a line above the steps: "Every step runs on the agent's model (Settings ▸ Workflows)".
- **The diagram tab** (no agent chosen) shows the key only ("model: strong").
- **The run tab** (`RunView.tsx`, `StepDetail.tsx`): each agent and review card shows the model it ran on and its cost ("opus · 412k tokens · $3.10"; `≈$3.10` when estimated); the step detail lists its chats with tokens (input, output, cached), turns and cost; the header gets the run's total with the same marks, and "Other chats in this task" when not zero. "Partial" and "some tokens have no price (Settings ▸ Usage)" are said in words, not only marked. The tab fetches `API.RunCost` when shown, and again on `workflows:changed` for that run and on `usage:changed` (at most every 2 seconds, only while the tab is visible). The formatting reuses `formatTokens` and `formatCost` of `lib/usage.ts`; the labels are pure helpers in `workflows.ts` (`modelLabel`, `costLabel`).

### Command line

- `flint run show <run>` prints, after the step table, "Cost:" with one line per step that has chats (model, tokens in/out, cost, `~` before an estimated amount), "Other chats", and the total, with "estimated" / "partial" / "unpriced tokens" notes. `--json` adds `cost` (the `RunCost`) to the run view; `run list`, `run wait` and every other command leave it out (it reads the usage rows).
- `flint workflow show <name> [--agent <a>]` prints each step's `model` and, resolved, the model it would run on now (`API.StepModels`). Both are reading commands, open to agents.

### Security

- **Still names, not commands.** `model` holds a tier or a model name of the strict pattern (never a flag); it reaches the CLI as the value of `--model` (Claude Code) or a JSON field (Codex), as an agent definition's model does. It adds no argument, tool, permission or environment. A model name is passed to the agent the user installed and configured; a model the account does not have fails the step's start like any start error.
- **Trust and approvals are unchanged.** A model changes which model thinks, not what the chat may do: a reviewer's chat is still started as a reviewer's, the approval policy is the same, `start_workflow`'s per-call approval is unchanged.
- **Schedules' fingerprint leaves the model out.** The fingerprint protects what a schedule runs (steps, agents, commands, text). The model is a cost choice, bounded by the budget, that grants nothing; leaving it out keeps every schedule of a built-in from stopping with "changed" after this update. The fingerprint code says so in a comment, and a test pins it.
- **Usage is read, never sent.** `TaskUsage` reads Flint's own usage file; nothing of it goes to an agent or a provider. `API.RunCost` answers only for a run that exists, with numbers and model names.
- **Bounded.** 200 chats recorded per run, one pass over the usage rows (at most 20,000) per `RunCost`, fetched at most every 2 seconds per visible run tab.

### Compatibility

Every workflow file without `model` parses, resolves, prompts and runs exactly as before: `compat_test.go` keeps its hash for the guide's examples, and only the built-ins' hash changes, by their new keys (the test records the new hash and checks that the built-ins differ from before only in `Step.Model`). A stored run without `Model`, `ModelFrom` and `Chats` validates and resumes. With `useStepModels` off the built-ins run as before too. `ChooseModel` without a step model returns what `definedModel` returned, for every case of its table.

### Tests

- `format_test.go`, `keys_test.go`: `model` on agent and review steps; a tier; a model name with `agent:`; a model name without `agent:` refused; `model` on script, gate and workflow steps refused; a bad value (a flag, a space, too long) refused; a sub-workflow keeps its steps' models.
- `internal/agent/tiers_test.go`: `ChooseModel`'s table: step tier mapped, step tier unmapped (falls to the defined agent's model, then settings, then the CLI), step model name on its engine and on another, defined tier and name, nothing set; `From` for each.
- `taskrun_test.go` (fake host): a model name with an unpinned defined agent or a custom agent refused at the start, with the message; a tier never refused.
- `engine_test.go`: `StepChatOptions.Model` and `Engine` for a step with a tier, with `useStepModels` off (empty), for the fallback agent (a tier remapped, a foreign name dropped with the log line); `TaskChatModel` answers for step 1's first start only; `Record.Model`/`ModelFrom`; `Run.Chats` across attempts and send-backs, bounded with `ChatsCut`.
- `cost_test.go`: per step sums over several chats and attempts, `Other` from chats outside the steps, estimated and unpriced flags, `Partial`, a run from before `Chats` (falls back to records), a removed task.
- `internal/usage/query_test.go`: `TaskUsage` per chat, models per chat, estimate and unpriced marks, other tasks left out.
- `settings_test.go`: `useStepModels` default on, a missing key on, `false` kept.
- `compat_test.go`, `format_test.go`: the built-ins' tiers (Plan/Reproduce and Review `strong`, Implement/Fix `balanced`), everything else unchanged.
- `schedule_trust_test.go`: a fingerprint does not change when only `model` changes.
- `views_test.go`, `cli_test.go`: `StepModels`; `run show`'s cost text and `--json` `cost`; `workflow show --agent`; both still reading commands.
- Host: `agentsession` (`WithModel`/`Model`), the Claude and Codex drivers' arguments with a context model (over settings and a defined agent's), `features_steps` applying `opts.Model` only on the matching engine.
- Frontend: `workflows.test.ts` (`modelLabel`, `costLabel`: estimated, partial, unpriced, zero).

### Docs

- `site/guides/workflows.md`: a section "Choose a model per step": tiers in a step, how they map (Settings ▸ Agents), the precedence, `useStepModels`, what the built-ins choose and why (the plan and the review decide whether the work is right, so a strong model; implementing a written plan is the bulk of the tokens and does well on a balanced one; a fast model for mechanical steps), and "Reading the run tab" gains the cost.
- `docs/FEATURES.md` (Workflows): the key, the setting, the built-ins' tiers, the run tab's cost, `run show`'s cost, `workflow show --agent`.
- This document: the key in [The file](#the-file)'s table.

### Not yet (after this increment)

- A model of its own for a reopened step chat: Resume in a step's chat tab after Flint restarted runs on its agent's model, not the step's (the per-chat model is not stored with the chat).
- A tier or model name for the run as a whole in Run Workflow… (choose the agent instead), and per-step models in a project item or a schedule.
- `model` on a `workflow` step (to set the model of all its steps).
- Choosing the model from what a step costs (a cheaper model after a budget threshold), and a budget per run (`usage.taskUsd` already bounds the run's task).
- Cost of script steps (they spend no tokens). The time a step spent running is in [Step metrics](#step-metrics); the wall-clock time of a whole run, and time spent waiting at a gate or paused, are not.

## One run across several repositories

Status: **built (first version)**, with the differences below. Where this section and the code disagree, fix one of them in the same pull request.

**What the first version does differently from the design that follows, and what it leaves out** (the text below was the design; these points win where they disagree):

- **Chats.** A step in **one** repository runs its chat in that repository's worktree alone (`StepChatOptions.Alone`, a bool: the host maps the task to itself instead of to the lead, and gives no additional folders; any agent may take it, Codex and ACP agents included). A step in **several** repositories, or in all (the default), is the joint group's chat in the lead's worktree with **every** worktree of the group as additional folders (`withJointFolders` as for any joint task), Claude Code only, checked at start. `repos` narrowing a step to some of several is an **instruction in the prompt, not a fence**; there is no `StepChatOptions.Tasks` and no subset of folders, and so the sandbox grants every worktree of the group to such a step, as for a joint task. Continuing a step after a restart takes the same path (`ContinueStepChat` with `Alone`).
- **Review steps** read **one** repository: in a run across several, a review step names exactly one with `repos`, **default the lead's repository** (start fills it in, so the built-in `bug-fix` and `feature` workflows run across repositories and review the lead's repository only; naming two or more is refused at start and in a stored run), and its reviewer chat is `Alone` in that worktree. To review each repository, write one review step per repository. The reviewer across repositories (`folder` argument of the review tools, `reviewerDecide` with additional folders) is **not built**.
- **The fallback agent** (`workflows.fallbackAgent`) takes a step in several repositories only if it runs on Claude Code (`policy.fallbackSolo`, read from `Host.ChatModel`); otherwise the step is held as without a fallback, and the log says "codex cannot work in several repositories at once, so it does not take the step; held". A step in one repository may go to any fallback agent.
- **The pull request offer** stays on a finished run: `Runs()` asks the host about the tasks of a done run across several repositories too.
- **Artifacts** record `Artifact.Repo` and are read in the step's first repository; **conditions** read the step's repositories (`changeSet` per task); both as designed. A step with several repositories takes its working directory for artifacts from the first it names, though its chat runs in the lead's.
- **Pull requests**: `Host.CreatePullRequests(ctx, taskIDs, title)` as designed (one native question, pull requests in order, a comment on each linking the others, a failure in one does not stop the others). The description is the task's text and a note; the comment is "Pull requests of the same change: <urls>". `API.RunChanges` gives files and commits per repository; `RepoView` has `Ahead`.
- **`flint workflow run --repos`**, `flint run pr` and the dialog's checkboxes (the other open folders; Go checks each) are as designed. `run show` prints the Repositories block and `--json` has `repos`; the files changed per repository are in `API.RunChanges` and the run tab only (not in `run show`).
- **The script fingerprint** covers every worktree of the group (`featureHost.RunConfiguration`), reported as `<worktree folder>/<path>`.
- **Not built, listed again under Not yet**: a reviewer across repositories, `StepChatOptions.Tasks` (a chat in some of the group's worktrees), `RepoView.Merged` kept up to date beyond what `Host.AgentTasks` says.

Until now a run worked in one repository. Work that spans an API and its client was two runs (a [project item](projects.md) with `workflow:` starts one per repository), each with its own plan, review and approval, and neither saw the other side. A [joint group](projects.md#one-agent-across-repositories) already lets one agent work in several repositories at once, but only as a plain agent task, without a workflow (`together: true` with `workflow:` is refused today). This increment joins the two: **one run, one plan, one review and one approval for a change across 2 to 10 repositories**, each with its own branch, worktree and pull request.

### What the user sees

- **Starting.** Run Workflow… gets a **Repositories** row: the folder the dialog was opened from, first and fixed, and **Add repository…**, which offers the other open, trusted workspace folders that are git checkouts of other repositories. `flint workflow run <name> --task … --repos <folder>,<folder>` does the same from the terminal (the run's first repository is `--folder` or the current directory). A project item with `together: true` and `workflow:` starts one run across its repositories on Delegate (and on a waiting start, and on `delegate_project_item`), instead of being a problem.
- **One agent task per repository, as one joint group.** Each repository gets its own agent task (branch, worktree, trust, queue, Merge, Create PR, Remove), made together as a joint group (`Host.CreateJointAgentTasks`), so the group takes one slot of `agentTasks.maxParallel` and the first step's chat works in every worktree, exactly as joint tasks do today. The first repository is the lead.
- **Steps say where they work.** By default every step works in all of the run's repositories. A step can narrow that:

  ```markdown
  ## Plan

  Write PLAN.md: the endpoint in api and its caller in web.

  ## Implement api
  repos: api

  Implement the endpoint described in PLAN.md (in the api folder). Commit.

  ## Implement web
  repos: web, api

  Call the new endpoint from web; api is there to read. Commit in web.

  ## Test api
  type: script
  run: test
  repo: api
  parallel: tests
  on-fail: Implement api

  ## Test web
  type: script
  run: test
  repo: web
  parallel: tests
  on-fail: Implement web

  ## Review
  type: review
  on-fail: Implement api

  ## Approve
  type: gate
  ```

- **The run tab** gets a **Repositories** card: each repository's name, branch (from its base), its task's state, how many files changed, **Show changes** (the Agent Tasks panel at that repository's task) and its pull request once there is one. Step cards say where the step works ("in api", "in web, api"; nothing when it works in all). The Workflows panel's row names the repositories ("api + web").
- **Pull requests.** **Create pull requests…** (the run tab, `flint run pr <run>`) opens one pull request per repository whose branch has commits beyond its base, after one native confirmation that lists them all, and links each to the others. Repositories without commits are left out and said so.
- **A run in one repository works exactly as today**: same dialog result, same tasks, same prompts, same stored run. A workflow file needs no change to run in one repository or in several. The one exception: a workflow with `repo:` or `repos:` started in a single repository needs that repository to be named (or aliased) accordingly, otherwise the start is refused (the names are checked even though the keys are then dropped).

### The file: `repos` and `repo`

| Key | Steps | Meaning |
|---|---|---|
| `repos` | `agent`, `review` (not the first step) | The repositories the step works in, comma-separated names; the first is its working directory. Default: all of the run's repositories, the run's first as working directory. |
| `repo` | `script` | The repository the script runs in (its run configuration is that checkout's, its worktree that repository's). Required when the run has more than one repository. |

**The rule of the format** (`keys.go`, pure): a name has the pattern of a project's repository names (`^[a-z0-9][a-z0-9-]{0,39}$`); `repos` has 1 to 10 names (`agenttask.MaxJoint`), none twice. `repos` on a script ("a script step runs in one repository: use repo"), `repo` on an agent or review step ("use repos"), either on a `gate` or `workflow` step (the usual "a gate step has no repos"), and `repos` on the first step ("the first step works in every repository of the run: it is the agent task's own first chat") are refused, like any key given to a step it is not for. A sub-workflow's steps keep their keys when it is put in (Not yet: `repos` on the `workflow` step itself). `Step.Repos []string` and `Step.Repo string`, both `omitempty`: a file without them parses to the same `Step` values, and the schedule fingerprint hashes them only when set, so no schedule says "changed" after the update.

**Parallel groups.** "Two steps of the group run test" becomes "two steps of the group run test in the same repository": the same run configuration in two repositories at once is what a cross-repository check wants (one worktree each, no shared outputs). Two scripts with the same `run` and the same `repo` (both empty counting as the same) are still refused.

**Names are matched when the run starts**, not when the file is read (the file cannot know which repositories a run gets). Each of the run's repositories answers to:

1. its project repository name, when the run comes from a project item (`api` from `flint-project.json`);
2. otherwise the slug of its checkout folder's name (`acme-api` → `acme-api`; lowercase, characters outside `[a-z0-9-]` become `-`, cut to 40) **and** the slug of the last path part of each of its remotes' URLs without `.git` (`git@github.com:acme/api.git` → `api`). The remote's name is the same on every teammate's machine, which the folder's name is not, so a team's workflow file can name `api` whatever the local folder is called.

The run's **display name** of a repository (`RunRepo.Name`, what the run tab, prompts and logs show) is the first of: the project's name, the remote `origin`'s slug, the folder's slug. At start (`checkRun`), a step name that matches none of the run's repositories is refused ("step Test runs in mobile (repo: mobile), which this run does not work in: its repositories are api, web"), one that matches two is refused ("api names two of this run's repositories: /src/api and /src/old-api"), two repositories with the same display name are refused, and a script step without `repo` in a run with several repositories is refused ("step Test: say which repository it runs in: repo: api or repo: web"). The frozen steps of the run then hold the display names, so nothing is matched again later. The same holds in a run in one repository: a step that names a repository must name that one (a file written for `api` and `web` does not silently run its `web` steps in `api`).

### How it is built

**The run** (`run.go`, `validate.go`, pure):

```go
// RunRepo is one repository of a run across several (Run.Repos).
type RunRepo struct {
	Name string `json:"name"` // the display name steps' keys resolved to
	Dir  string `json:"dir"`  // the checkout the task branches from
	Task string `json:"task"` // its agent task (set by bindRun)
}
```

- `Run.Repos []RunRepo` (`omitempty`): empty for a run in one repository, which keeps `Task` and `Dir` as today. With several, `Repos[0]` is the joint group's lead, and `Run.Task`/`Run.Dir` are its task and checkout, so everything that follows "the run's task" (the first step by its task, `TaskStartCheck`, `TaskChatStarted`, `taskContext`, the queue) keeps working on the lead unchanged.
- `(Run) stepRepos(m) []int`: the indexes of the repositories step `m` works in, its working directory first: its `Repos` (or `Repo`) resolved, else all for an agent or review step. `(Run) tasks() []string`: every repository's task (or `[Task]`).
- `validRun` checks a stored run with `Repos`: 2 to 10 entries, names of the pattern and distinct, `Dir` absolute and clean, task ids valid and distinct, `Repos[0]` equal to `Task`/`Dir`, every step's names among the run's, a script step with `repo`. A stored run without `repos` validates as before.

**Starting** (`taskrun.go`): `runRequest.repos []string` (the other folders) and `runRequest.names []string` (a project's names, "" otherwise). `checkRun` checks each folder as it checks `dir` (inside an open, trusted workspace folder, trusted, in a git repository) and that no two are the same repository (by `Host.Repository`'s root and remotes, as `createJointTasks` checks the common folder again), resolves the names above, checks every step's keys, and checks the agents: **a step that works in more than one repository needs an agent whose engine can be given folders**, so each such step's agent (its `agent:`, else the run's) must resolve to Claude Code (`Host.ChatModel(agent, agent, "").Engine == "claude"`); otherwise: "step Review works in api and web, but codex runs on codex, which cannot work in several folders at once: give the step repos: with one repository, or another agent". The first step always works in all of them, so the run's first agent is checked too (and `CreateJointAgentTasks` checks it again). `startRun` with repositories calls `Host.CreateJointAgentTasks` with one request per repository (origin `workflow:<id>`, description the task) and the first step's agent, then `bindRun(id, taskIDs)` sets `Repos[i].Task` and `Task`. A refusal drops the planned run as today. `scriptConsent` asks once for every checkout whose script steps would run without a sandbox and that is not yet allowed, listing each checkout with its steps; its yes adds them all; an agent's start is refused unless every one is allowed.

**Project items** (`internal/features/projects`, `features_tasks.go`, `internal/feature`):

- `together: true` with `workflow:` is no longer a problem: it means one run across the item's repositories. `workflow:` without `together` keeps meaning one run per repository. `add_project_item` accepts both together.
- `feature.NewAgentTask.Repo string`: the repository's name for workflow steps (Projects sets the project's name; "" elsewhere).
- `feature.Instance.JointTaskWorkflow func(ctx, reqs []NewAgentTask) (PlannedJointWorkflow, error)` and `JointTaskWorkflowCheck func(ctx, reqs []NewAgentTask) error`, offered by Workflows next to `TaskWorkflow`, found by `Set.JointTaskWorkflow`; `PlannedJointWorkflow{Agent string; Bind func(taskIDs []string) error; Drop func()}`. `Host.CheckJointTaskWorkflow` is the check `delegate_project_item` makes before it asks the user.
- `CreateJointAgentTasks`: requests that name a workflow (all the same one; otherwise "the repositories of one joint group run one workflow") are planned as one run before anything is made; the group's agent is the planned `Agent` (the run's first step's); the run is bound to the tasks once they exist and dropped when the call fails, as `CreateAgentTasks` does for one task. `feature.ErrJointWorkflow` goes.
- `taskRun(taskID)` matches any repository's task of a run, so every task of the item follows the run (`feature.AgentTask.Run`) and the item's status moves as for a run in one repository. `get_project` writes "workflow: bug-fix (one run across api, web)".

**A step's chat** (`exec.go`, `feature.StepChatOptions`, `features_steps.go`, `chat_open.go`):

- `StepChatOptions.Tasks []string`: the agent tasks the chat works in, its working directory's first. The engine sets it for every agent and review step of a run with `Repos` (the tasks of `stepRepos`), on `StartStepChat` and `ContinueStepChat`; empty for a run in one repository, which takes today's path (`chatTask`: a joint member's chat is the lead's).
- The host checks it before anything starts: at most `MaxJoint` ids, each valid, distinct, an existing task of the same joint group as `taskID`; each worktree exists and is trusted (`checkStepFolder`). The chat's working directory is the first task's worktree (not mapped to the lead), and its **additional folders are exactly the other tasks' worktrees**, derived from the task store, never from the UI: an unexported `ChatRequest.folders` (Go only) replaces `jointFolders(cwd)` in `openChatWith`, with the same checks (gone, untrusted) and `jointEngine` when there is at least one. `resumeChat` takes the same override, so a step continued after a restart works in the same folders. So a step with `repos: web` in a run whose lead is `api` runs in web's worktree alone, and one with `repos: api` runs in api's worktree without the others, though api's worktree is the lead's.
- **What the agent is told.** `stepPrompt` adds, for a run with `Repos`, after the intro and before the task, one section (fenced like the rest; the engine reads branches and worktrees with `Host.AgentTasks`):

  ```
  This run works in 2 repositories, each in its own worktree on its own branch. This step works in:
  - /…/api.worktrees/flint-x (your working directory): repository api, branch flint/x (from main)
  - /…/web.worktrees/flint-x: repository web, branch flint/x (from main)
  Commit in each folder on its own branch.
  ```

  and, when the step works in fewer than all, "The run's other repositories (mobile) are not part of this step: do not change them." A review step's version says to read git with the review tools and to give `folder` for a repository other than its working directory. The first step is the joint group's first chat (`startTaskChat`): its message is the features' context (the project's block, then the step's block) followed by `jointPrompt`, which already lists which folder is which repository on which branch, so it gets no second list.
- **Per engine.** **Claude Code** gets the additional folders as `--add-dir` (one pair per folder, after the user's arguments), as a joint task does; Flint's approval policy treats them like the chat's folder. **Codex** and **custom ACP agents** cannot be given folders safely ([projects.md](projects.md#one-agent-across-repositories): Codex's per-thread roots are experimental and its `writable_roots` are dropped under a permission profile; ACP has no way): they may take a step that works in **one** repository (its chat in that worktree, no folders: `repos: web`), and are refused at the start of the run for a step in several (above). `workflows.fallbackAgent` takes a step in several repositories only if it runs on Claude Code; otherwise the step is held as without a fallback, and the log says why ("codex cannot take Review: it works in api and web, and codex cannot work in several folders at once").
- **The sandbox.** With `agentTasks.sandbox` on, a step's chat is confined to its working directory and its additional folders (`confine` grants `cwd` and `as.Folders(ctx)`, as for a joint task): each of the step's worktrees is writable, the run's other worktrees are not.

**A reviewer across repositories** (`internal/agentsession/reviewer.go`, `internal/mcptools/review.go`, `api_mcp_review.go`). A review step in several repositories is one reviewer chat in the first worktree with the others as additional folders, so one reviewer sees both sides of the change:

- `reviewerDecide(req, cwd, folders)`: a read or search is allowed once when its paths are all inside the chat's folder **or one of its additional folders**, with every refusal of today in each (`.git` at any depth, secret files, a link that leaves). Everything else is refused as today.
- The review tools take an optional `folder` (an absolute path): the repository to read; default the chat's working directory. `ReviewLocator(ctx, root, folder)` allows only `root` or one of the calling session's additional folders (`Manager.Folders(sessionID)`, a new accessor of `managed.folders`, the session found by `mcpserver.CallerFrom`), and runs git there only after `reviewRepo` verified that folder as it verifies the working directory today (an agent task's worktree, its links to its repository the ones git made). Any other folder: "folder must be your working directory or one of your additional folders".
- Claude Code's reviewer deny rules (`Read(**/.git/**)`, the secret files) are glob patterns that hold in every folder it reads; the implementation checks they apply in an `--add-dir` folder too (a test with a reviewer started with folders), and refuses to start a reviewer with folders if they do not.

**Script steps** (`exec.go`, `features_steps.go`): `RunConfiguration(ctx, task, name, opts)` is called with the task of the step's `repo` (a run in one repository: `r.Task` as today). The host already takes the configuration from that task's checkout and runs it in its worktree, so the run configuration comes from the repository it runs in, and the script sandbox writes only that worktree. **The fingerprint of what later steps run** (`.claude`, `CLAUDE.md`, `.mcp.json`, …) is taken, for a task of a joint group, in **every** worktree of the group, before and after: an unsandboxed script in api could otherwise plant a `.claude` folder in web, which the next step's chat reads. Any change stops the run as today, naming the worktree.

**Artifacts and conditions name a repository by the step.** No new syntax:

- A step's `artifacts` are paths relative to its **working directory's** repository: the first of an agent step's repositories (the lead for a step in all of them, and for the first step), the script's `repo`. `Record.Artifacts` entries get `Repo` (the display name, `omitempty`), `checkArtifacts` opens that repository's worktree (`worktree(ctx, r, task)`), and later prompts say "- PLAN.md (from Plan, in api)". To ask for a file in another repository, give the step that repository first (`repos: web, api`) or split the step (Not yet: a repository prefix on a path).
- An `if: changed …` condition reads the changed files of **the step's repositories**: each repository's paths against its own merge base, matched as relative to its own top; the step runs when a path of any of them matches (for `not changed`, when none does). "Only when web changed" is `repos: web` (or `repo: web`) with `if: changed **`. `changeSet` keeps one read per task, shared by a group's members as today; when Flint cannot tell for one repository, the step runs, with that repository named in the log line. Step outcome conditions (`if: Test passed`) are unchanged.

**After a restart** (`lifecycle.go`). Before it decides anything else for a stored run with `Repos` that is not over (running, waiting, paused or failed), `start` looks up every repository's task in one `Host.AgentTasks` call: each must exist, its worktree must exist (not `Stale`), and it must still be in the run's joint group (its `Joint` equal to the lead's). If one is not, the run **fails** instead of being continued, paused or left waiting: `(Run) ReposLost(reason, now)` fails a running step (or the current group's running members) without continuing its chat, sets `failed` with the reason in `Error` and the log, and keeps `Attempts`: "the worktree of web (/…/web.worktrees/flint-x) is gone: this run cannot go on in all of its repositories. Restore the worktree and Retry, or remove the run" (or "the agent task of web was removed …"). A run that is done or stopped is not looked at. A run whose repositories are all found takes today's path ([After a restart](#after-a-restart)): an agent or review step continues its chat, now with the same `Tasks`. Trust is not part of this check (it can be given back without losing anything): every step start and every continuation checks that each of its folders is trusted, and refuses with the folder named.

**During a run.** Removing one task of the group in the Agent Tasks panel stops a running chat for the group (today's question says so); the next step that works in that repository fails at its start ("the agent task of web is gone"), and Retry fails again until the user removes the run. A run does not repair its group.

**Views, API and cost** (`views.go`, `api.go`, `cost.go`):

- `RunView.Repos []RepoView{Name, Dir, Task, Branch, Base, Worktree, TaskState, PullRequest, Merged}` from the `Host.AgentTasks` call `Runs()` already makes (all repository tasks instead of one; empty for a run in one repository). `StepView.Repos []string` (the names a step works in; empty: all).
- `API.RunChanges(run) ([]RepoChange{Repo, Files int, Ahead int, Note})`: per repository, how many files changed (`changedPaths`, the conditions' read, bounded by its 20,000 paths) and how many commits its branch has beyond its base; fetched by the run tab when shown and on `workflows:changed` for that run, at most every 2 seconds while visible, like `RunCost`. Not part of `Runs()` (git per repository).
- `API.RunCost` sums `Host.TaskUsage` of every repository's task (a step in one repository binds its chat to that repository's task).
- `API.CreatePullRequests(run) ([]PullRequestResult, error)` calls `Host.CreatePullRequests(ctx, tasks, title)`; offered (`Actions` gets `pullRequests`) for a run with `Repos` that is not running a step (done, waiting, failed, paused or stopped) when some repository has commits beyond its base and no pull request.

**Pull requests** (package main, next to `TaskAPI.CreatePullRequest`; `feature.Host.CreatePullRequests(ctx, taskIDs []string, title string) ([]feature.PullRequestResult{Task, URL, Skipped, Error}, error)`):

1. For each task (at most `MaxJoint`, all of one joint group): its branch's commits beyond its base. None: skipped ("no commits beyond main"). A pull request already created: kept, not made again.
2. One native confirmation (`askUser`), Cancel the default: "Create 2 pull requests?", then per repository "api: push flint/x (3 commits) and open a pull request into main", the skipped ones, the title (the run's title) and that each description is the run's task with links to the others; uncommitted changes are not included. No: nothing is pushed.
3. In order, per repository: push and create, as `CreatePullRequest` does (same remote, same GitHub client, the task's `PullRequest` saved). The description is the run's task text and "Part of one change across api, web (a Flint workflow run). The other pull requests are linked in the comments." A failure in one repository is reported for it and the others go on (a pull request cannot be taken back, so there is no all or nothing).
4. Once every repository has a pull request or failed, each pull request made or kept gets one comment (`github.CommentIssue`, the issue comments of a pull request) listing the others: "Pull requests of the same change: acme/web#42, …". Repositories whose remote is not on the configured GitHub host get their branch pushed only if their pull request could be made at all; the result says which failed and why.

**Command line** (`cli.go`):

- `flint workflow run <name> --task … [--repos <folder>,<folder>]`: the other repositories' folders, comma-separated (a folder whose path holds a comma cannot be given here; use the dialog), each resolved against the client's directory like `--folder` (`Call.Path`). The task asked for `flint run start`; Flint's scheme starts runs with `workflow run` and steers them with `run`, so the flag goes on the existing command.
- `flint run show <run>` prints a "Repositories:" block (name, branch ← base, worktree, the task's state, the pull request) and, after each step's line, where it works; `--json` adds `repos` (and `changes`, the `RunChanges`, like `cost`).
- `flint run pr <run>` creates the pull requests (`API.CreatePullRequests`): an acting command, so it is refused to agents' processes like every acting command, and Flint asks in its native dialog anyway.

**UI** (`frontend/src/features/workflows`): `Dialogs.tsx` (the Repositories row; `StartRequest.repos`), `RunView.tsx` (the Repositories card, **Create pull requests…**), `StepFlow.tsx`/`StepDetail.tsx` ("in api, web"), `WorkflowsPanel.tsx` (the names on the row). Labels are pure helpers in `workflows.ts` (`repoLabel`, `stepReposLabel`), tested. Bindings regenerated.

**No new setting.** A run's repositories are chosen at each start; the bound of 10 is `agenttask.MaxJoint`, a security bound like every other limit of joint groups.

### Security

- **Every repository is trusted, every time.** At start each folder and its checkout must be trusted (`checkRun`, and `createJointTasks` again for each checkout and worktree); at every step start and continuation each of the step's worktrees must exist and be trusted, or the step is refused naming the folder. A step's folders are derived from the task store and the run's frozen steps, never taken from the UI or an agent.
- **A step in one repository reaches that repository alone** (its chat is `Alone` in that worktree, no additional folders, the sandbox grants that worktree). **A step in several or all repositories gets every worktree of the group**, as a joint task does (`withJointFolders`): `repos` narrowing it to some of them is an instruction in the prompt, not a fence. A script runs in one worktree, its configuration from that repository's checkout.
- **What later steps run is watched in every worktree.** A script's fingerprint of the files later agents run covers every worktree of the group.
- **The reviewer stays a reviewer.** It reads one repository's worktree alone (`Alone`), with every refusal of today; no command runs. Codex still does not review.
- **Engines that cannot be confined to folders do not get them.** Codex and ACP agents never take a step in several repositories; that is checked at start (and a fallback agent of that kind is not given one), and `RefuseFolders` in their drivers stays the last line.
- **Decisions are unchanged.** The run still has one gate per gate step, and approving, Continue anyway and Check again are the user's on every path. Creating pull requests publishes branches, so it is asked in Flint's native dialog, and the command is refused to agents' processes. No agent tool creates pull requests.
- **Bounded.** 10 repositories per run and per `repos` key, 40 bytes per name, one native question for every pull request of a run, one comment per pull request.

### Tests

- `keys_test.go`, `format_test.go`: `repos` on agent and review steps, `repo` on scripts; each refusal (`repos` on a script, `repo` on an agent step, either on a gate or workflow step, `repos` on the first step, a bad name, a name twice, more than 10); the same `run` in two repositories of a group allowed and in one refused; sub-workflows keep the keys; files without them parse to the same steps (`compat_test.go`'s hash unchanged).
- `taskrun_test.go` (featuretest host): names matched by project name, folder slug and remote slug; an unknown name, an ambiguous name, two repositories with one display name, a script without `repo` in a run with several, the same repository twice, an untrusted folder, a Codex step in two repositories refused with the message, a Codex step in one allowed; script consent listing two checkouts; a file with keys in a one-repository run (matching name runs, other name refused).
- `engine_test.go` (featuretest host), **a run with two repositories**: `CreateJointAgentTasks` called once with both requests and the first step's agent; the run bound to both tasks; the first step by the lead's task; a later agent step with `repos: web` → `StartStepChat` with `Tasks: [web]`; a step in both → `Tasks: [api, web]`; a script with `repo: web` → `RunConfiguration` with web's task; a parallel group of `test` in api and web; artifacts checked in the step's repository (a file in the other repository does not count); `if: changed` with the step's repositories only; a fallback agent on Codex not used for a step in both; `RunCost` summing both tasks; `taskRun` answering for either task; Stop ending every chat.
- `restart_engine_test.go`: **a stored two-repository run with web's task gone, or its worktree stale, or out of the group** → failed with the reason, no `ContinueStepChat` call, `Attempts` unchanged; the same for a paused, waiting and failed run; a done run untouched; all found → continued with `Tasks` set.
- `run_test.go`, `state_test.go`: `stepRepos`, `ReposLost`, validation of `Repos` (bounds, lead equal to `Task`/`Dir`, step names among the run's, script without `repo`), a stored run without `repos` unchanged.
- `cli_test.go`: `workflow run --repos a,b` passes both folders (relative ones resolved against the client's directory); `run show` text and `--json` `repos`; `run pr` is an acting command (refused to an agent's process); a one-repository run's output unchanged.
- `views_test.go`, `prompt_test.go`: `RunView.Repos`, `StepView.Repos`, the repositories section of a later step (all, fewer than all, a reviewer's), none for a one-repository run (prompt unchanged), the first step without a second list.
- Projects: `format_test.go` (`together` with `workflow` accepted), `delegate_test.go`/`workflow_test.go` (Delegate of such an item calls `CreateJointAgentTasks` with the workflow and names, binds one run, rolls back on a refusal; `delegate_project_item` checks through `CheckJointTaskWorkflow`).
- App: `features_tasks_test.go` (joint requests with a workflow planned once, bound, dropped on failure; differing workflows refused), the script fingerprint across the group's worktrees, `CreatePullRequests` against the fake GitHub (one question, skipped repositories, a failure in one going on, comments linking the others, nothing pushed on No).
- `runrepos_test.go`, `engine_repos_test.go`: a review without `repos` defaults to the lead's repository; a fallback agent on Codex is not given a step in several repositories and is given one in one; a done run still offers the pull requests.
- Frontend: `workflows.test.ts` (`repoLabel`, `stepReposLabel`).

### Docs

- This document: the keys in [The file](#the-file)'s table, the key table of [Parallel steps, artifacts and conditions](#parallel-steps-artifacts-and-conditions) (`repos`, `repo`; the group rule), [Project items](#project-items) (`together` with `workflow`), [After a restart](#after-a-restart) (the repositories' check first), and this section's status once built.
- [projects.md](projects.md): the `together`/`workflow` rows, [One agent across repositories](projects.md#one-agent-across-repositories) and Delegate step 5.
- `site/guides/workflows.md`: a section "Run across several repositories" (starting from the dialog, the terminal and a project item; `repos` and `repo` with the example above; how names match; what Codex can take; the reviewer; pull requests; what happens when a worktree is removed or after a restart), and `repos`/`repo` in the keys table; `site/guides/projects.md` (`together` with `workflow`); `site/reference/cli.md` (`--repos`, `run pr`).
- `docs/FEATURES.md` (Workflows: the keys, starting, the run tab, pull requests, the restart rule; its "Not yet" loses "a run across several repositories"; Projects: `together` with `workflow`).
- `site/why-flint.md`: the reason "You need workflows that run across several repositories" goes; what is left (parallel agent steps, schedules across repositories) is said under the remaining reasons only if it is a reason to choose another tool.

### Not yet

- **A reviewer across repositories** (`folder` argument of the review tools, `reviewerDecide` with additional folders): a review step reads one repository, the lead's by default.
- **A chat in some of the group's worktrees** (`StepChatOptions.Tasks`): a step in several repositories gets the whole group.
- **Schedules and `start_workflow` across repositories.** Both start in one folder; a schedule's fingerprint and an agent's start would need the list of folders too.
- **A repository prefix in `artifacts`** (`web:dist/report.json`) and in `changed` patterns: a step names other repositories by its `repos`.
- **`repos` on a `workflow` step**, to run a sub-workflow in some repositories.
- **Reopening a step's chat by hand keeps its folders only when it ran in the lead's worktree** (it then gets the whole group's, as any chat there); a chat that ran elsewhere with additional folders reopens with its own worktree only. Continuing it after a restart keeps its folders.
- **Parallel agent steps** (one agent per repository at the same time): agent steps still run one at a time, also in different repositories.
- **Merging all repositories at once**, and **Create pull requests** for a plain joint group outside a workflow (the same host function could serve the Agent Tasks panel).
- **Naming repositories at the start** (`--repos api=/src/x`): names come from the project, the remotes and the folders.
- **Codex across repositories**, once its per-thread workspace roots are stable and can be confined; ACP agents when the protocol can give folders.
- **Repairing a run whose repository's task was removed**: it fails; a later increment could make the task again.

## The waiting command

Status: implemented (the first slice of "the gate in your pocket", idea 7 of [the feature ideas](../discovery/2026-12-16-feature-ideas.md)). A run that waits at a gate on the headless daemon told nobody: desktop notifications need the app. `workflows.waitingCommand` is a program of the user's that Flint runs when a run starts waiting for them, and that they wire to whatever reaches their phone.

**It is text, one way.** No approve or send-back buttons, no link, no token, and no listener: the hook cannot become a way to decide. Approving stays `run approve` (the native or console yes, `clidecide.go`), unchanged. `waithook.go` names none of `Approve`, `Skip` or the actions, and the payload has exactly the ten keys the test lists.

**The setting** (`settings.go`): an argument list, empty by default. The first entry is the program, checked like an agent's path (`agent.CheckPath`: a bare name or an absolute path, not starting with `-`); at most 17 entries of at most 1,024 bytes, none empty or with a control character. A list that breaks a rule is refused when saved and read as empty: a part of a command is another command. It is a key of the user's `settings.json` like `customAgents` and `customLanguageServers`; no repository file, workflow key, agent tool or command-line command writes settings. The sandbox of agents and script steps denies writes to Flint's folder; an agent the user runs unsandboxed can edit `settings.json` as it can edit `~/.bashrc`, which is the existing limit of every command in that file, not a new one.

**When** (`waitStarted(prev, next)`, called from `engine.change`, the one path a live run changes through): `next` waits for a reason and `prev` did not wait for that reason at that step. The reasons are a gate (`gate`), a failed run (`failed`) and a hold with no time to resume (`limit`): all three stop an unattended run until the user comes, which is what the user at a distance needs to know, and the payload's `reason` tells them apart. A pause the user asked for is not one. Runs loaded at launch (`start`) do not pass through `change`, so a restart announces nothing again (and a step interrupted by the restart is not announced: the user restarted Flint). A re-emitted `workflows:changed` is not a change of the run.

**What is sent** (`waitingPayload`): `version`, `event`, `reason`, `run`, `workflow`, `title`, `step`, `origin` (the kind only), `hint` (a fixed sentence with `flint run show <id>`, and `flint run approve <id>` at a gate) and `at`. Texts go through `textsafe.Plain`, lose their control characters, go through `redact.String` and are cut to 120 bytes after redacting. `Run.Error`, feedback, step output, the log and the description past its first line are left out: they can quote an agent, and a text an agent writes should not arrive on the user's phone looking like Flint's advice.

**How it runs** (`runWaitingCommand`): a goroutine per notification, at most two commands at once and 16 pending (one more is dropped and logged), so the engine never waits. `execpath.Find` and `Resolve` as for agent CLIs (never the working folder), no shell, the home folder as working folder, `waitingEnv` (an allow-list, never Flint's whole environment: the program's job is to send something away), standard input the payload, standard output discarded, the first 200 bytes of standard error kept for the log, its own process group killed after 30 seconds, `WaitDelay` for a child that holds the pipe. A failure is logged once per distinct text (at most 32) and never touches the run. `engine.close` cancels and waits for the commands. Trust: the command is not project code, but what it describes is, so a run whose folder is no longer trusted (`Host.Trusted(run.Dir)`) announces nothing.

**Tests**: `waithook_test.go` (the transitions as a table; once per wait through a real run, not on a change that keeps it waiting, not after a restart; the reasons; redaction, bounds and the exact keys; off, invalid and untrusted; a failure logged once and the run untouched; Close) and `waithook_unix_test.go` (a shell script as the command: arguments unchanged, the environment, standard input, the error's first line redacted, a flood on standard error, a missing program, the timeout with a child that outlives the script).

**Not yet**: buttons or any answer from the phone (it needs a design that keeps "an agent cannot answer"), a webhook Flint calls itself, an excerpt of the evidence, a notification for a chat's open permission question, a test button in Settings, a status of the last delivery.

## What you are approving

Status: implemented (a first slice of idea 2 of [the feature ideas](../discovery/2026-12-16-feature-ideas.md): no diff sorted by risk yet; the evidence per acceptance criterion that opens the card is in [evidence.md](evidence.md)). At a gate the run tab showed the gate's text and **Show changes**; nothing next to Approve said what the run produced, though Flint knew it.

**What the user sees.** While a run waits at a gate, a card **What you are approving** sits under the header and its Approve button, one line per fact: the files changed with `+`/`−` totals (per repository in a run across several); how many of them you marked reviewed in the Agent Tasks panel with their content unchanged since ("Reviewed by you: 2 of 12 files", shown whenever files changed, also at 0; never a warning); how many changed files lie outside the requested scope, the first three named and "and N more"; when the task's file list was cut, that only the first files were checked; the other live tasks of the repository that changed some of the same files, with how many; each review step's verdict before the gate ("review passed", or "review failed" for one the user continued past); the steps work was sent back to and how often; the steps continued past a failure and those whose condition did not hold; the files kept per step (and how many were not kept); the cost so far. A line with nothing to say is left out. What could not be read (the worktree is gone, git failed) is said in its line, never shown as "no files changed", and overlaps that could not be compared say so. Lines with a place to go have a button that already existed elsewhere: **Show changes** (the Agent Tasks panel at the task, where the scope marks and the overlap warning are) or **Show step** (selects the step, as clicking its block does). Lines that need a look (outside the scope, shared files, a failed review, a failure continued past) carry a warning-coloured label.

**It is information only.** Nothing in the summary decides (the reviewed count included: Approve is the same at 0 of 12 as at 12 of 12): `Run.Approve`, the action set (`RunView.actions`), `clidecide.go` and who may approve are unchanged; the card neither enables nor disables nor pre-selects Approve, and reading it changes no run (tested). `flint run approve` asks in Flint exactly as before.

**One function** (`gate.go`): `API.GateSummary(run)` refuses a run that does not wait at a gate (`errNotAtGate`), reads each repository's task through the host and builds a `GateSummary{gate, repos, reviews, sentBack, continued, notRun, artifacts, cost}` from the run's records (`gateSummary`, pure: only steps before the gate count; a review's verdict is its record: done is a pass, done with `Skipped` a fail continued past) and `RunCost`'s total. The run tab and `flint run show` both call it; the frontend words it in `features/workflows/gate.ts` (`gateLines`), the CLI in `cli_gate.go` (`gateCLIText`), with the same facts in the same order.

**The seam for task facts.** What a task changed, what lies outside its scope and which tasks overlap live in package main (`TaskAPI.Changes`, `scopeChanges`, `TaskAPI.Overlaps`). A new, read-only host method `feature.Host.TaskChangedFiles(ctx, task) (ChangedFiles, error)` (`features_changes.go`) calls those two functions and returns counts (`Reviewed` among them: the listed files whose reviewed mark still matches their content), `Truncated`, `Scoped`, `Outside`, `Overlaps{Task, Title, Files, More}` and `OverlapNote`. It was chosen over composing the facts in the frontend from the panel's two calls because then the CLI would have needed its own path to the same facts in package main; with the host method one Go function serves the run tab and the command line, the scope stays whatever `Changes` says it is (a profile's scope today, a task's expected paths when they exist), and the workflows module still reaches the app only through `feature.Host`. The fake host answers it with `SetChangedFiles`.

**Bounds and cost.** Three names per line (`gateNames`; the rest counted), 120 characters per name or title, 300 per note. `Changes` lists at most 500 files (the counts cover all; `Truncated` says the outside list may be short), overlaps list 20 shared files per pair, and both run git with the task API's timeout. Nothing is computed with the run list: the card reads `API.GateSummary` while the run tab is visible at a gate, again on `workflows:changed` and `tasks:changed`, at most every 3 seconds (`followGateSummary`); `run show` reads it only when the run waits at a gate.

**Command line.** `flint run show <run>` prints an "At this gate:" block after the run's text when it waits at a gate, and `--json` adds the summary under `gate` (absent otherwise). It stays a reading command, open to agents.

**Tests**: `gate_test.go` (the records: reviews, sent back, continued, not run, artifacts, a step after the gate ignored; bounds; an unreadable task said; the CLI words; `API.GateSummary` only at a gate and changing nothing), `cli_test.go` (`run show` text and `--json` `gate`, none before the gate, open to agents, the run unmoved), `features_changes_test.go` (the host's read against real worktrees: counts, overlaps with titles, a gone worktree and an invalid id are errors), `gate.test.ts` (wording, order, left-out lines, targets, attention).

**Not yet**: a diff ordered by risk (idea 2), the summary in `flint run approve`'s own dialog and in the waiting command's payload.

## Not yet

- A run across several repositories is built ([One run across several repositories](#one-run-across-several-repositories)); what it leaves out is listed there (schedules and `start_workflow`, a reviewer across repositories, a chat in some of the group's worktrees, a repository prefix in `artifacts`).
- Parallel agent steps, other rules for a group, patterns in `artifacts`, conditions that combine: see [Not yet (after this increment)](#not-yet-after-this-increment).
- A step chat's model after a restart, a model for a whole run or a sub-workflow: see [Models and cost](#not-yet-after-this-increment-1).
