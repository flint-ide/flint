# Does the test fail without the change?

Status: implemented. At a gate Flint says that a test an agent named [passed](evidence.md#tests), not that it tests the criterion. A test that passes with the production change taken out as well proves little about the change. That is something Flint can find out: it runs the test with the change, puts the changed code back to what it was, and runs the same test again.

## What the user sees

- **At a gate**, a criterion whose evidence is `test <name>` has **Check test**. A quiet line under the row then says what came out, next to the state and never a part of it.
- **In the Agent Tasks panel**, an open change list with test files has **Check tests**: every test the task added or changed.
- `flint run testcheck <run> [criterion]` and `flint task testcheck <task> [test]` do the same; `flint run show` prints the line.

| Result | Means |
|---|---|
| **Fails without the change** | It passed with the change and failed without it, twice. |
| **Still passes without the change** | It does not notice the change. **✦ Ask agent** puts that into the draft of the task's chat. |
| **Does not compile without the change** (JavaScript, Python: *does not load*) | The test uses something the change added. Kept apart because it says little: a test that calls a new function and checks nothing gives the same. |
| **Could not tell**, with the reason | No such test, more than one of that name, skipped, too slow, flaky, no runner, or it fails with the change too. |

It decides nothing: Approve is the same with any result, and there is no setting that makes the check by itself. It runs tests twice, which costs minutes, so it is made when the person asks.

## How the check is made

`internal/testcheck` does all of it, `test_checks.go` gives it a place and the rules.

1. **What is taken out**: the paths changed since the merge base with the task's base branch, committed or not, except what belongs to the tests. `risk.IsTest` names the test files; `testdata`, fixtures, mocks, snapshots, `test`/`tests` folders, helpers, the runners' settings and Go's `xyz/xyztest` packages stay with them (`sides.go`). So do dependency manifests: the installed packages are the task's whatever the manifest says. When only prose is left to put back, Flint says there is nothing to check.
2. **Two copies** of the work tree's files (tracked, and new ones git does not ignore) are made in a private folder before any of the task's code runs; in one, the changed code is put back.
3. **With the change** first. A test that does not pass there gives *could not tell*: failing without the change would mean nothing.
4. **Without the change**: the second copy takes the place of the first, at the same path, so that Go's build cache serves both.
5. A failing test is run once more, and one that then passes is flaky.

The test is found in the files by its name (`testrun.TestsIn`, the reading behind the gutter's Run marks), then run alone by the same plans the gutter uses: Go, jest, vitest, `node --test` and pytest. Only a result the runner reports for exactly that test counts. A name the task's own files have wins over the same name elsewhere.

### A copy, not a git worktree

A linked worktree shares `.git` with the person's repository: a test that runs git in it could change their branches, and a crash would leave an entry there. A plain copy has neither problem. The price is that the copy has no `.git`, so a test that asks git about its own repository fails with the change too, and Flint says *could not tell*.

The copies are in `test-checks` of Flint's cache folder, mode 0700, and are removed when the check ends, when it is stopped and when Flint quits. After a crash the next start of Flint removes them. A lock file lets one check run at a time on a computer, and keeps one Flint from clearing away another's copies.

### Dependencies

Nothing is installed.

- **Go** uses its module cache.
- **JavaScript**: every folder with a `package.json` gets a `node_modules` of links to the packages installed in the work tree, or else in the checkout. A tool's cache there (`.cache`, `.vite`) is not linked. A workspace package leads to the copy's own.
- **Python** uses the interpreter of the work tree's or the checkout's environment, with the copy first on the path. When the tests import the project's code from elsewhere all the same (installed, not editable), the plugin notices and Flint could not tell.
- Other ignored files, such as `.env`, generated code or build output, are not copied. A test that needs them fails with the change too, and the reason says that the copy lacks them.

## Whose code runs, and where

Tests are the task's code, so what holds for running them holds here, and nothing is weaker:

- Not in Restricted Mode, of the checkout or the worktree.
- At a gate, as the run's script steps: in the sandbox with `workflows.sandbox`, with its network and folders, or as the person allowed.
- **In a worktree of a confined agent always in the sandbox**, whatever the caller asks for, with its own loopback only when the caller names no network. Where the system has no sandbox, the check is refused with the reason.
- The sandbox may write only the folder the tests run in. If a policy also lets it write where the second copy waits (someone granted that folder), the first run could prepare the second one's result, so the check is refused.
- A task whose tests run in a dev container is refused: the container has no copies.
- Agents cannot start a check: the commands are refused to them, and there is no tool for it.

What an agent writes only chooses the name of the test. The result is made by Flint, and stored beside the evidence where no line of an agent leads; a stored one that Flint could not have written is not loaded (`Result.Valid`).

## Bounds

One run of the tests has 5 minutes, a check 15. A check of a task takes the first 50 changed tests in up to 10 packages or files, and says how many it left. A copy has at most 100,000 files and 2 GiB. A result keeps 2 KiB of the failure's output, redacted, and the names of 5 files that were put back. **Stop**, approving the run, sending it back and quitting end a check; nothing is recorded then.

## State

- **At a gate**: `Record.evidence[].testCheck`, `{result, at, code}`, left out while there is none, so older runs are stored as before. `code` is the [fingerprint](evidence.md#is-it-still-the-same-code) of the worktree around the check: when the code is another one, the line says *out of date*. A step taken again starts without it.
- **For a task**: in memory, for the last 20 tasks, with a fingerprint of its own. A check is cheap to make again, and a file for it is not worth having.

`testcheck.Result` holds only what Flint found out; `Result.Show` words it for the window and the command line.

## Limits worth knowing

- **"Fails without the change" does not say that it tests the criterion**, only that it notices some of the change. All of the changed code is put back at once; which line matters is not asked.
- **"Still passes" can be right.** A test that guards what worked before passes both times.
- In Go one test file that needs a new name keeps its whole package from compiling, so the other tests of the package read *does not compile* as well.
- Which file belongs to the tests is told by its name. A helper in a folder like any other is put back with the code.
- A test's outcome is what the runner prints, and a test can print or do anything, also find out that it runs in this check. The check finds weak tests, not dishonest ones.
- The check needs the packages the change needs. A test that fails without the change because the old code wants a package the task removed reads as *fails*.

## Left out

Mutation testing (changing single lines) and putting back one block at a time; making the check by itself at a gate; dev containers; the results of a task's check across a restart; other languages than the test runners Flint already knows.
