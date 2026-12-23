# Run, debug and test

This guide covers run configurations, running tests from the gutter, test coverage, the debugger (Go, Python, JavaScript and TypeScript) and Go profiling with a flame graph.

## Run configurations

A run configuration describes how to start something in your folder: a server, a script, a build. Configurations live in `.flint/run.json` in the folder. The file is meant to be committed, like `.idea/runConfigurations` or `.vscode/launch.json`.

### Types

| Type | Runs | Key fields |
|---|---|---|
| `command` | A program with arguments, or a whole shell line when there are no arguments | `command`, `args` |
| `go` | Builds a Go package or file, then runs the binary | `package`, `buildFlags`, `args` |
| `npm` | A `package.json` script, with the package manager chosen from your lockfile | `script`, `args` |
| `make` | A Makefile target (empty means the default target) | `target` |
| `python` | A Python script, or a module with `-m`, run with your interpreter (see [Requirements](#requirements)) | `program` or `module`, `args` |

Every type also accepts:

- `cwd`: the working directory, relative to the workspace folder;
- `env`: environment variables;
- `before`: a shell line run first (for example a build); the run stops if it fails;
- `profileURL`: a pprof endpoint for [profiling](#profiling-go-programs);
- `preparesWorktree`: `true` runs it once in the new worktree of each [agent task](ai-agents.md#ports-and-preparing-the-worktree), before the agent starts (one configuration at most);
- `debug`: debugger options: `adapter` (`dlv`, `debugpy` or `js-debug`; optional, and it must be the debugger the configuration uses), `stopOnEntry`, and `args` (extra Delve arguments; ignored by debugpy and js-debug).

A pytest run is a `python` configuration with `"module": "pytest"` and, for example, `"args": ["tests/test_api.py::test_login", "-x"]`.

### Example

```json
{
  "version": 1,
  "configurations": [
    {
      "id": "api",
      "name": "API server",
      "type": "go",
      "package": "./cmd/api",
      "args": ["--port", "8080"],
      "env": { "LOG_LEVEL": "debug" },
      "profileURL": "http://localhost:6060/debug/pprof/profile?seconds=10"
    },
    { "id": "web", "name": "Web dev server", "type": "npm", "script": "dev", "cwd": "web" },
    { "id": "lint", "name": "Lint", "type": "make", "target": "lint" },
    { "id": "seed", "name": "Seed database", "type": "command", "command": "./scripts/seed.sh --reset", "before": "make build" }
  ]
}
```

Flint validates the file and reports unknown fields or wrong types as errors. You don't have to write it by hand: "Add Configuration…" and "Edit Configurations…" in the command palette open an editor for it, and so does a right-click on the configuration selector in the title bar, whose menu also runs, debugs and stops the selected configuration.

### Detected configurations

Without a `run.json`, Flint detects Go `main` packages, `Makefile` targets and `package.json` scripts on its own. They are written to `run.json` only after you edit one.

### Running

The selector in the title bar shows the configurations of the active tab's folder. Next to it:

- **▶ Run** (`⌃R`) starts the selected configuration, or reruns it if it is already running;
- **↻ Rerun** starts it again;
- **■ Stop** (`⌘F2`) stops it.

Output appears in the run panel under the editor (the editor keeps its focus; click the console to type to the program), and `path:line` locations in it are clickable. The process runs in its own process group, so Stop also ends child processes (for example the program started by `go run` or `npm run`): Flint sends SIGINT, then SIGKILL after 3 seconds.

Hide the panel with its ✕ button, or with "Toggle Run Panel" (palette) or **Show Run Panel** in the ▶ menu; hiding does not stop the program or lose its output. Closing a tab in the panel stops its program, and dragging the divider above the panel changes its height.

With several folders in the window, each folder remembers its own selected configuration.

### When a run fails

If the program exits with a non-zero code, is killed by a signal you didn't send with Stop, or can't start, its tab shows **Fix with agent** (or "Fix Failed Run with Agent" in the palette). It puts the command line, the working directory, how the run ended and the last 80 lines of output in the agent chat's draft, so you can add to it before sending; `⌥`-click sends it right away. The environment variables the configuration sets are named, but their values are never included, and the whole text is redacted (tokens, passwords, your home folder) before it reaches the draft.

## Tests

### Running tests from the gutter

A ▶ appears in the gutter next to:

- Go: `func TestXxx` and `t.Run("…")` subtests;
- JavaScript and TypeScript: `describe`, `it` and `test` in `*.test.ts(x)` and `*.spec.*` files.

Click ▶ to run that test. The ▶ next to `package` (or on line 1 of a JavaScript file) runs the whole file; `⌥`-click it to run the whole package. `⌃⇧R` runs the test under the cursor.

After a run, each test shows ✓ (passed), ✗ (failed) or ↷ (skipped) next to it.

### The Tests tab

Results open in the **Tests** tab of the run panel: a tree of packages or test files, suites and tests with status and duration, failure output with clickable locations, **Rerun failed tests**, rerun of a single test, and **Fix with agent**, which sends the failures to the agent chat. When the run fails without a failing test (the package doesn't compile, `TestMain` panics), **Fix with agent** sends the test run, how it ended and the end of its output instead.

Command palette entries: "Run Tests in File", "Run Package Tests", "Rerun Failed Tests", "Fix Failed Tests with Agent" and "Fix Failed Run with Agent".

### Supported runners

| Language | How tests run | Per-test results |
|---|---|---|
| Go | `go test -json` | Yes |
| JavaScript / TypeScript | `node --test` (also through the repository's `test` script) | Yes |
| jest 27 or later, vitest 1.6 or later | The version in your `node_modules`, with your configuration, reporters and the `test` script's arguments | Yes |
| Other runners | Through the `test` script | Exit code only |

For jest and vitest, Flint reads your `test` script to find the runner. A script with shell variables, pipes, globs or a wrapper Flint doesn't know (`react-scripts test`) runs as it is and reports only the exit code. Flint writes nothing into your project. Rerunning one test, a file or the failed tests runs only those, without coverage. With jest before 29.2, reporters from your own configuration don't run in Flint.

## Test coverage

Coverage shows which lines your tests ran, which is most useful for code an agent has just written. It works for Go, JavaScript and TypeScript with jest or vitest, and Python with pytest.

1. Open a diff from the Commit panel and click **Coverage**, or choose "Run Tests of Changes with Coverage" in the palette, which runs each project with changes. For a single file, right-click it in the file tree, or use the ▶ menu in the title bar. Right-click a gutter ▶ for a single test.
2. When the run ends, a bar appears next to the line numbers, in the editor and in the diff: thin green for lines the tests ran, wide red for lines they didn't, wide yellow for lines that ran only in part.
3. The diff's toolbar says how many of the changed lines were tested. **✦ Add tests** writes a request for the missing tests into the agent chat; you review it before you send it.

**Coverage 78.3%** in the Tests tab lists the files, the least covered first, and has "Clear Coverage". When you edit a line, its bar disappears until you run the tests again.

| Language | What it needs | Tests run for a diff |
|---|---|---|
| Go | Nothing more | The changed packages, each covered by its own tests |
| jest 27 or later | Nothing more | The tests that import a changed file |
| vitest 1.6 or later | `@vitest/coverage-v8` or `@vitest/coverage-istanbul` | The tests that import a changed file |
| pytest | coverage.py 6.3 or later | All tests of the project |

Flint uses your project's own versions and configuration and never installs anything: when a package is missing, the message says which command installs it. The reports go to a temporary folder, not your project. For Python, Flint uses the interpreter from Settings ▸ Debugger, or the project's `.venv`.

Coverage runs your project's code, so it is off in Restricted Mode. In the worktree of an agent that worked in the sandbox, the tests run in a sandbox too, without a network.

## Debugger

Flint debugs Go with Delve, Python with debugpy, and JavaScript and TypeScript with js-debug (the debugger VS Code uses for Node). Everything after the start works the same for all of them: breakpoints, the current line, stack frames, variables, evaluating expressions, stepping, and handing a stop to the agent.

### Requirements

**Go**

- `dlv`: `go install github.com/go-delve/delve/cmd/dlv@latest`
- macOS developer mode: `sudo DevToolsSecurity -enable`

**Python**

- debugpy, installed for the interpreter that runs your program: `python -m pip install debugpy` (inside your virtualenv), or add it to the project's dev dependencies. If it is missing, the debug console says which interpreter lacks it and the command to run.
- Flint uses the interpreter set in **Settings ▸ Debugger ▸ Python interpreter**; when it is empty, the folder's `.venv/bin/python`, then `venv/bin/python`, then `python3` or `python` on your `PATH`. A `python` run configuration runs with the same interpreter.

**JavaScript and TypeScript**

- `node` on your `PATH` (or **Settings ▸ Debugger ▸ Node**).
- js-debug. Flint doesn't download it. Get `js-debug-dap-<version>.tar.gz` from the [vscode-js-debug releases](https://github.com/microsoft/vscode-js-debug/releases) (**Get js-debug…** in Settings ▸ Debugger opens the page), unpack it anywhere, and set **Settings ▸ Debugger ▸ js-debug** to the path of `js-debug/src/dapDebugServer.js`. If you use Neovim's Mason, its `js-debug-adapter` is found on your `PATH` or in Mason's folder without a setting.
- TypeScript files run with `node <file>`, which needs Node 22.18 or later (it strips the types). For older Node, debug a configuration that runs `tsx` or your build's output with source maps.

Settings ▸ Debugger shows, under each field, which program Flint would use now, or why it found none.

### Starting a debug session

- The bug button next to ▶ in the title bar, or `⌃D`, debugs the selected configuration. Configurations that can be debugged: `go`; `python`; `npm`; and `command` configurations that run `python` (or `python3`, a virtualenv's `python`) with a script or `-m module`, or `node` with its arguments. A `command` written as a shell line counts only when it is plain words, without quotes, variables or operators like `&&`. Other configurations run but can't be debugged; the configuration editor says which debugger a configuration uses.
- `⇧`-click the gutter ▶ next to a Go or JavaScript test to debug that test. Flint picks the test by name; jest and vitest run without their time limits, so a test doesn't fail while you look at it.
- "Debug Tests in File" in the palette, or **Debug Tests** in the file tree menu, for Go and JavaScript test files.
- **Debug File** in the palette, the file tree menu or the ▶ menu: a Python file runs as a script, or under pytest when it is a test file (`test_*.py`, `*_test.py`); a JavaScript or TypeScript file runs with `node <file>`. If an extension adds a debugger for the language, Debug File uses that one.

The debug console's first line says what starts ("Starting Dev with js-debug…"). A Node session follows every Node process the program starts (an `npm` script's `node`, a test runner's workers) and shows the one that stopped last; up to 16 processes are debugged at a time, and one that ended makes room for the next.

Python and Node debugging start only in a trusted folder (see [Restricted Mode](terminals.md#restricted-mode)): your interpreter, the folder's virtualenv and its scripts all run the folder's code. In Restricted Mode Flint says so and starts nothing.

### Breakpoints

Click the gutter of a Go, Python, JavaScript or TypeScript file (`.go`, `.py`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.ts`, `.tsx`, `.mts`, `.cts`), or of a file an extension debugs, or press `⌘F8`, to toggle a breakpoint on the current line. Breakpoints move with your edits and are saved with the session. "Remove All Breakpoints" clears them. Python and Node programs also stop on an uncaught exception.

To stop only sometimes, or to print instead of stopping, right-click in the breakpoint gutter and choose **Add Conditional Breakpoint or Logpoint…** (**Edit Breakpoint…** on an existing one), or press `⇧⌘F8` on the line:

| Field | Example | What it does |
|---|---|---|
| Condition | `user.id == 42` | Stops only when the expression, in the program's language, is true. |
| Hit count | `> 5`, `== 3`, `% 10` | Stops only on these hits of the line. The debugger defines the syntax. |
| Log message | `user is {user.name}` | Prints the message in the debug console instead of stopping. Text in `{ }` is evaluated. |

A conditional breakpoint is a dot with two lines through it, a logpoint a diamond; hover one to read what it does. When the running debugger can't set a breakpoint (it doesn't support hit counts, or the condition isn't valid), the mark becomes an outline, and its tooltip and the debug console say why. Files on a [remote machine](../how-to/work-on-a-remote-machine.md) take plain breakpoints only.

### When the program stops

The editor highlights the current line. The **Debug** tab shows the stack frames, the variables (expanded on demand) and a console with the program output, where you can also evaluate expressions.

| Shortcut | Action |
|---|---|
| `F9` | Resume |
| `F8` | Step over |
| `F7` | Step into |
| `⇧F8` | Step out |
| `⌘F2` | Stop |

"Pause Program" in the palette pauses a running program.

While the program is paused, the toolbar offers **Fix with agent** when it stopped on a panic or exception, and **Ask agent** on a breakpoint or step ("Ask Agent about Debugger Stop" in the palette). The agent's draft gets why it stopped, the panic or exception message, the top 10 stack frames with `file:line`, and the variables of the frame you're looking at (at most 40, each value cut at 120 characters); the frame's line is attached. Flint only reads what the debugger already shows: no expression is evaluated, so asking never changes the program's state. `⌥`-click sends right away.

### On a remote machine

The run configurations of a folder on another computer can be debugged where they run: open the folder as a [remote workspace](../how-to/work-on-a-remote-machine.md#debug-on-the-machine) and click **Debug** in the Remote panel's **Run and Debug** section. The adapter runs on that machine, with its debugger settings, and needs the folder trusted there.

## Profiling Go programs

### Profiling tests

This is the easiest path. Choose "Profile Tests in File" or "Profile Package Tests" from the ▶ menu in the title bar, the palette, the file tree menu (**Profile Tests**), or by right-clicking a gutter ▶ (also for a single test). Flint runs the tests with CPU and memory profiling in the Tests tab, then opens a profile tab.

### Profiling a running program

Go programs don't profile themselves, so a configuration needs a `profileURL` that points at the program's `net/http/pprof` endpoint, for example `http://localhost:6060/debug/pprof/profile?seconds=10`. Without `seconds`, Flint records for 10 seconds. Only localhost URLs are allowed.

Choose "Profile" in the palette. Flint starts the configuration if it isn't running, waits until it is listening, and fetches the profile. Without `profileURL`, it opens the configuration editor instead. "Cancel Profiling" stops a recording.

You can also open any `.pprof` file with "Open Profile File…".

### Reading the flame graph

The profile tab shows CPU and memory (allocated space by default; you can switch the sample type).

- Hover a frame for the function, `file:line`, flat and cumulative values and percentage.
- Click a frame to zoom in; `Esc` or **Reset Zoom** goes back.
- `⌘`-click or double-click a frame to open its source.
- Search highlights matching functions and shows their share.
- The **Top** view is a sortable table of functions (flat, cum, %).
- **Raw .pprof** copies the profile's path or reveals it in Finder, for example to use with `go tool pprof`.

## Notifications

When a run or test run finishes while Flint isn't the active app, you get a desktop notification and a count on the badge (the Dock icon on macOS). Turn this off in Settings ▸ Agents ▸ Notifications.

## Related

- [Run and test](../how-to/run-and-test.md)
- [Dev containers](dev-containers.md)
- [Debug a Go service](../use-cases/debug-a-go-service.md)
