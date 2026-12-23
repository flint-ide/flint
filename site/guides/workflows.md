# Workflows

A workflow is a repeatable way to deliver a change: a short list of steps that agents, scripts and you take in order, the same way every time. It is one Markdown file. A typical one has an agent write a plan, an agent implement it, a script run your tests, a second agent review the change, and then waits for you to approve.

The point is that the plan, the tests, an independent review and your approval are steps of the file, not things you hope the agent remembers. When the agent skips a step, the run does not go on. When a check fails, the work goes back to the step that can fix it, with the reason. And the decision to accept the change is a step that only you can take.

A workflow runs as an [agent task](ai-agents.md#agent-tasks-agents-in-parallel): its own branch and worktree, so it never touches the files you have open. Nothing about a run is hidden. Every agent step is an ordinary chat tab, every script step is an ordinary run tab, and the result is an ordinary agent task that you review, merge or turn into a pull request.

## Your first run

Flint has two workflows built in: `feature` (plan, implement, test, review, approve) and `bug-fix` (reproduce, fix, test, review, approve). You need a folder that is open in Flint, is a git repository and is [trusted](restricted-mode.md), and an agent installed (Claude Code or Codex, see [AI agents](ai-agents.md)).

1. Open the **Workflows** panel on the activity bar (it sits after Agent Tasks), or choose **Show Workflows** in the command palette (`⇧⌘P`). Under "Workflows in <your folder>" you see `feature` and `bug-fix`, each with its steps counted.
2. Click **Run…** on `feature`. (The **＋** button in the panel's header, and **Run Workflow…** in the palette, open the same dialog.)
3. The dialog shows the workflow's steps as a row of cards: Plan, Implement, Test, Review, Approve. Under **What should be done?** describe the change, for example "Add a --verbose flag that prints each file as it is processed". Every step gets this text. Pick the **Agent** that takes the steps that name none of their own.
4. Click **Start**. Flint makes a branch and a worktree, like New Agent Task, opens the run in a new tab and starts the first step.

The first step, Plan, is an ordinary chat in the new worktree. Open it from the run tab (see below) if you want to watch the agent work. When it ends with `RESULT: DONE`, the run goes on to Implement, then to Test, where Flint runs your project's tests, then to Review, where a new chat of another agent checks the change. If the tests fail or the review finds problems, the run goes back to Implement with the findings and tries again. Finally it reaches Approve and waits for you.

While you wait for it, work as usual. A run that needs you shows up in three places: the **Needs you** group at the top of the Workflows panel, a badge on the panel's activity bar button, and "Workflows: 1 needs you" in the status bar (a click opens the run).

### Which tests the Test step runs

The Test step of the built-in workflows runs the run configuration named `test` from `.flint/run.json`. Without one, it runs the first of these the project has at its top: the Makefile's `test` target, the `test` script of `package.json`, or `go test ./...` with a `go.mod`. The dialog shows the command before you start.

In a project with none of them, and on a system without a [sandbox](#the-sandbox) while the sandbox is on, the workflow runs without the step, and the dialog and the run's log say so. To have it, add a run configuration named `test` ([how](#add-a-test-step)).

## Reading the run tab

The run tab is the one place a run is steered from.

- **The toolbar** has the run's title, its state (Running, Waiting, Failed, Paused, Done or Stopped) and the buttons that make sense right now.
- **The row of cards** is one card per step: its number and title, its kind (Agent, Script, Review, Your approval or Workflow), who takes it, its state (Not started, Running, Done, Failed or Skipped), "Attempt 2" when it was taken again, and "fails → back to Implement" when a failure sends the work back. The card the run is at is highlighted. Click a card to see that step below.
- **Model and cost** show on each card ("opus · 412k tokens · $3.10"; `≈$3.10` when Flint estimated the price because the agent reported none), in the toolbar (the whole run) and in a **Cost** card, which also lists what other chats in the task used. The figures come from [Usage](settings.md#usage) and update while the tab is shown. When some tokens have no price, or the run forgot its oldest chats, the card says so in words.
- **A step's details** are its text, the end of what the agent said or the script printed, and **Open chat** (agent and review steps) or **Open run tab** (script steps), which take you to the real chat or run.
- **Task** is what you asked for, with **Open task** (the folder and the chat) and **Show changes**, which opens the task in the Agent Tasks panel with the changed files, Merge and Create PR.
- **Log** lists what happened, with times.

You can take over at any time: the step's chat is a chat. Click **Pause**, talk to the agent in its tab, then **Resume**.

## When it waits for you

A run stops and shows its state when it needs a decision. The buttons are:

| Button | When | What it does |
|---|---|---|
| **Approve** | Your approval is awaited | The step passes and the run finishes (or goes on). Read the [evidence](#see-the-evidence-for-each-criterion) and the diff first: **Show changes**. |
| **Send back…** | Waiting, failed or paused | Asks which earlier agent step to take again and for a note ("What should be different this time?"). That step and the ones after it run again, and the note goes to its agent. |
| **Check again** | An agent or review step failed and has a chat | Reads the end of the step's chat again, for after you answered the agent there. A result line of `RESULT: DONE` (or `PASS` for a review) passes the step and the run goes on; `RESULT: FAIL` from a review sends the work back as usual; otherwise the run stays failed. |
| **Retry** | A step failed | Takes the failed step again, in a new chat. |
| **Continue anyway** | A step failed | Counts the failed step as passed and goes on, after you confirm. |
| **Pause** / **Resume** | Running / paused | Pauses the run before its next step; the step that is running ends first. |
| **Stop** | Any state but Done | Stops the running chat turn or script and ends the run. The agent task and its files stay. |
| **Remove** | The run is over | Forgets the run. The agent task and its files stay. |

Two cases need more explanation.

**A step fails.** A `script` or `review` step with an `on-fail` line sends the work back by itself, up to `workflows.maxAttempts` times per step (3 by default, Settings ▸ Workflows ▸ Tries per step). After that the run is Failed and waits for you. Read the error under the toolbar and the step's output, then choose Send back…, Check again (an agent or review step, after you answered it in its chat), Retry or Continue anyway.

**An agent ends without a result line.** Agents sometimes stop early, often saying they wait for tests or a watcher they left running in the background, which cannot wake a turn that is over. Before such a step waits for you, Flint asks the same chat to finish: to run what is left in the foreground and end with its result line. It does this up to `workflows.nudges` times per attempt (2 by default, Settings ▸ Workflows ▸ Ask again without a result; 0 turns it off), and each ask is a line in the run's log. A reviewer that gives no verdict is asked the same way.

**An agent step asks a question.** An agent step passes when the agent ends with `RESULT: DONE`. If it ends with `RESULT: BLOCKED`, or with no result line (it may simply have asked you something), the run waits with the agent's last lines. Answer in that step's chat, then click **Check again**: Flint reads the end of the chat once more and, when it now ends with `RESULT: DONE`, the step passes and the run goes on. **Retry** starts a new chat that has not seen your answer; **Continue anyway** counts the step as passed without checking.

**A step waits for your answer.** Sometimes an agent asks before it does something (a command your settings do not allow by themselves, say). The step's card then reads **Waiting for your answer**, the run counts as needing you in the Workflows panel, and the step's detail shows what the agent wants to do with **Allow once** and **Reject**. The same question shows in the step's chat, also in a window you opened later. From a terminal:

```sh
$ flint chat questions
CHAT      AGENT   REQUEST   WAITING  WHAT
7c1e0a92  claude  toolu_01  4m       Run: npm install left-pad   (~/src/app/.flint-worktrees/fix-login)
$ flint chat deny 7c1e0a92 toolu_01
Denied.
$ flint chat allow 7c1e0a92 toolu_02   # Flint asks you first, in its own dialog
```

`flint run show` names the question a run waits on, with the command that answers it.

### See the evidence for each criterion

Say in the task, or in the [project item](projects.md#items), how to tell that the work is done:

```markdown
Limit POST /checkout per customer.

## Acceptance criteria
- The 101st request in a minute gets a 429
- The limit can be changed in the settings
```

The agents of the run are told these criteria, and each one says what shows that a criterion is met. When the run waits for your approval, the card **What you are approving** starts with the list, and you know where to read the diff:

| State | What it means |
|---|---|
| **Missing** | Nothing shows this criterion, or the step that should did not run or did not pass. |
| **Out of date** | A script step or check passed, but the code changed since, changed while the script ran, or is not all committed. |
| **Claimed by the agent** | The agent says so, in its own words. Flint checked nothing. |
| **Checked by Flint** | A script step of this run passed, or a [check](#let-flint-ask-your-server-or-database) gave what you expected, and the code is still the code it ran on. |

**Show step** opens the step's output or the file it wrote, **Show changes** the diff. `flint run show <run>` prints the same list. Approve works the same whatever the list says: the decision is yours.

What to know about it:

- **"Checked" means that the step passed, not that it shows the criterion.** The agent chose the step. If you doubt that the tests cover a criterion, look at the tests.
- **An agent can name the one test that covers a criterion** when the step lists its tests: `go test -v`, `node --test`, `jest --verbose`, `vitest --reporter=verbose` or `pytest -v`. The row then says what the step's output says of that test. A test that failed or was skipped shows nothing, even when the step passed.
- **Check test** next to such a criterion tells whether the test [notices the change](ai-agents.md#check-that-the-tests-notice-the-change): Flint runs it in a copy of the worktree, with the change and without. The result is a line under the criterion. It doesn't change the state, and it approves nothing. On the command line it is `flint run testcheck <run>`.
- **Only a [script step](#add-a-test-step) or a [check](#let-flint-ask-your-server-or-database) can be checked.** In the built-in workflows that is the [Test step](#which-tests-the-test-step-runs); in a project without it, every criterion is claimed or missing. A reviewer's verdict and a file an agent wrote count as claims.
- **A file counts when the script wrote it**: name it under [`artifacts`](#ask-a-step-for-a-file), and delete an old copy or write it anew each time.
- **A script that leaves new files makes its own result out of date**, because the code is no longer what it started with. Add such files to `.gitignore`, or name them under `artifacts`.
- The criteria are read when the run starts. Editing the item later, by you or by an agent, changes the next run.
- The list needs that heading, at any level. At most 20 criteria are followed; the card says how many were left out.

### When the run is done

Click **Show changes**. The result is a normal agent task: review the diff, then Merge or Create PR from the Agent Tasks panel.

## Look at a workflow before you run it

In the Workflows panel, click **View** on a workflow (or its name). The tab shows its steps as cards joined by arrows: who takes each step, what a script step runs, and where the work goes back when a check fails. Click a card to read that step's text. **Run…** in the tab starts a run.

## Write your own workflow

Choose **New Workflow…** from the `⋯` menu of the Workflows panel (or the palette). Give it a name (lowercase letters, digits and dashes). Flint writes a starter file to `.flint/workflows/<name>.md`, opens it, and the file is shared with your team through git. A workflow for yourself only goes in the `workflows/` folder of Flint's config directory. A repository's file wins over a personal one, and a personal one over a built-in of the same name.

Here is a workflow that plans, implements, runs the tests, has the change reviewed and waits for approval:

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

Line by line:

- **`---` … `---`** is the front matter. It has one key, `description`, which the panel and the Run Workflow… dialog show.
- **`## Plan`** starts a step. The title is its name. Every `##` line is a step, taken in order.
- **`agent: planner`** is a key. The lines right after a title, up to the first empty line, are the step's keys. Here `planner` stands for an agent that takes this step: any agent name, such as a [defined agent](ai-agents.md#defined-agents). Without an `agent` key, the agent you picked when you started the run takes it.
- **The text after the empty line** is what the agent is told. Every agent step also gets your task. A step with no `type` is an `agent` step: a new chat in the task's worktree gets the text, and the step passes when the agent ends with `RESULT: DONE`. Flint adds that instruction itself.
- **`## Implement`** has no keys, so it is an agent step by the agent you picked.
- **`type: script`** makes `Test` a step that no agent takes. **`run: test`** names a run configuration, by name. Flint runs it in the worktree, in a run tab, and the step passes when it exits with 0.
- **`on-fail: Implement`** says where the work goes back when this step fails: to the earlier agent step `Implement` (its title or its id), with the end of the script's output as the reason.
- **`type: review`** makes a new chat of another agent review the change. It passes when the reviewer ends with `RESULT: PASS`; otherwise its findings go back to `Implement`.
- **`type: gate`** is a step for you. The run waits until you click Approve.

A fifth kind, `type: workflow` with `workflow: <name>`, runs another workflow's steps in its place (at most 3 levels, no cycles). More keys are optional: `parallel` ([Run checks at the same time](#run-checks-at-the-same-time)), `artifacts` ([Ask a step for a file](#ask-a-step-for-a-file)), `if` ([Run a step only when it is needed](#run-a-step-only-when-it-is-needed)), `repos` and `repo` ([Run across several repositories](#run-across-several-repositories)), and `request`, `query`, `server` and `environment` on a gate ([Let Flint ask your server or database](#let-flint-ask-your-server-or-database)). The limits: 30 steps after sub-workflows are put in, 64 KiB per file, 16,000 characters per step, and the first step must be an agent step. A file that breaks a rule is listed under **Problems** in the Workflows panel with the reason and is not offered.

A workflow file holds names, not commands: the agents and run configurations you already have. It cannot define a command line, an environment or a permission.

## Add a test step

A `script` step runs a [run configuration](run-debug-test.md#run-configurations) by its `name`: one from `.flint/run.json` or one Flint detects in the folder. The name `test` works without a configuration when Flint [finds the project's tests](#which-tests-the-test-step-runs). To add a test step:

1. Make sure the run configuration exists, for example in `.flint/run.json`:

   ```json
   { "configurations": [ { "id": "test", "name": "test", "type": "make", "target": "test" } ] }
   ```

2. Add the step to the workflow:

   ```markdown
   ## Test
   type: script
   run: test
   on-fail: Implement
   ```

Flint reads the configuration from the checkout the run started from, not from the task's worktree, so an agent cannot rewrite the command a later step runs. Save and commit the run configuration before you start.

The first time you start a workflow with a script step in a repository, and you have switched the [sandbox](#the-sandbox) off, Flint asks whether to run scripts without a sandbox there. It shows the command line the step will run; your answer is kept for that repository. With the sandbox on, which is the default, Flint asks nothing.

**First run in a Go or npm project.** The step runs in the [sandbox](#the-sandbox), which writes only in the run's folder, its own temporary folder and the shared temp folders, and reaches only its own loopback, so local test servers work. A first failure is usually a cache or a download. Go gets an empty build cache in the step's temporary folder, so `go test` works but compiles everything each time; to make it faster, add your own cache folder under **Settings ▸ Workflows ▸ Extra folders a script may write**: `~/Library/Caches/go-build` (macOS) or `~/.cache/go-build` (Linux). For npm add `~/.npm` if it asks for it. Set **Network in the sandbox** to **Full network** if the test downloads dependencies, and turn on **Pseudo-terminals** or **Unix sockets** if its tests open them. A failed sandboxed step names what was refused, and the setting that allows it, in the run's error.

`on-fail` decides what a failure does. With it, the work goes back to that agent step with the reason and the steps from there run again, until the step passes or has been taken `maxAttempts` times. Without it, a failed step makes the run Failed at once and waits for you.

A script step is also what Flint checks your [acceptance criteria](#see-the-evidence-for-each-criterion) against. For a question a request can answer, there is a shorter way: the next section.

### See a screenshot at the approval

A ready recipe with the project's own Playwright, step by step: [Get screenshots at the approval](../how-to/screenshots-at-the-approval.md).

Let the script step that takes the screenshot leave it: `artifacts: shots/limit.png` ([Ask a step for a file](#ask-a-step-for-a-file)). When an agent names it as evidence for a criterion (`file shots/limit.png`), the picture is in that criterion's row. Click it to see it large, and once more for its actual size.

Flint knows which step made the picture and on which code. Whether it shows what it should is yours to judge. An SVG, WebP or BMP appears after you click **Show**. A file may have up to 1 MiB unless you raise **`workflows.artifactMaxKiB`**.

### Let Flint ask your server or database

An approval step can name requests from a [`.http` file](http-client.md) that Flint sends itself when the run gets there, and what you expect back:

```markdown
## Approve
type: gate
server: dev server
environment: dev
request: api/limits.http#Over the limit expects 429, header Retry-After, json error.code is limit
request: api/limits.http#Health expects 200
```

- `request` names a file in the repository, `#`, and the name after `###`. After `expects` comes the status (`429`, or `4xx`), then, separated by commas, whatever else must hold: `header <name>`, `header <name> is <value>` or `contains <value>`, `body contains <value>`, `json <path> is <value>`. Put a value with a comma in double quotes. Up to 8 checks per step.
- `server` is a [run configuration](run-debug-test.md) that Flint starts on the run's code, waits for, and stops when the requests are answered. Nothing else may use its port meanwhile. Without `server` Flint asks whatever answers, and then cannot say which code that is: the best a check can be is **Out of date**.
- `environment` picks an environment from `http-client.env.json`. Flint reads it from your checkout, so your private tokens work and an agent cannot redirect them.

A query works the same way:

```markdown
query: checks/orphans.sql on Local replica expects no rows
query: checks/totals.sql on Local replica expects 1 row, total is 1200
```

It is one reading statement in a `.sql` file, run on a [connection](databases.md) you saved, by its name. You can expect `no rows`, `<n> rows`, `at least <n> rows` and `<column> is <value>` in the first row. The rules are those for agents: turn on **Run SQL queries** in **Settings ▸ Agent Context**, and set the connection to read-only. The run keeps the first 5 rows of the result.

The answers are in the card **What you are approving**: an agent can name a check as evidence for a criterion (`check over-the-limit`), and the rest are listed under **Checks**. **Show answer** shows the start of what came back, **Check again** asks once more (`flint run evidence <run>` in the terminal).

**Commit the file before you start the run.** Flint sends or runs by itself only what was committed then. A request or query that the run added or changed waits for you: **Check again…** shows it and goes on after your yes.

On Linux, Flint reaches a server in the sandbox only with **Settings ▸ Workflows ▸ Network in the sandbox** set to **Full network**.

### When a script fails

Flint keeps the whole output of every attempt of a script step with the run: up to 1 MiB each, with secrets redacted. A longer output keeps its beginning and its end, with a line saying how much was left out between. The last 5 attempts of each step are kept, and they count toward the run's 32 MiB like the files steps leave. They are removed with the run.

When a script exits with an error, Flint looks for failing tests in what it printed, and the step's detail shows them in a **Failures** pane. Flint recognises:

- `go test`: the `--- FAIL:` lines with the lines under them, packages that failed, build and vet errors, panics, and `-race` reports (which code raced);
- `node --test`, tape, node-tap and other TAP output: `not ok` with the message or error, the expected and actual values and where it failed;
- pytest: the `FAILED` and `ERROR` lines of its short test summary;
- jest and vitest failures.

**Full output**, above the end of the output, shows everything Flint kept. When there are several attempts, a menu picks one. **Back to the end** returns.

When `on-fail` sends the work back, the agent is told the failures first, then the end of the output, then the command that prints all of it, `flint run log <run> <step> --attempt <n>`. When Flint recognises no failures, the agent gets the end of the output, as before.

## Run checks at the same time

Steps that only check the work can run side by side: give them the same `parallel` name and put them next to each other.

```markdown
## Test
type: script
run: test
parallel: checks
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
```

The three start together, each in its own run tab or chat, and the diagram draws them as one column under **At the same time**. When the last of them ends, Flint decides for the group:

- **Every step passed** (or was left out by its condition): the run goes on after the group.
- **A step failed and cannot send the work back** (a reviewer's `RESULT: BLOCKED` or no verdict, a script you stopped, a step without `on-fail`, or one that used up its attempts): the run is Failed and its error names every failed step. **Retry** takes again only the steps that did not pass; **Continue anyway** passes every failed step of the group (the dialog names them).
- **Every failed step has `on-fail`** and attempts left: the work goes back once, to the earliest of their `on-fail` steps, and that agent is told what each failed step said, all at once.
- **A step was stopped by a usage limit** and nothing failed: the run is paused by the limit, and **Resume** starts only that step.

A failing step does not stop the others: what they find goes back to the agent too. Only `script` and `review` steps can run at the same time: two agents would edit the same worktree, and an approval waits for you alone. A group has 2 to 6 steps, its steps stand next to each other, and two scripts of one group cannot run the same configuration. A reviewer that runs next to a script is told that files may change while it reads.

## Ask a step for a file

`artifacts` names the files an agent or script step must leave in the worktree, separated by commas:

```markdown
## Plan
artifacts: PLAN.md

Write the plan to PLAN.md. Do not change code.

## Test
type: script
run: test
artifacts: reports/junit.xml
on-fail: Implement
```

When the step would pass, Flint checks each file: it must be in the worktree (not a link, not outside it), not empty, and at most **Settings ▸ Workflows ▸ Largest file a step may leave** (1 MiB by default). A script step that misses one fails like a non-zero exit, so `on-fail` sends the work back with the reason ("the step did not leave reports/junit.xml"). An agent step that misses one waits for you: ask the agent in its chat to write the file and choose **Check again**, or choose **Retry**, whose new chat is told what was missing.

Flint keeps a copy of each file with the run (at most 32 MiB per run, removed with the run). The step's detail in the run tab lists the files with their size: **Show** shows the copy, an image as a picture and everything else as plain text, **Open in worktree** opens the file as it is now. Later steps are told which files earlier steps left ("PLAN.md (from Plan)"); they read them in the worktree. From the terminal, `flint run artifact <run> --step plan --path PLAN.md` prints the copy.

## Run a step only when it is needed

`if` makes a step run only when a condition holds. When it does not, the step is **Skipped**, with the reason, and the run goes on.

- `if: changed docs/**, *.md`: the step runs when a file the task changed matches one of the patterns. "Changed" is everything the task's worktree changed since it branched: commits, uncommitted edits and new files that are not ignored. `*` and `?` match within a name, `**` across folders; a pattern without `/` matches a name in any folder, one with `/` matches from the top.
- `if: not changed *.go`: the step runs when no changed file matches.
- `if: Test continued`: the step runs when you chose **Continue anyway** past the earlier step `Test`. `passed` means the step passed by its own result, `skipped` that its own condition left it out; `not` before the step turns it round (`if: not Lint passed`).

A condition is read each time the step starts, so after a send-back it looks at the new work. An approval step always waits for you, so it cannot have `if`; nor can the first step.

**Use `changed` for extra checks, never for the check that must always run.** What changed is decided by the agent's work: an agent that puts its change outside a pattern leaves out a step that names it. When Flint cannot tell what changed (git fails, more than 20,000 files), the step runs, and the run's log says why.

## Choose a model per step

Not every step needs your strongest model. `model:` picks the model of a step's chat:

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
```

- A **tier**, `fast`, `balanced` or `strong`, works with any agent: it means the model you set for that tier in **Settings ▸ Agents** (Claude Code starts with `haiku`, `sonnet` and `opus`; Codex has no defaults, so a tier you did not map leaves the step on the agent's own model, and Run Workflow says so).
- A **model name** (`model: claude-haiku-4-5`) belongs to one program, so the step needs `agent:` naming `claude`, `codex` or a [defined agent](ai-agents.md#defined-agents) with an `engine`. Flint refuses to start a run that has a model name with an agent that runs on more than one.
- `model` is for agent and review steps. Script, approval and workflow steps have none.

**Which model wins**: the step's `model`, then the model of the [defined agent](ai-agents.md#defined-agents) that takes the step, then the model of the run's agent from Settings ▸ Agents, then the CLI's own default. If the agent you start a run with is Codex and a step asks for `strong`, which you did not map, the next layer decides.

**What the built-in workflows choose**: planning, reproducing a bug and the review are on `strong`, because they decide whether the work is right: a weak plan or a missed bug costs far more than the tokens it saves. Implementing or fixing from a written plan is where most tokens go, and does well on `balanced`. Use `fast` for mechanical steps such as a changelog entry. Keep review on a strong model: a reviewer that is weaker than the implementer misses what the implementer got wrong.

Run Workflow… shows the model each step will use with the agent you picked. To ignore every `model:` and run all steps on the run's agent, turn off **Use each step's model** in **Settings ▸ Workflows** (`workflows.useStepModels`).

## When the agent hits a usage limit

A usage limit is not a failure. When an agent's provider refuses for its quota (a subscription limit, a rate limit, no credits), or Flint's own daily budget (`usage.pauseOverBudget`) is spent, the run is **Paused** with a message such as "Paused: codex reached its usage limit". The step goes back to not started and the start does not count as an attempt. Click **Resume** to take the step again.

Two settings in **Settings ▸ Workflows** can do it for you:

- **Agent for a usage limit** (`workflows.fallbackAgent`): another agent takes the step at once if the first reached its own limit. A step that works in several repositories is not given to a fallback agent other than Claude Code: the run is held instead. The step card then says "instead of <agent>". If that one hits a limit too, the run pauses.
- **Resume after** (`workflows.resumeAfterMinutes`, at most 720): a paused run goes on by itself after that many minutes, at most 12 times per step. `0` means it waits for you.

Flint does not read when a provider's limit resets, so choose a wait that fits your plan. Flint's own budget always pauses the run.

## If Flint restarts

When Flint quits while an agent or review step is working (you close it, `flint daemon` is restarted, the computer reboots), the next start **continues that step's chat**: Flint reopens the agent's own conversation and tells it "Flint restarted while you were working on this step. Check the state of the worktree and continue the step from where it stopped", with the step's result line. The agent keeps everything it knew, and the step does not count a new attempt. The run's log says "Flint restarted while this step was running: continuing its chat", then "Continued the step's chat after the restart".

Flint never continues on its own:

- a run you paused, or asked to pause: its step fails and waits for you;
- a run waiting for your approval: a gate stays a gate;
- a script step or a group of steps running together: they fail, and **Retry** runs them again;
- a run across several repositories one of whose worktrees is gone: the whole run fails ([Run across several repositories](#run-across-several-repositories));
- a step continued 3 times in the same attempt.

When the chat cannot be continued (the agent cannot resume earlier conversations, the conversation is gone, the folder is no longer trusted), the step fails as before and the log says why: "Could not continue the step's chat after the restart (…): Retry takes it again". **Retry** then starts a new chat. When Flint's usage budget or the agent's usage limit refuses, the run pauses instead, as it does for a step that starts: **Resume** (or **Continue anyway**, or **Resume after**) takes the step again in a new chat, without counting an attempt.

Some agents reopen a conversation under a new id. The continued chat then shows as a new tab, and the tab you had of the old conversation stays as it was.

To turn this off, clear **Continue an agent step's chat after Flint restarts** in **Settings ▸ Workflows** (`workflows.resumeInterrupted`): a step that was running then fails at the next start, and Retry takes it again.

## Run across several repositories

One run can change an API and its client together: **one plan, one review and one approval for a change in 2 to 10 repositories**, each with its own branch, worktree and pull request. A run in one repository works as it always did, and a workflow file needs no change to run in one.

**Start it** from any of three places:

- **Run Workflow…** shows a **Repositories** row when other folders are open in the window. The folder you started from comes first; check the others. Flint checks each one: it must be trusted, in a git repository, and a repository of its own.
- **`flint workflow run <name> --task … --repos <folder>,<folder>`** from the terminal. The first repository is `--folder` or the current directory; the others are resolved against it like `--folder`. A folder whose path contains a comma cannot be given here; use the dialog.
- **A [project item](projects.md#one-agent-across-repositories) with `together: true` and `workflow:`** starts one run across the item's repositories when you Delegate it.

Each repository gets an [agent task](ai-agents.md#agent-tasks-agents-in-parallel) of its own (a branch, a worktree, Merge, Create PR, Remove), made together as a group that takes one slot of the queue. The first repository is the lead. The group's first chat, the workflow's first step, works in every worktree at once, as one agent across repositories does.

**Say where each step works** with `repos` on an agent or review step and `repo` on a script step. Names are repository names, comma-separated:

```markdown
## Plan

Write PLAN.md: the endpoint in api and its caller in web.

## Implement api
repos: api

Implement the endpoint described in PLAN.md. Commit.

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

## Review web
type: review
repos: web
on-fail: Implement web

## Approve
type: gate
```

- **`repos`** (agent and review steps, not the first) lists the repositories the step works in. Without it a step works in all of them. A step in **one** repository runs its agent in that repository's worktree alone: it sees no other. A step in several, or in all, is the group's chat: the agent is given every worktree of the run (Claude Code's `--add-dir`) and told in its message which repositories this step is about and which it must leave alone. That narrowing is an instruction, not a fence; only a step in one repository is confined to it.
- **`repo`** (script steps) is the repository the script runs in. Its run configuration comes from that repository's checkout. It is **required** when the run has more than one repository, and the same configuration may run in two repositories at once in a [parallel group](#run-checks-at-the-same-time) (one worktree each).
- **A review step reads one repository**: the one it names with `repos`, else the first (the lead's). The built-in `feature` and `bug-fix` workflows therefore run across repositories, but their Test step and their review cover only the first repository; write one review step per repository to review each. (A reviewer across repositories is not built yet.)
- The first step has no `repos`: it is the group's own first chat and works in all of them.
- A workflow with `repo` or `repos` that is started in a single repository needs that repository to be named (or aliased) accordingly, otherwise Flint refuses to start it.

**How names match.** A name is lowercase letters, digits and dashes, at most 40 characters. Flint matches it when the run starts, because the file cannot know which repositories a run gets. A repository answers to its project's repository name when the run comes from a project item, otherwise to the name of its checkout folder and to the last part of each of its remotes' URLs without `.git` (`git@github.com:acme/api.git` is `api`). The remote's name is the same on every teammate's machine, so a team's file can say `api` whatever the local folder is called. A name that matches no repository of the run is refused, with the repositories listed; a name that matches two, or two repositories with the same name, is refused too. A file that names a repository still runs in one repository if the name is that one.

**Files and conditions.** A step's `artifacts` are relative to the first repository the step names (the lead's for a step in all of them), and later steps are told which repository a file is in. An `if: changed …` condition reads the changed files of the step's repositories, each against its own base. For "only when web changed", give the step `repos: web` with `if: changed **`.

**Which agents.** A step in several repositories needs Claude Code, the only agent that can be given several folders. Codex and custom agents may take a step in **one** repository (`repos: web`); Flint refuses to start a run where such an agent would take a step in several, and says which step.

**The run tab** gets a **Repositories** card: each repository's branch (from its base), how many commits and changed files it has, its task's state, **Show changes** (the Agent Tasks panel at that repository's task) and its pull request once there is one. Step cards say where the step works ("in api", "in web, api"), and the panel's row names the repositories ("api + web").

**Pull requests.** When the run is not taking a step, **Create pull requests…** (or `flint run pr <run>`) opens one pull request for each repository whose branch has commits beyond its base and none yet. Flint asks once in its own dialog, listing every branch it will push and every repository it leaves out; No pushes nothing. Each description is the task, [what Flint recorded](ai-agents.md#what-a-pull-request-says) in that repository and a note that the pull requests belong together (`flint run pr <run> --preview` prints them), and when all are made, each gets a comment linking the others. A pull request cannot be taken back, so if one repository fails, the others still go on and the result says which failed.

**If a worktree goes missing.** Removing one task of the group in the Agent Tasks panel stops the group's chat; the next step in that repository fails naming it. After Flint restarts, a run across several repositories first looks for every repository's task and worktree: if one is gone (or its task left the group) the run **fails** with the reason ("the worktree of web (…) is gone: this run cannot go on in all of its repositories"), and no step is continued. Restore the worktree and **Retry**, or remove the run. A run that is done or stopped is not looked at. A repository that is no longer trusted refuses the step that needs it, naming the folder.

**Safety.** Every repository must be trusted, when the run starts and at every step. A step reaches only the worktrees its chat was given; with the [sandbox for agent tasks](ai-agents.md#the-sandbox-for-agent-tasks) on (the default on a new Linux installation), each of them is writable and nothing else is. A script writes only its own worktree, but Flint watches **every** worktree of the group for what later steps read (`.claude`, `CLAUDE.md`, `.git`…): a script that plants one in another repository stops the run. Script steps that would run without a sandbox ask once for every checkout involved.

**Not yet:** a run started by a schedule or by an agent's `start_workflow` works in one folder; a repository prefix in `artifacts` and `changed` patterns (`web:dist/x`); `repos` on a `workflow` step; a reviewer that reads several repositories; two agent steps at the same time; merging all repositories at once; naming repositories at the start (`--repos api=/src/x`); Codex across repositories.

## Run a workflow from a project item

An item of a [project](projects.md) can name a workflow in its front matter:

```markdown
---
title: Fix the export button on Safari
workflow: bug-fix
---
The button does nothing. Done when the new test passes.
```

**Delegate** then makes the item's agent tasks as usual, one per repository, and a run of the workflow takes each task. The item's text is the task. The item follows the run, not each turn of the agent: its task counts as working while the run is running or paused, as needing review while the run waits at a gate or is done, and as failed when the run failed or was stopped. The project panel shows "Workflow: bug-fix" on the item and **Open run** on its task.

An item with `workflow` and `together: true` starts **one run across all of its repositories** instead ([Run across several repositories](#run-across-several-repositories)): Delegate makes one group of agent tasks, one per repository, and the item follows the run. Without `together`, each repository gets a run of its own, as above. The workflow's steps come from the built-ins, your personal folder or the trusted checkout, never from the project's own folder, which may be untrusted.

## Let an agent coordinate

An agent can start and steer runs for you, and it can never approve one. It needs two things: turn on **Settings ▸ Agent Context ▸ Actions ▸ Run and steer workflows** (off by default), and a trusted folder. The agent then gets five tools through Flint's MCP server: list the workflows, read runs, wait for a run (without polling), start a run and steer a run (pause, resume, retry, send back or stop).

Flint asks you before every call that starts or steers a run. There is no "always allow". The tools have no way to approve a gate or to continue past a failed step; those are your decisions.

To get an agent going, choose **Coordinate with Agent…** from the `⋯` menu of the Workflows panel, say what should be built or changed, and pick an agent. Flint puts a prompt into a chat draft and you send it yourself. The prompt tells the agent to list the workflows, start runs for your goal, wait for them, tell you when a run waits for approval and never try to approve it.

**Above several repositories.** When the folder belongs to a [Flint project](projects.md) (it holds the project, or it is a checkout of one of the project's repositories), the agent coordinates the project's items instead. Switch on **Settings ▸ Agent Context ▸ Actions ▸ Delegate project items** too (off by default). The prompt then tells it to read the project with `get_project`, hand each ready item to its agents or workflow with `delegate_project_item`, one at a time, start plain runs only for work that is not an item, wait for the runs, tell you plainly when one waits for your approval, and stop when you say so. From that folder the agent sees, waits for and steers the runs of the project's items in every repository, not only its own. An agent can delegate a ready item only when "Delegate project items" is on, only with your yes to that one call, never an item that waits for others, never from a project whose folder is untrusted, and never from inside handed-out work (an agent task's chat or worktree, or a workflow step). It can still never approve a step, check a failed one again or continue past it.

A chat that is itself a step of a run gets none of these tools, so a run cannot start or steer workflows, or pause itself. An agent that was handed work (an agent task's chat or worktree) cannot delegate items, and does not reach its project's runs.

## Schedules

A run can start at a time you choose, for example a nightly dependency update. Add it to your own `settings.json` (or on **Settings ▸ Workflows**):

```json
"workflows": {
  "schedules": [
    { "name": "nightly-deps", "workflow": "feature", "folder": "/Users/me/code/app",
      "task": "Update the dependencies and fix what breaks.", "agent": "",
      "at": "02:30", "days": ["mon", "tue", "wed", "thu", "fri"] }
  ]
}
```

Schedules are only read from your settings, never from a repository file. When one is due, Flint starts the run like Run Workflow…, without asking anything, and the run's log says "Started by the schedule nightly-deps". A schedule starts nothing, and the panel says why, when its folder is not open in Flint or is in Restricted Mode, when its last run is not over yet, when the usage budget pauses new turns, or when the workflow cannot run. Flint does not catch up: a time that passed while Flint was closed or the computer slept is skipped. The fields are in the [settings reference](../reference/settings.md#workflows).

## The sandbox

A script step runs a run configuration of yours on code an agent wrote. **Settings ▸ Workflows ▸ Run script steps in a sandbox** (`workflows.sandbox`) is on by default, so Flint confines it with the operating system's own sandbox (`sandbox-exec` on macOS, Landlock and seccomp on Linux), the one [extensions](extensions.md) run in. A sandboxed script:

- reads what you can read, except keys, credentials, shell history, keychains, browser profiles and Flint's own folder;
- writes only in the run's worktree, a temporary folder of its own, the shared temporary folders and the folders you add under **Extra folders a script may write**;
- reaches what **Network in the sandbox** allows: **None**, **Its own loopback (local test servers)**, the default, or **Full network**;
- opens Unix sockets and pseudo-terminals only if you turn them on.

**Its own temporary folder.** Each sandboxed step gets a fresh folder such as `/tmp/flint-step-1234567890`, readable only by you (`0700`), outside any repository and outside Flint's folder. `TMPDIR`, `TMP` and `TEMP` point at it, so `go test`, `t.TempDir()`, pytest and npm put their files there; the path is short enough for Unix sockets. Flint removes it when the step ends. The shared temporary folders (`/tmp`, `$TMPDIR`, `/dev/shm` on Linux) are still granted where they can be, for tools that hard-code `/tmp`. When Flint's own folder sits under `/tmp`, `/tmp` itself is not granted (the run tab says so), but the step's own folder is, and Flint's folder stays unreadable.

**Network in the sandbox** (`sandboxNetwork`):

- **None** (`"off"`): no sockets at all.
- **Its own loopback** (`"loopback"`, the default): enough for a test that starts a server on `127.0.0.1` or `[::1]` and talks to it. On Linux the step runs in a network namespace of its own, whose only interface is its loopback: nothing outside is reachable over any protocol, and neither are services on your computer's own `localhost` (a database in Docker, a dev server). A test that needs those needs **Full network**. Some systems do not allow the user namespace this needs (`user.max_user_namespaces=0`, or Ubuntu's AppArmor restriction on unprivileged user namespaces); there the step gets no network, and the run tab says why. On macOS the step can reach your computer's `localhost` and nothing else.
- **Full network** (`"on"`): the Internet and Unix sockets, for a test that downloads dependencies.

Why a namespace and not Landlock's network rules: Landlock filters TCP `bind` and `connect` by port only, never by address, so it cannot say "loopback only". It does not see UDP at all, and it cannot stop a connection to a Unix socket by path before Landlock ABI 9. seccomp cannot read the address a program connects to. A network namespace closes every protocol at once. The cost: an unprivileged user namespace exposes more kernel code to the script, which is why some distributions restrict them; choose **None** if you do not want that.

**Unix sockets in the sandbox** (`sandboxLocalSockets`, off) lets a step connect to the Unix sockets it can reach, for tests that start their own. That can include Docker's socket (root on many machines), `ssh-agent`, `gpg-agent` and the session bus, so turn it on only when a test needs it. It adds Unix sockets only: with **None** the step still has no network. Sockets that are files (`/var/run/docker.sock`, the session bus under `/run/user`) stay reachable when it is on; abstract sockets of your other programs (X11's, some D-Bus buses) do not, on Linux 6.12 and newer. **Full network** includes it.

**Pseudo-terminals in the sandbox** (`sandboxTerminals`, off) lets a step open `/dev/ptmx` and the terminals it makes (`/dev/pts/…` on Linux, `/dev/ttys…` on macOS), for terminal and pty tests. On Linux, where unprivileged user namespaces are allowed, the step gets pseudo-terminals of its own: a private `/dev/pts` that holds none of your terminals. Elsewhere, including macOS, the same folder holds your other terminals, and a step could read what you type in another terminal or print into it; the run tab says so when that is the case. That is why it is off.

**When a sandboxed step fails**, Flint reads its output for what the sandbox refused and says so under the error, with the setting that allows it: a pseudo-terminal (`/dev/ptmx`), a network socket (`socket: permission denied`), a Unix socket, a host beyond its loopback (`network is unreachable`, `no such host`), or a write to a folder outside the ones it may write (with that folder). A refused key, credential or Flint's folder is named too, but no setting opens those.

The first line of the run tab says what is confined. Where the system has no sandbox, the step fails instead of running unconfined, and says what to do: switch off **Run script steps in a sandbox** in Settings ▸ Workflows to run it without one (Flint asks you once per folder).

If you switch the sandbox off, Flint asks you once per repository. The first time you start a workflow with a script step there, a dialog **Run scripts without a sandbox?** names the folder and each script's command line. **Run without a sandbox** remembers your answer for that repository; **Cancel** starts nothing. An agent cannot be the first: its `start_workflow` is refused until you have run such a workflow there yourself, and a schedule skips with a note in the panel. Run Workflow… shows when you allowed it, with **Take back**.

Two honest limits. First, this setting confines script steps only. Agent and review steps run in the [sandbox for agent tasks](ai-agents.md#the-sandbox-for-agent-tasks) when you switch that on (Settings ▸ Agents ▸ Agent tasks, off by default); otherwise an agent works under the approval policy of any chat. Second, build tools write global caches outside the worktree. A Go build needs `~/Library/Caches/go-build` (macOS) or `~/.cache/go-build` (Linux), and npm needs `~/.npm`. Add those folders under **Extra folders a script may write** (`sandboxWritable`), or the build fails with a permission error. A test that downloads dependencies also needs **Full network**. A sandboxed step that fails shows a line telling you which of these it ran into. Folders that are, hold or sit inside a protected place (your home folder itself, `~/.ssh`, `~/.config`) are not granted, and the run tab says so.

**Going back to an older Flint.** Older versions stored **Network in the sandbox** as `true` or `false` and cannot read `"off"`, `"loopback"` or `"on"`: they fall back to their default settings. Set `sandboxNetwork` back to `true` or `false` in `settings.json` before you downgrade.

## Let reviews run by themselves

A `review` step needs nobody at the screen. Flint answers its agent's tool calls itself, with a fixed read-only rule:

- It may **read and search files in the run's folder**, but not inside `.git`, not secret files (`.env`, keys, credentials) and nothing outside the folder.
- It reads git through **Flint's review tools**: `review_status`, `review_diff`, `review_log`, `review_show` and `review_blame`. Flint runs git for it, read-only, with a configuration the worktree cannot change: no hooks, filters, external diffs, text conversions, signature checks, pagers or network. A repository whose git configuration defines a filter program is refused, and so is a worktree whose `.git` file no longer points at the task's repository. Secret files are refused as paths, and their patches are left out of diffs and logs ("the patch of a secret file is not shown to a reviewer").
- **It runs no commands, not even `git`**, because the agent under review can set up the repository so that even `git diff` runs a program of its own. Everything else is refused at once too, and the reviewer is told why: an edit, any command (the tests too: a `script` step runs them, in its sandbox), a web fetch, a tool that acts. The run goes on; the reviewer says in its findings what it could not check.

The review tools come through Flint's MCP server (on by default, Settings ▸ Agents); with it switched off a reviewer can only read files.

The reviewer still starts without the project's own agent settings, hooks and instruction files (`CLAUDE.md`, `AGENTS.md`), which the agent under review could have written.

To watch every step of a review yourself instead, switch on **Settings ▸ Workflows ▸ Ask me for every tool call of a review step** (`workflows.reviewerAsks`). The run then waits for your answer to each call. Commands stay refused.

**Review steps do not run on Codex.** Codex runs the commands it considers read-only (`cat`, `rg`, `git status`, `git diff`, `git log`…) without asking anyone, so Flint never sees them, and Codex has no switch to take its shell away. A Codex reviewer's own `git diff` could run a program that the worktree's git configuration names (the agent under review can write that configuration), and its commands can read files outside the worktree and print them into the review; Codex's read-only sandbox only keeps them from writing and from the network. So a `review` step whose agent is Codex does not start, whether you named `codex`, a defined agent that runs on Codex, or Codex is the fallback agent after a usage limit. The run stops at that step with the reason: "a review step does not run on codex: … Choose Claude Code or an ACP agent for review steps, or set workflows.codexReview to "allow" …". Pick Claude Code or an ACP agent for the step (its `agent:` key, or the run's agent), then click **Retry**.

The check knows Codex by its own driver. A custom ACP agent that runs Codex, or any engine that runs commands without asking, underneath carries the same risk and is not detected: do not use such an agent for review steps.

If you accept that risk, for changes you trust, switch on **Settings ▸ Workflows ▸ Let review steps run on Codex** (`workflows.codexReview: "allow"`, off by default). Codex reviewers then start as before.

## The step ends with the turn

Flint tells every agent step that the step ends when its turn ends: it must not start a job in the background and wait for a notification, and it commits its work before its result line. An agent that ended its turn "waiting for CI" used to leave its work unfinished and the run failed without a result line.

## From the terminal

Everything the panel and the run tab do is also a command. Flint must be running. The full list is in the [command line reference](../reference/cli.md).

```sh
# What can I run here, and what are its steps?
flint workflow list
flint workflow show feature

# Start a run; the task can come from a file or standard input
flint workflow run bug-fix --task "The export button does nothing on Safari"
flint workflow run feature --task-file issue.md --agent codex

# Look at runs
flint run list
flint run show 3f2a9c0d1e4b5a6f

# The whole output of the script step that failed last (or name a step and an attempt)
flint run log 3f2a9c0d1e4b5a6f
flint run log 3f2a9c0d1e4b5a6f test --attempt 2

# One run in several repositories (the folder you start from is the first)
flint workflow run feature --task "Add the cart badge" --repos ../web,../docs

# Wait until a run needs you (exit status 3), then approve it yourself
flint run wait 3f2a9c0d1e4b5a6f; [ $? -eq 3 ] && flint run show 3f2a9c0d1e4b5a6f
flint run approve 3f2a9c0d1e4b5a6f
```

Add `--json` for scripts. `flint run send-back <run> --step <step> --note <text>`, `check`, `retry`, `continue`, `pause`, `resume`, `stop` and `remove` match the buttons, and `flint run pr <run>` is Create pull requests… for a run in several repositories (an agent cannot run it). A coding agent you run outside Flint (Claude Code in your terminal, say) can start and steer runs with these commands only after you allow each call in Flint's dialog, and only while **Run and steer workflows** is on; `flint run approve`, `continue` and `check` are refused to every agent, so those decisions stay yours. Agents Flint started are refused every command that changes something. See [Agents ask you first](../reference/cli.md#agents-ask-you-first).

## How this stays safe

- An agent can never approve a gate or continue past a failed step. Not through Flint's tools, and not through the command line.
- Agents can start and steer runs only if you turn it on, only in trusted folders, and only with your yes to each call, through Flint's tools or, for an agent you run outside Flint, through the command line. A step of a run gets no such tools, and the command line refuses it and anything sent from an agent task's worktree.
- A run starts only on your click, on a schedule you wrote in your own settings, or on an agent call you approved. Opening a folder starts nothing.
- A project item names a workflow, it never defines one. Steps are read from the built-ins, your folder or the trusted checkout.
- A run uses a copy of its workflow. An agent that edits `.flint/workflows` in its worktree changes nothing about the run it is part of.
- A script step runs a run configuration read from your checkout, not from the worktree, and with the sandbox on (the default) it cannot read your keys or write outside its worktree.
- A workflow grants nothing: a step's chat asks for permission like any chat, and a review step's chat may only read (Flint refuses everything else). Only you see and answer permission questions: `flint chat questions`, `deny` and `allow` are refused to agents, and `allow` asks you in Flint first. A loop is bounded by `maxAttempts`, your usage budget and **Stop**.
- Your task text and what flows between steps are redacted, bounded and fenced, so a script's output cannot pretend to be Flint's own instructions.

## Related

- [AI agents](ai-agents.md): agents, chats and agent tasks
- [Projects](projects.md): the board and Delegate
- [Command line](../reference/cli.md)
- [Settings file](../reference/settings.md#workflows)
