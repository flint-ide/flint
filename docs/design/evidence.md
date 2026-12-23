# Evidence: acceptance criteria at the gate

Status: implemented (idea 1 of [the feature ideas](../discovery/2026-12-16-feature-ideas.md)). At a gate Flint said what a run changed ([What you are approving](workflows.md#what-you-are-approving)), but not whether the change does what was asked: for that you read the whole diff. Now a task can carry acceptance criteria, the agents of a run point each one at its evidence, and the gate shows a list "criterion → evidence" with what is missing first. You read the diff where the evidence is missing.

## What the user sees

A work item, or any task text a workflow is started with, may have a section with a plain list:

```markdown
---
title: Limit the checkout API
workflow: ship
---
Limit it per customer.

## Acceptance criteria
- The 101st request in a minute gets a 429
- The limit is in the settings
```

While the run waits at a gate, the card **What you are approving** opens with the criteria. Each row has one of four states, in this order:

| State | Means |
|---|---|
| **Missing** | Nothing points at this criterion, or what points at it does not exist, did not run, or did not pass. |
| **Out of date** | A script step or a check passed, but not on the code you would merge: it changed since, it changed while the script ran, part of it is not committed, or Flint cannot tell. |
| **Claimed by the agent** | The agent says so. Its words are quoted and attributed; Flint checked nothing. |
| **Checked by Flint** | A script step of this run passed, or a check Flint made itself was as expected, and the code is still the code it ran on. |

Every row leads on: to the step's output or file (**Show step**), and to the diff (**Show changes**) unless the row is checked. While the card shows a checked row it is read again every 10 seconds and when the window gets the focus, because an edit in a worktree sends no event. `flint run show <run>` prints the same list and `--json` has it under `gate.evidence`. A run without criteria looks exactly as before.

**Evidence never approves anything.** Approve is the same with four rows missing as with four rows checked, reading the list changes nothing, and there is no rule or setting that passes a gate on it ([principle 4](../PRINCIPLES.md)).

## What Flint trusts

An agent's output is untrusted text. The rule is that **a row's state is computed by Flint, from Flint's own records and the code as it is now, when the gate is read**; what the agent writes only chooses which record to look at. So an agent can make a row worse than it could be, or point it at the wrong check, but it cannot make a row *checked* unless a script of the workflow, or a check you declared, really passed on this code.

For a script step, a file or a test, *checked by Flint* needs all of these (what a [check](#checks-at-the-gate) needs is below):

1. The reference names a **script step of this run** before the gate, a file such a step declares in `artifacts`, or a test its output lists. A name is looked up in the run's own frozen steps, so there is no way to write a reference to another run.
2. The step **passed by its own result** in its latest attempt. One you continued past, one whose condition left it out, one that was sent back and has not run again: missing.
3. For a file, the script **wrote it while it ran** and Flint kept a copy. A file that was there before the script and was not touched may have been written by the agent, so it is a claim.
4. **The code is the code the script ran on** (next section), and all of it is committed.

Everything else is at most a claim. That includes a review step's verdict (another agent's opinion, shown on its own line of the card) and a file an agent step left: otherwise an agent could launder a sentence by writing it to a file.

**One thing Flint cannot check is whether the evidence fits the criterion.** `EVIDENCE 1: step test` says that the tests show criterion 1; Flint knows that the tests passed, not that one of them covers it. The card says so under the list, and each checked row names the agent step that made the connection.

### Is it still the same code?

Just before a script step runs, Flint takes a fingerprint of the task's worktree: the commit the branch left its base at, and a hash over the path and content of every file that differs from that commit (commits, uncommitted edits and new files that are not ignored). It is taken again when the script ends, and again when the gate is read. Every script step has one, also in a run without criteria: a [pull request](pull-request-evidence.md) says whether its result is about the code it offers.

- Committing what was tested does not change it. Neither do new commits on the base branch.
- Any other edit, a merge of the base into the task, or a rebase does: *out of date*.
- When it differs between the start and the end of the script, something wrote to the code during the run. The row is *out of date* and names the files.
- What would be merged is the branch, not the worktree. If a file is changed or new and not committed when the gate is read, the row is *out of date* and names it. Without this rule an agent could commit one version and leave another for the tests.
- When git fails, the worktree is gone or more than 20,000 files changed, Flint cannot tell, and says that instead of guessing.

The files the workflow's script steps declare in `artifacts` are left out of the fingerprint, since a script is meant to write them.

## How an agent reports it

The result line a step ends with is extended; there is no second protocol. Above `RESULT: DONE` the agent writes one line per criterion it worked on:

```
EVIDENCE 1: step test
EVIDENCE 2: file reports/junit.xml
EVIDENCE 3: test TestLimit/over the limit
EVIDENCE 4: claim the limit is read from settings.go
RESULT: DONE
```

- `step <id>` is a script step of the workflow, which may come later in it: usually the tests run after the agent that wrote them.
- `file <path>` is a file a script step leaves.
- `test <name>` is one test a script step runs ([below](#tests)).
- `check <id>` is a check a gate declares ([below](#checks-at-the-gate)).
- `claim <text>` is the agent's word. So is any line whose word is not one of these.

Flint reads only the unbroken block of such lines directly above the result line it obeyed (blank lines, code fences, bullets, `*` and backticks are ignored), and only when the step passed. An `EVIDENCE` line quoted earlier in the answer, printed by a tool or by a script is not read. Numbers that are not in the list are ignored, the last line for a number counts, and the text becomes one line of at most 300 characters without hidden characters.

Agent steps are asked, when the run has criteria and a gate comes after them; the prompt then has a section with the numbered criteria, the script steps and their files, and these rules. When several steps report on a criterion, the latest one before the gate counts. The messages Flint sends to a chat that ended without a result line, or that is continued after a restart, repeat the request. A step taken again starts without its old evidence.

## Tests

`EVIDENCE 3: test TestLimit/over the limit` says which test covers the criterion, so you read that one instead of all of them. The rules of a script step hold, and Flint reads the step's output (the whole of it, [as it is kept](script-output.md)) for what became of the test:

| The output of the step | The row |
|---|---|
| lists the test as passed | *checked by Flint*, "its output says that … passed" |
| lists it as failed or skipped, also when only one of several of that name did | *missing*, even if the step passed (`go test \|\| true`) |
| does not list it, or lists no tests at all | *missing*, with the reason |

`testrun.Results` knows the text of `go test -v` and `-json`, `node --test` (spec and TAP), `jest --verbose`, vitest's verbose reporter and `pytest -v`. A plain `go test ./...` prints packages, not tests, so the prompt tells the agent to name the step then. The latest step before the gate that lists the test counts, and only its latest attempt. A name is matched whole: with all of its suites, or for others than Go with the last of them (`over 100` for `limits > over 100`); how suites are joined does not matter.

**That the test fits the criterion stays the agent's word**, and "Chosen by …" in the row says whose. Flint does not read the test. What it can find out, when you ask, is whether the test notices the change at all: **Check test** runs it with the changed code put back ([design](test-check.md)). The answer is a fact beside the row; the state stays what this table says. And the output is what the tests print: a test can print a line that looks like another's result, as it can pass without testing anything. The row therefore quotes the output rather than vouching for the test. The output is compared with the SHA-256 Flint wrote it with.

## Images

A script step that takes a screenshot leaves it like any other file, `artifacts: shots/limit.png`, and an agent names it with `EVIDENCE 2: file shots/limit.png`. There is no kind of its own, so all of the rules for files hold: the script must have written it, on the code as it is now, and Flint keeps a copy. At the gate the row then shows the image, and its reason ends with "What it shows is yours to judge": Flint knows which step made it and on which code, not that the picture is right.

- A ready workflow that takes screenshots with the project's own Playwright is in `examples/workflows/screenshots`, described in [site/how-to/screenshots-at-the-approval.md](../../site/how-to/screenshots-at-the-approval.md). Flint brings no browser and no package.
- The image is small under the row and opens large on a click. An image an agent's step left is shown too, as *claimed by the agent*.
- What is shown is Flint's copy, compared with the SHA-256 of when the step passed. A copy that was changed is refused; so is its text.
- An image comes to the page as a data URL for an `<img>`, as in the image tab (`preview.GivenImage`). An SVG there runs no script and loads nothing.
- The person did not open this file, so more care than in the image tab: a PNG, JPEG or GIF must be one, of at most 50 million pixels, before the page draws it. An SVG, WebP, BMP or ICO, whose size Flint does not read, waits for **Show**.
- `flint run show` prints the reason; `flint run artifact` says where the copy is.

## Checks at the gate

A script proves what its author wrote into it. Some things are easier to ask than to script: does the server answer 429, has the migration left orphans? A **check** is such a question, declared in the workflow file on the gate and asked by Flint itself when a run gets there:

```markdown
## Approve
type: gate
server: dev server
environment: dev
request: api/limits.http#Over the limit expects 429, header Retry-After, json error.code is limit
query: checks/orphans.sql on Local replica expects no rows
```

### Where it is declared, and why there

In the workflow file, on the gate, next to the script steps. A request can change data, and it leaves the sandbox, so it needs a person's word before it is sent. The workflow file already is that word: a person wrote it, it is read from the checkout and copied into the run at the start, and **Run Workflow…**, an agent's `start_workflow` and a schedule's fingerprint all say what is in it. The other two places were turned down: an agent's `EVIDENCE` line would let the agent decide what Flint sends, and an acceptance criterion is prose for people.

An agent only names a check, `EVIDENCE 1: check over-the-limit` (the request's or the query file's name as a slug; the prompt lists them). A check no criterion names is shown under the criteria in a list of its own, so a gate can have checks without a work item having criteria.

### `request`: an HTTP response

`request: <file>#<name> expects <status>[, …]`. The file is a committed `.http` or `.rest` file, relative to the repository's top, and the name is the one after `###`. The status comes first and is required (`429`, or a class, `4xx`), because an error page can hold any text. After it, separated by commas:

| | holds when |
|---|---|
| `header <name>` | the answer has the header |
| `header <name> is <value>`, `… contains <value>` | one of its values is, or has in it, the value |
| `body contains <value>` | the text is in the first 1 MiB of the body |
| `json <path> is <value>` | the plain value at `error.code` or `items.0.id` is written like that |

A value with a comma or with spaces at its ends goes in double quotes. There are no regular expressions and no comparisons: what needs more is a test, and belongs in a script step.

`environment` is the environment of `http-client.env.json` the requests are sent with. `server` is a run configuration that Flint starts for the requests and stops after them.

### `query`: the rows of a database

`query: <file.sql> on <connection> expects …` runs the one statement of a committed `.sql` file on a connection saved in Flint, by its name, and expects one or more of `no rows`, `<n> rows`, `at least <n> rows` (up to 500) and `<column> is <value>` in the first row (`NULL` for none).

It is the agents' `run_sql_query` with a person's statement, so today's rules for that tool decide, and Flint adds none that is weaker: **Run SQL queries** in Settings ▸ Agent Context is on (it is off by default), the connection is in **read-only** mode, the statement is one that reads, 60 seconds, 500 rows, and it is recorded in the connection's history. The hook is `Host.ReadSQL`, which the Databases feature answers; workflows never see a connection or a password. A refusal is the reason shown at the gate.

A query that gives what was expected is *checked by Flint*, with the words "that is what it holds, not what put it there": Flint asked the database, but which code filled it, it cannot know. The run keeps the number of rows and the first 5, redacted. Rows are other people's data more often than an HTTP answer is, so there are no more.

### What is sent without asking

**The committed version, if it is the one the person had when the run started.** The request is read from the last commit of the run's worktree, since that is what would be merged. When the run starts, Flint takes a fingerprint of it as committed in the checkout: method, URL, headers, body, directives, the file's variables above it, and the scheme and host it goes to; of a query, the file's text. At the gate:

- The same fingerprint: Flint makes the check, whatever the request's method and host. The person declared it, and no agent of this run touched it.
- Another one, or none because the run added the file: **not made**. The row says so, and **Check again…** asks in a native dialog that shows the query, or the request with its variables unfilled, with credentials left out. The yes is for that fingerprint and that one time; if the file changes while the question is open, nothing is sent.

The fingerprint of the start is stored with the run rather than read from the base branch later, because an agent can move branches. Values from an environment are not part of it, so a new token does not ask; another host does.

**Environments are the person's.** They are read from the checkout, never from the worktree. Otherwise an agent could commit an `http-client.env.json` that points `{{host}}` at its own server and be sent the token. A request whose body is another file (`< body.json`) is refused, because the fingerprint would not cover it.

### Which server answered

An answer proves something about the code only when the code gave it. An agent can leave a server running that always answers 429, so:

- With `server`, Flint first makes sure that **nothing answers** on the request's address, starts the run configuration in the worktree as a script step runs (the same sandbox, the configuration read from the checkout), waits up to 60 seconds for it, sends the requests, and stops it. If it ended meanwhile the answer does not count. Such a check can be *checked by Flint*, and like a script it goes *out of date* when the code changes.
- Without `server`, or for a host that is not this computer, a passing check is **out of date** at best, with "Flint did not start what answered". The answer is still worth a look: it may be a staging server.

A server that writes what a later step would run (an agent's settings, `CLAUDE.md`) stops the run, as a script does.

On Linux the sandbox's "own loopback" is a network of its own that Flint cannot reach. `server` then needs **Full network** (or no sandbox), and the row says so instead of waiting for a server it cannot see. Flint does not widen the sandbox by itself. On macOS the default works.

### When, and what is kept

Once, when the run reaches the gate, next to the run and never holding it up: you can approve while a check is out, which ends it. Then only when you click **Check again** or run `flint run evidence <run>`, which asks in Flint first and is refused to agents. Reading the gate, its refresh every 10 seconds, `flint run show` and a restart send nothing. A run that comes back to the gate after a send-back makes the checks anew.

Nothing is followed or carried over: no redirects, no cookies, no entry in the HTTP client's history. An answer has 30 seconds (`# @timeout` may make it shorter). The run keeps the status, the headers and the start of the body, 2 KiB in all, with headers that carry credentials, what looks like a secret, and the credentials the request was sent with taken out.

In Restricted Mode, of the checkout or the worktree, nothing is started or sent. A headless Flint does the same as the app; what needs a yes asks on its console and is not sent when nobody is there. In a run across several repositories the checks are of the first one.

## Criteria

`parseCriteria` reads the run's task text: the first heading (any level, any letter case, not in a code block) that says `Acceptance criteria`, up to the next heading. Each list item (`-`, `*`, `+`, `1.`, `1)`, with or without a checkbox) is a criterion; indented lines and nested items belong to the item above, and text outside the list is ignored. Checkboxes are not read: a tick in a file proves nothing. At most 20 criteria of 500 characters are used. Further ones are counted, and the gate says how many were left out.

They live in the text on purpose. The file stays readable, `flint-project.json` and the front matter are unchanged, it works for a task typed into **Run Workflow…** or imported from a GitHub issue, and an item without the section works as before. The template of **New Item** and the format a planning agent is given use the section.

**Frozen at the start.** The criteria are read once, when the run is made, and stored with it. An agent that edits the item's file during the run changes nothing about what it is measured by.

## State

All keys are new and left out when empty, so an old run loads (`compat_test.go`); a run without criteria gets only `Record.code`:

- `Run.criteria`, `Run.criteriaCut`: the list, and how many more there were.
- `Record.evidence`: what an agent step reported, `{criterion, kind, text}`, and `testCheck` when Flint checked a named test without the change ([design](test-check.md#state)).
- `Record.code`: a script step's fingerprint, `{base, sum}`, or `{note}` when there is none to compare with and why.
- `Step.checks`, `Step.server`, `Step.environment`: a gate's checks, each with the fingerprint of the start (`sum`).
- `Record.checks`: what they gave, `{id, at, why, asks, answer, served, code}`; cleared when the run reaches the gate again.
- `OutputFile.sha256`: of a kept output. Without it no test is read from the output.
- `Artifact.written`: the script wrote the file while it ran. A record without it reads as not written, which only ever makes a row weaker.

A stored run is checked like the rest of it (`validate.go`): bounds, known kinds, numbers inside the list, evidence on agent steps only, fingerprints on script steps only, and results only for checks the gate declares. The state of a row is never stored.

The code: `criteria.go` (the list), `evidence.go` (the lines, the prompt section, the rows), `codestate.go` (the fingerprint), `checks.go` (the `request` and `query` lines and what an answer must hold), `gatecheck.go` (making the checks), `internal/httpfile/check.go` (the request, sent once), `internal/preview/preview.go` (`GivenImage`), `internal/testrun/results.go` (the tests in an output), `gate.go` and `cli_gate.go` (the summary), `frontend/src/features/workflows/evidence.ts` and `GateEvidence.tsx`.

## Limits worth knowing

- **A script runs the agent's code.** The command comes from your checkout, but the tests it runs are in the change. An agent can write a test that always passes. [Checking the test without the change](test-check.md) finds the ones that do not notice it; whether the rest fit the criterion is visible only in the diff. Evidence says where to look; it does not replace looking.
- Flint sees the code through git. Files git ignores (`node_modules`, build output), a change of a file's mode alone, and what someone told git to overlook (`git update-index --assume-unchanged`, a filter in the repository's git config) are not in the fingerprint.
- A process the agent left running could change a file and change it back while the script runs.
- **A check asks the agent's code too.** A server can be written to answer 429 to exactly this request. It cannot answer for code that is not there, and the request is yours, not the agent's.
- A server that lives on data (a database, a queue) finds yours: Flint starts it with your run configuration, not with a clean copy.
- In a run across several repositories, a script vouches for the repository it ran in, and only that one is compared. The row names it.
- The built-in workflows have a Test step (`run: test`, [below](#the-built-in-workflows-test-step)). Where a project has no tests Flint can find, the step is left out and every criterion is claimed or missing until you [add a test step](../../site/guides/workflows.md#add-a-test-step).

## Left out

More than one piece of evidence per criterion; a reviewer that judges whether the evidence fits; comparing a screenshot with an earlier one; where in the code a named test is, and reading results from a JUnit file; parameters for a query, and comparing two results; a check on a step other than a gate, and one that stops the run or sends the work back by itself (that is what a script step does); criteria in the front matter or on the project's board; the list in the dialog of `flint run approve`, in the waiting command, in the agents' `get_workflow_runs`, and after the gate was passed.

## The built-in workflows' Test step

A built-in is offered in every project, so its script step cannot name a command that exists everywhere, and a step that fails for want of one would break workflows that worked before.

- **The name `test` stands for the project's tests** (`runconfig.DetectTest`): a configuration of that name, else the Makefile's `test` target, `package.json`'s `test` script (not the one `npm init` writes, which only fails) or `go test ./...`. It holds for every workflow's `run: test`. The command comes from the checkout, as any configuration's.
- **Where it cannot run, the step is left out at the start** (`fitBuiltins`): no tests found, or the sandbox is on and the system has none. The list, `flint workflow show`, the start's confirmation and the run's log say so. A script step from a user's or a repository's file is never left out: it fails and says why.
- **Go's build cache is the step's own** (`stepSandbox.goCache`), empty each time, unless the user lets scripts write theirs. Without one a sandboxed `go test` cannot run. The agents' cache is not used: what an agent wrote there could decide whether the tests pass.
- **Across repositories** the step runs in the first one, as the review reads it.
- **A schedule of a built-in** runs a new command now, so its fingerprint differs and it waits until the user saves it again.
