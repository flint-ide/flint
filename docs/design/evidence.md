# Evidence: acceptance criteria at the gate

Status: implemented (the first slice of idea 1 of [the feature ideas](../discovery/2026-12-16-feature-ideas.md)). At a gate Flint said what a run changed ([What you are approving](workflows.md#what-you-are-approving)), but not whether the change does what was asked: for that you read the whole diff. Now a task can carry acceptance criteria, the agents of a run point each one at its evidence, and the gate shows a list "criterion → evidence" with what is missing first. You read the diff where the evidence is missing.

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
| **Out of date** | A script step passed, but not on the code you would merge: it changed since, it changed while the script ran, part of it is not committed, or Flint cannot tell. |
| **Claimed by the agent** | The agent says so. Its words are quoted and attributed; Flint checked nothing. |
| **Checked by Flint** | A script step of this run passed, and the code is still the code it ran on. |

Every row leads on: to the step's output or file (**Show step**), and to the diff (**Show changes**) unless the row is checked. While the card shows a checked row it is read again every 10 seconds and when the window gets the focus, because an edit in a worktree sends no event. `flint run show <run>` prints the same list and `--json` has it under `gate.evidence`. A run without criteria looks exactly as before.

**Evidence never approves anything.** Approve is the same with four rows missing as with four rows checked, reading the list changes nothing, and there is no rule or setting that passes a gate on it ([principle 4](../PRINCIPLES.md)).

## What Flint trusts

An agent's output is untrusted text. The rule is that **a row's state is computed by Flint, from Flint's own records and the code as it is now, when the gate is read**; what the agent writes only chooses which record to look at. So an agent can make a row worse than it could be, or point it at the wrong check, but it cannot make a row *checked* unless a script of the workflow really passed on this code.

*Checked by Flint* needs all of these:

1. The reference names a **script step of this run** before the gate, or a file such a step declares in `artifacts`. A name is looked up in the run's own frozen steps, so there is no way to write a reference to another run.
2. The step **passed by its own result** in its latest attempt. One you continued past, one whose condition left it out, one that was sent back and has not run again: missing.
3. For a file, the script **wrote it while it ran** and Flint kept a copy. A file that was there before the script and was not touched may have been written by the agent, so it is a claim.
4. **The code is the code the script ran on** (next section), and all of it is committed.

Everything else is at most a claim. That includes a review step's verdict (another agent's opinion, shown on its own line of the card) and a file an agent step left: otherwise an agent could launder a sentence by writing it to a file.

**One thing Flint cannot check is whether the evidence fits the criterion.** `EVIDENCE 1: step test` says that the tests show criterion 1; Flint knows that the tests passed, not that one of them covers it. The card says so under the list, and each checked row names the agent step that made the connection.

### Is it still the same code?

Just before a script step runs, Flint takes a fingerprint of the task's worktree: the commit the branch left its base at, and a hash over the path and content of every file that differs from that commit (commits, uncommitted edits and new files that are not ignored). It is taken again when the script ends, and again when the gate is read.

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
EVIDENCE 3: claim the limit is read from settings.go, see TestLimitSetting
RESULT: DONE
```

- `step <id>` is a script step of the workflow, which may come later in it: usually the tests run after the agent that wrote them.
- `file <path>` is a file a script step leaves.
- `claim <text>` is the agent's word. So is any line whose word is not one of these three.

Flint reads only the unbroken block of such lines directly above the result line it obeyed (blank lines, code fences, bullets, `*` and backticks are ignored), and only when the step passed. An `EVIDENCE` line quoted earlier in the answer, printed by a tool or by a script is not read. Numbers that are not in the list are ignored, the last line for a number counts, and the text becomes one line of at most 300 characters without hidden characters.

Agent steps are asked, when the run has criteria and a gate comes after them; the prompt then has a section with the numbered criteria, the script steps and their files, and these rules. When several steps report on a criterion, the latest one before the gate counts. The messages Flint sends to a chat that ended without a result line, or that is continued after a restart, repeat the request. A step taken again starts without its old evidence.

## Criteria

`parseCriteria` reads the run's task text: the first heading (any level, any letter case, not in a code block) that says `Acceptance criteria`, up to the next heading. Each list item (`-`, `*`, `+`, `1.`, `1)`, with or without a checkbox) is a criterion; indented lines and nested items belong to the item above, and text outside the list is ignored. Checkboxes are not read: a tick in a file proves nothing. At most 20 criteria of 500 characters are used. Further ones are counted, and the gate says how many were left out.

They live in the text on purpose. The file stays readable, `flint-project.json` and the front matter are unchanged, it works for a task typed into **Run Workflow…** or imported from a GitHub issue, and an item without the section works as before. The template of **New Item** and the format a planning agent is given use the section.

**Frozen at the start.** The criteria are read once, when the run is made, and stored with it. An agent that edits the item's file during the run changes nothing about what it is measured by.

## State

All keys are new and left out when empty, so an old run loads and a run without criteria is stored byte for byte as before (`compat_test.go`):

- `Run.criteria`, `Run.criteriaCut`: the list, and how many more there were.
- `Record.evidence`: what an agent step reported, `{criterion, kind, text}`.
- `Record.code`: a script step's fingerprint, `{base, sum}`, or `{note}` when there is none to compare with and why.
- `Artifact.written`: the script wrote the file while it ran. A record without it reads as not written, which only ever makes a row weaker.

A stored run is checked like the rest of it (`validate.go`): bounds, known kinds, numbers inside the list, evidence on agent steps only and fingerprints on script steps only. The state of a row is never stored.

The code: `criteria.go` (the list), `evidence.go` (the lines, the prompt section, the rows), `codestate.go` (the fingerprint), `gate.go` and `cli_gate.go` (the summary), `frontend/src/features/workflows/evidence.ts` and `GateEvidence.tsx`.

## Limits worth knowing

- **A script runs the agent's code.** The command comes from your checkout, but the tests it runs are in the change. An agent can write a test that always passes, and that is visible only in the diff. Evidence says where to look; it does not replace looking.
- Flint sees the code through git. Files git ignores (`node_modules`, build output), a change of a file's mode alone, and what someone told git to overlook (`git update-index --assume-unchanged`, a filter in the repository's git config) are not in the fingerprint.
- A process the agent left running could change a file and change it back while the script runs.
- In a run across several repositories, a script vouches for the repository it ran in, and only that one is compared. The row names it.
- The built-in workflows have a Test step (`run: test`, [below](#the-built-in-workflows-test-step)). Where a project has no tests Flint can find, the step is left out and every criterion is claimed or missing until you [add a test step](../../site/guides/workflows.md#add-a-test-step).

## Left out

More than one piece of evidence per criterion; a reviewer that judges whether the evidence fits; screenshots, queries and HTTP responses as kinds of their own (a script that writes one as an artifact works today); criteria in the front matter or on the project's board; the list in the dialog of `flint run approve`, in the waiting command, in the agents' `get_workflow_runs`, and after the gate was passed.

## The built-in workflows' Test step

A built-in is offered in every project, so its script step cannot name a command that exists everywhere, and a step that fails for want of one would break workflows that worked before.

- **The name `test` stands for the project's tests** (`runconfig.DetectTest`): a configuration of that name, else the Makefile's `test` target, `package.json`'s `test` script (not the one `npm init` writes, which only fails) or `go test ./...`. It holds for every workflow's `run: test`. The command comes from the checkout, as any configuration's.
- **Where it cannot run, the step is left out at the start** (`fitBuiltins`): no tests found, or the sandbox is on and the system has none. The list, `flint workflow show`, the start's confirmation and the run's log say so. A script step from a user's or a repository's file is never left out: it fails and says why.
- **Go's build cache is the step's own** (`stepSandbox.goCache`), empty each time, unless the user lets scripts write theirs. Without one a sandboxed `go test` cannot run. The agents' cache is not used: what an agent wrote there could decide whether the tests pass.
- **Across repositories** the step runs in the first one, as the review reads it.
- **A schedule of a built-in** runs a new command now, so its fingerprint differs and it waits until the user saves it again.
