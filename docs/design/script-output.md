# Script step output: the whole output kept, the failures named

Status: design for version 1. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request. It extends [workflows.md](workflows.md) (script steps, artifacts) and changes nothing in the [script sandbox](script-sandbox.md).

## Problem

A script step runs a run configuration in the task's worktree (`featureHost.RunConfiguration`, `features_steps.go`). What the workflow keeps of it is `RunResult.Output`: the last 60 lines of the run's console, redacted, at most 8 KiB (`stepRunOutput`), cut again to 4 KiB in the step's record (`Record.Output`, `MaxOutput`). That tail is all three readers get:

- the run tab, which shows it as the step's output;
- the agent the failure is sent back to: `Run.Failed` (and `groupFeedback` for a parallel group) builds the feedback "The step "Test" failed: it exited with code 1\nWhat it said:\n<tail>";
- the command line (`flint run show`).

While building Flint with Flint ([discovery, 2026-11-29](../discovery/2026-11-29-dogfooding.md)), a `go test ./...` failed early in a long output. The tail held the `ok` lines of the packages that ran after it and the final `FAIL`, not the test that failed nor its message. Neither the person nor the agent could see the cause; diagnosing it meant running the script again by hand. The run tab's console still had more (the terminal source keeps up to 192 KiB raw, `mcptools.Terminals`), but not for long, not after a restart, and not for the agent.

## What the user sees

