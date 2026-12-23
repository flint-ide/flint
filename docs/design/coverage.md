# Test coverage

Status: built for Go, jest, vitest and pytest.

## Why

The question a reviewer of an agent's work has is "did anything run this line?". The answer has to be in the diff, for the exact text on screen, in every language the project is written in.

## How

- **One model.** `internal/coverage` holds a report: per file the text the tests saw and a mark per line (covered, partly, not). Editors and diffs ask for the marks of the text they show; lines edited since get none. The languages differ only in how a report is read: Go's profile (`goprofile.go`) or LCOV (`lcov.go`), which jest, vitest and coverage.py all write.
- **One small interface.** `testrun.coverer` is what a language provides: the project a file belongs to, the request that covers changed files, and the plan of a run. Everything after that is shared.
- **One project per run.** A diff's file picks its project. For all of a change, each project with changes is run in turn; the latest report of each is kept.
- **The project's own tools.** jest and vitest run through the programs plain test runs use, with coverage options added. pytest runs inside coverage.py's API (`py/pytest_run.py`), not through pytest-cov, whose options in a project's configuration write reports into the project.
- **Honest gaps.** A run limited to a file or a test proves which lines ran, not which have no test (`CoverageRun.Partial`). A run for changed files reports only those, since other files' own tests did not run. A Python module imported from another checkout (an editable install) is reported as not measured, never as not covered.

## Safety

- The tests run the folder's code, so coverage needs a trusted folder.
- A worktree a confined agent wrote is never run with the user's rights: its tests run in the sandbox of workflow script steps. An interpreter inside that worktree is ignored, since the agent could have written it and Flint asks the interpreter for its packages outside the sandbox.
- File and test names are passed as absolute paths, literal patterns or JSON in the environment, never where a runner would read an option.

## Left out

- Installing a missing provider: it changes the project, so Flint only names the command.
- Finding related tests for pytest: it would need an import graph or a plugin; running all tests is slower and right.
- Coverage of subprocesses and of pytest-xdist workers: one process keeps the project's folder clean.