- **Failures, named.** When a script step fails, its detail in the run tab shows a pane **Failures** above the output: each failing test with the lines that explain it, for example

  ```text
  --- FAIL: TestParseResult/blocked (0.00s)  (flint/internal/features/workflows)
      run_test.go:212: ParseResult("RESULT: BLOCKED") = "", want "BLOCKED"
  build failed: flint/internal/testrun
      internal/testrun/failures.go:41:9: undefined: lineKind
  ```

  Go tests (`--- FAIL:` blocks, package `FAIL` lines, panics, build errors), TAP and node:test (`not ok`, the spec reporter's "failing tests"), pytest (`FAILED`/`ERROR` lines of the short test summary) and jest and vitest failures are recognised. When nothing is recognised, there is no pane and the step shows the end of the output as today.
- **The whole output, kept.** Every attempt of a script step, passed or failed, keeps what it printed with the run: up to 1 MiB of plain text, redacted. The step's detail gets **Full output**, which shows it as plain text in the detail (the latest attempt; a menu picks an earlier one when several are kept). A longer output keeps its beginning and its end, with a line in between saying how much was left out.
- **The agent gets the cause first.** The note the agent step gets when a failure is sent back starts with the failures Flint found, then the end of the output, then the command that prints the whole output:

  ```text
  The step "Test" failed: it exited with code 1
  Failures Flint found in its output:
  --- FAIL: TestParseResult/blocked (0.00s)  (flint/internal/features/workflows)
      run_test.go:212: ParseResult("RESULT: BLOCKED") = "", want "BLOCKED"
  The end of what it printed:
  …
  FAIL
  The whole output: flint run log 3f2a9c0d1e4b5a6f test --attempt 2
  ```

  Without recognised failures the note is today's ("What it said:" and the tail), with the last line added.
- **The command line.** `flint run log <run> [step] [--attempt N]` prints the kept output. Without a step it is the run's script step that failed last (else the latest script step that ran); without `--attempt` the latest kept attempt. `--json` gives `{run, step, attempt, size, cut, text}`; `flint run show` lists, for a script step, its failures and the attempts whose output is kept.

## How it is built

### Capturing the output (`features_steps.go`, `features_steps_log.go`)

`runStepConfig` already waits on `runEvents.await(id)`. Next to it, `RunConfiguration` registers a **step log** for the run id before it starts: `runEvents.capture(id) *stepLog` (removed when the run exits, like `await`). `runEvents.Output` appends each chunk to it (after `Terminals.Write`, under the step log's own mutex; nothing else on the output path changes).

`stepLog` (its own file, pure and tested) keeps raw bytes:

- the **head**: the first 128 KiB, and
- the **tail**: the last 1 MiB, kept as `Terminals` does: appended, trimmed to 1 MiB when it passes 2 MiB, so a write only appends; with a count of the bytes dropped between head and tail.

At the end `stepLog.Text()` renders each part with `mcptools.PlainText` (the tail from its first newline after a cut, so a cut escape sequence or half line is dropped), joins them with `… <n> KiB left out …` when bytes were dropped, runs `redact.Secrets` over the whole, and bounds the result to `maxStepLog` (1 MiB): the head part to 128 KiB, the rest from the end (`keepEnd`). Redacting after the join means a secret is never split across a boundary we made inside a line.

`RunResult` gains:

```go
// Log is what the run printed, plain text, redacted, at most 1 MiB: all
// of it, or its beginning and its end with a line saying how much was
// left out between (LogCut). "" when the run printed nothing.
Log    string
LogCut bool
```

`Output` (the 8 KiB tail) stays as it is: the sandbox's causes and the record's tail still read it. Memory: a running script step holds at most 128 KiB + 2 MiB raw; a group runs at most 6.

### Recognising failures (`internal/testrun/failures.go`)

`testrun` already parses `go test -json` and TAP for the test tree; the text recogniser lives next to them, pure, standard library only:

```go
// Failure is a failing test, package or build that a test runner's text
// output names.
type Failure struct {
	Kind    string // "test", "package", "build", "panic", "race"
	Name    string // TestX/sub, path::test, "Suite › test", the package
	Package string // the Go package or test file, when the output says
	Detail  []string
}

// Failures reads plain-text output of go test, TAP, node:test, pytest,
// jest and vitest and returns what failed, in output order: at most
// maxFailures (50), each with at most maxDetailLines (20) lines of at
// most 300 bytes. Nil when nothing is recognised.
func Failures(text string) []Failure
```

It reads line by line with one small state machine per format; the rules are exactly these (anything else is ignored):

- **Go test.** `--- FAIL: <name> (<duration>)` at any indentation starts a test failure; its detail is the following lines indented deeper than the `--- FAIL` line, up to a line starting `--- `, `=== `, `FAIL`, `ok `, `PASS` or `panic:`. A parent whose detail is only its subtests' `--- FAIL` lines is dropped (its failed subtests are listed). `FAIL\t<pkg>\t<duration>`, `FAIL\t<pkg> [build failed]` and `[setup failed]` set the package of the failures read since the last package line; a package with a `FAIL` line and no test failure is a package failure. A lone `FAIL` and `exit status N` are ignored.
- **Go build and vet errors.** `# <pkg>` followed by lines of the form `<path>.go:<line>[:<col>]: <message>` is a build failure of that package with those lines as detail.
- **Panics.** `panic: ` at the start of a line is a panic; its detail is the panic line's continuation, `[recovered]` lines and the first goroutine's frames, up to `FAIL\t`, `exit status` or the detail bound. Its package is the next `FAIL\t<pkg>` line.
- **Data races.** A `WARNING: DATA RACE` report (up to its `=====` line) is read as an excerpt: its first two sections (the access and the previous one), each its header and first 4 lines of frames. The next test failure that says "race detected during execution of test" gets it after its detail; a package `FAIL` line with an excerpt no test took makes it a failure of its own (kind "race", named "data race").
- **TAP and node:test.** `not ok <n> - <name>` at any indentation, not marked `# SKIP` or `# TODO`, is a test failure; its detail is the YAML block after it (between `---` and `...`), keeping the `error`, `expected`, `actual`, `operator`, `location` and `failureType` lines (node:test), `message`, `at`, `found`, `wanted`, `got` and `want` (tape, node-tap), at most 8 lines under each, and the first 3 lines of `stack`. A parent whose YAML error is `<n> subtest(s) failed` is dropped. The spec reporter: after a line `✖ failing tests:`, each `✖ <name> (<duration>)` is a test failure with the deeper-indented lines after it.
- **pytest.** `FAILED <path>::<test> - <message>` and `ERROR <path>::<test> - <message>` (the short test summary, `-rfE` is pytest's default) are test failures; detail is the message and, when the output has the section `____ <test> ____`, its `E ` lines and its `<file>.py:<line>: ` location line.
- **jest.** A line `● <suite> › <test>` (or `● Test suite failed to run`) is a test failure; its detail is the following lines up to the next `●`, `FAIL `/`PASS ` line or `Test Suites:`. `FAIL <file>` sets the package (the file).
- **vitest.** `FAIL <file> > <suite> > <test>` (with ` > `) is a test failure with the following lines up to the next `FAIL ` line or a line of `⎯`.

A name seen twice (a failure printed in the run and again in a summary) is kept once, the first time, with the longer detail.

### What the workflow keeps (`internal/features/workflows`)

**`output.go`** renders failures for the record and the feedback: `failureText(fs []testrun.Failure) string`: each failure as its name (and package in parentheses, `build failed: <pkg>` for a build), its detail indented four spaces; at most 20 failures ("and 7 more failures"), at most `MaxFailures` (4 KiB, cut at a line), passed through `textsafe.Plain`.

**The record.** `Record` gains:

```go
// Failures is what Flint recognised as failing in the output of the
// step's latest attempt (failureText, MaxFailures bytes); "" when it
// passed or nothing was recognised.
Failures string `json:"failures,omitempty"`
// Outputs are the attempts whose whole output is kept, oldest first
// (at most maxStepOutputs).
Outputs []OutputFile `json:"outputs,omitempty"`
```

```go
// OutputFile is the kept output of one attempt of a script step.
type OutputFile struct {
	Attempt int   `json:"attempt"`
	Size    int64 `json:"size"`
	Cut     bool  `json:"cut"` // its middle was left out (RunResult.LogCut)
	Kept    bool  `json:"kept"`
}
```

`Outputs` survives a new start and a send-back like `Agent` and `Holds` do (every `Record{…}` literal that starts a step again carries it: `Started`, a group's start); `Failures` is cleared by a new start.

**The stored file.** `takeScript` writes `res.Log` (when not empty) to `<config dir>/workflow-artifacts/<run id>/<step id>/output-<attempt>.log` with `writeKept` (folders 0700, file 0600, temporary file and rename), where `<attempt>` is the record's `Attempts` of this start. A step id is `[a-z0-9-]+` and artifact copies are named by a number, so the names never meet. Its bytes are reserved against the run's 32 MiB bound like an artifact's (`reserveKept`), and the bound counts both from now on: `keptBytes` becomes `recordBytes(rec)` (kept artifacts plus kept outputs), used by `reserveKept`, `withKept` and `boundKept`. A step keeps the outputs of its last `maxStepOutputs` (5) attempts: before writing attempt `n`, `takeScript` removes `output-<n-5>.log`, and the record transition keeps the last five entries. An output that does not fit the bound is listed with `kept: false` ("not kept: a run keeps at most 32 MiB") and the step's end is unchanged; a file already written that the recorded end does not list as kept (the bound counted at the end differs from the reservation, e.g. the step's artifacts from an earlier attempt, or the end was not recorded) is removed then (`dropUnlisted`), so no file outlives its listing. The files go with the run as artifacts do: Remove, the pruning to 100 runs and the sweep at start (`sweepArtifacts`) remove the run's folder. The output is a record for the user and the agent, never an input of the run.

**The outcome.** `scriptOutcome` stays the decision (exit code, stopped, error). For a non-zero exit (not stopped, no start error), `takeScript` calls `testrun.Failures(res.Log)` (or `res.Output` when `Log` is empty, e.g. a host that does not capture) and puts `failureText` into a new `outcome.failures`; `applyTo` records it with the output file (`Run.withOutput(m, OutputFile, failures)`) whether the step passed or failed. The failure reason (`Run.Error`, "it exited with code 1") does not change.

**The feedback** (`run.go` `Failed`, `group.go` `groupFeedback`) is built by one function, `failureFeedback(r Run, i int, budget int) string`:

1. `The step "<title>" failed: <reason>`;
2. with `Record.Failures`: `Failures Flint found in its output:` and the failures;
3. `The end of what it printed:` (or today's `What it said:` without failures) and `Record.Output` cut from its start to what is left of the budget;
4. with a kept output: `The whole output: flint run log <run> <step> --attempt <n>`.

The budget is `maxStoredLogText` for one step (as today) and the equal share for each member of a group; failures come before the tail, so when space is short the tail is cut first. The result passes through `textsafe.Plain` as today and reaches the prompt in the "Sent back to this step" block (`textsafe.FenceSafe`), unchanged.

**Reading it back.** `engine.output(r Run, step string, attempt int) (OutputContent, error)` reads `output-<n>.log` only for an attempt the step's record lists as kept, of a run the engine holds; the path is built from the run id (`runID`), the step's id from the record and the number, never from a string the caller gave. `OutputContent{Step, Attempt, Size, Cut, Text}` (at most 1 MiB, as written). `API.StepOutput(run, step string, attempt int)` (0 = the latest kept) serves the UI; the CLI uses the same function.

**Views.** `StepView` gains `failures` (the record's text) and `outputs` (`[{attempt, size, cut, kept}]`); `run show` text prints the failures under the step and "Output kept for attempts 1, 2 (flint run log …)".

### Command line (`cli.go`)

```text
flint run log <run> [step] [--attempt <n>]
```

A **reading** command (`cli.Reads`), like `run show` and `run artifact`: agents may run it. `step` is a step's id or title (`Max: maxArg`), `--attempt` a number from 1 to the record's attempts. Without the step: the script step whose record failed last, else the last script step with a kept output; none is an error ("this run has no kept script output"). The text is printed as is; `Note` says when the middle was left out. Exit status 1 for an unknown run, step or attempt, or an attempt whose output is not kept.

### UI (`frontend/src/features/workflows`)

- `StepDetail.tsx`: for a script step with `failures`, a pane **Failures** (icon `CircleX`) before the output pane, the text in `pre.wf-output` (plain text, never rendered). The output pane's head gets **Full output** when `outputs` has a kept entry; it loads `API.StepOutput` into the same pane (plain text, with "The middle of the output was left out (n KiB)" when `cut`), and **Back to the end** returns. With more than one kept attempt, a small select "Attempt 3 ▾" picks one. The run tab passes the action in (as `files` for artifacts), so the workflow diagram (no run) shows neither.
- `workflows.ts`: pure helpers `outputRows(step)` and `outputNote(content)`, tested in `workflows.test.ts`.
- Bindings regenerated (`StepOutput`, `OutputContent`, the new `StepView` fields).

### Settings

None. 1 MiB per attempt, 128 KiB of head, 5 attempts per step and the 32 MiB per run are storage bounds of Flint's own folder, constants like the artifacts' 32 MiB (they bound what 100 runs keep). Recognition has nothing to configure in this version.

## Security

- **Redacted before it is stored.** The whole text goes through `redact.Secrets` before it is written, as the 8 KiB tail does today; the file is owner-only in Flint's folder. Only redacted text reaches an agent (the feedback, `flint run log`).
- **Bounded everywhere.** Raw capture 128 KiB + 2 MiB per running step; stored 1 MiB per attempt, 5 attempts per step, 32 MiB per run shared with artifacts, 100 runs; failures 50 parsed, 20 shown, 20 detail lines of 300 bytes, 4 KiB stored; the feedback stays within `maxStoredLogText`. The recogniser is linear in the text and uses no backtracking-heavy patterns on whole lines it does not need.
- **Narrow binding.** `API.StepOutput` takes a run id (checked against `runID`), a step id the run has and a number; it opens only `output-<n>.log` of an attempt the record lists as kept. No path from the caller.
- **Plain text only.** The UI shows the output and the failures in `pre` elements; nothing is rendered as HTML or Markdown. The feedback passes through `textsafe.Plain` and `FenceSafe` as today, so output cannot break out of the prompt's block.
- **Stored runs** are validated for the new fields: `failures` at most `MaxFailures` bytes, `outputs` at most 5 with attempts from 1 to the record's `Attempts`, unique, sizes from 0 to 1 MiB. A run that does not validate is dropped, as today. The 32 MiB sum with outputs counted is restored at start (`boundKept`, outputs past it marked not kept: never served, their files removed with the run), not refused.
- **Nothing new runs.** No command is executed because of the output; the recogniser only reads text. A script still cannot plant what later steps run (`RunResult.Changed`, unchanged).

## Tests

- `internal/testrun/failures_test.go`, table-driven on real-looking outputs (each case a whole output and the expected failures): `go test ./...` with one failing test among many `ok` lines (the dogfooding case: the failure at the start of a long output); nested subtests (parent dropped); `t.Fatal` with multi-line messages; a panic in a test with its goroutine trace (bounded); `[build failed]` with `# pkg` and compiler errors; `go vet` errors; `[setup failed]`; `go test -v` output with `=== RUN` and `--- PASS` noise; TAP from `node --test --test-reporter=tap` with nested subtests and YAML blocks (parent "1 subtest failed" dropped), `# SKIP`/`# TODO` ignored; tape and node-tap YAML blocks (message, found/wanted, at, a long value bounded); a `-race` report on its test and one outside any test; node's spec reporter "failing tests" section; pytest with the short test summary and an `E` section; jest with `●` blocks; vitest `FAIL … > …`; output with nothing recognised (nil); bounds (60 failures → 50, a 1,000-line detail → 20 lines, a 10 KB line → 300 bytes); a failure printed twice kept once.
- `features_steps_log_test.go`: short output kept whole; head and tail with the left-out line; trimming only when past twice the bound; escape sequences and a cut half line at the tail's start; a secret redacted, including one in the head; the 1 MiB bound with multi-byte text cut at a rune.
- `internal/features/workflows`:
  - `output_test.go`: `failureText` layout, the 20-failure and 4 KiB bounds, control characters made plain.
  - `run_test.go` / `group_test.go`: the feedback with failures (order, the budget cutting the tail first, the `flint run log` line), without (today's text plus the line), for a group's members; `Outputs` carried across a new start and a send-back, `Failures` cleared by a new start; at most 5 outputs.
  - `engine_test.go` (fake host returning `Log`): the file written at `output-<attempt>.log` with 0600, counted in the bound with artifacts (an artifact and an output that together pass 32 MiB: the later one not kept), the sixth attempt removing the first's file, removed with the run and at start; `engine.output` refuses an attempt not listed, a step of another run and a missing file.
  - `state_test.go` / validation: the new fields' bounds; an old stored run without them loads unchanged.
  - `cli_test.go`: `run log` is reading; the default step and attempt; `--attempt` out of range; `--json` fields; the note when cut.
  - `views_test.go`: `failures` and `outputs` in `StepView`; `run show` text.
- Frontend: `workflows.test.ts` for `outputRows` and `outputNote`.

## Documentation

- `docs/FEATURES.md`, Workflows: the kept output, the failures, **Full output**, `flint run log`.
- `site/guides/workflows.md`: in the script step section, "When a script fails": what the Failures pane recognises, the full output, what the agent is told.
- `site/reference/cli.md`: the `flint run log` row.
- `docs/ARCHITECTURE.md`, where Flint stores data: the `workflow-artifacts` row also holds `output-<attempt>.log` (1 MiB each, the last 5 attempts per step, in the same 32 MiB per run).

## Not yet

- Recognising failures in the part of a very long output that was left out (more than 1 MiB): a streaming recogniser fed every line while the script runs would see it all; the head and tail cover the common cases (a failure early in `go test ./...`, the summaries test runners print at the end).
- Failures as a structured list in the run tab (click to open `file:line`, one-click "ask the agent about this test"): this version shows text. `go test -json` and TAP already give the run tab's test tree for run configurations that use them.
- Other formats (cargo test, JUnit XML artifacts, RSpec, Go's `-json` output in a script step) and a setting for extra patterns.
- The kept output of agent steps (their chats keep their transcript) and output of a run configuration started outside a workflow.
- Settings for the per-attempt size and the number of kept attempts.
- A tool for agents (`get_workflow_runs` with the output): agents read it with `flint run log`.
- Reading the sandbox's causes from the whole output instead of its tail.
