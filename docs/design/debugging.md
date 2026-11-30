# Debugging beyond Go: Python (debugpy) and Node/TypeScript (js-debug)

Today Flint debugs Go only: Delve (`dlv dap`) behind the DAP client in `internal/dap`, the bug button for `go` run configurations, ⇧-click on a Go test's gutter ▶, and breakpoints in `.go` files. Extensions can add a debugger for another language (manifest `contributes.debuggers`, "Debug File"), but nothing for Python or JavaScript ships with Flint. The [dogfooding discovery](../discovery/2026-11-29-dogfooding.md) (decision 4) found this is the most common reason a Python or TypeScript user leaves the window to check an agent's change.

The DAP client is already generic (it speaks to an extension's adapter over stdio). This design adds two built-in adapters, driven like `dlv`: programs the user installed, found on `PATH`, in the project's virtualenv or at a path in settings. Flint downloads nothing.

- **Python** through debugpy's adapter, `python -m debugpy.adapter`, over stdio.
- **Node and TypeScript** through js-debug's DAP server (vscode-js-debug's `dapDebugServer.js`, the standalone `js-debug-dap` release, or Mason's `js-debug-adapter`), over TCP.

Everything after the start is shared with Go: breakpoints (gutter, saved with the session), the stop line, stack frames, variables, evaluate, stepping, Fix with agent / Ask agent on a stop. The Go path does not change.

## What the user sees

- **Run configurations.** A new type `python` (a script or a module, with arguments) runs with the project's interpreter and debugs with debugpy. `npm` configurations and `command` configurations whose program is `node` debug with js-debug; `command` configurations whose program is a Python interpreter debug with debugpy. The bug button (`⌃D`) and "Debug '<name>'" in the ▶ menu are enabled for these; `make` and other `command` configurations stay run-only ("This configuration can't be debugged: only Go, Python, npm and node configurations can").
- **Debug File** (palette, file tree menu, ▶ menu) for `.py` and `.js` `.mjs` `.cjs` `.ts` `.mts` `.cts` files: a Python file runs as a script, or under pytest when it is a test file (`test_*.py`, `*_test.py`); a JavaScript or TypeScript file runs with `node <file>`. An enabled extension debugger for the file's language keeps "Debug File" for that language (as today); run configurations and the test gutter always use the built-in adapters.
- **JavaScript tests.** ⇧-click on a gutter ▶ in a `*.test.*` / `*.spec.*` file debugs that test or file, and "Debug Tests in File" works for them: Flint runs the same command the test run would (`testrun.PlanRun`: `node --test …`, the repository's `test` script) under js-debug, which attaches to every Node process it starts. A single test is selected by name only where the run can select it (node:test's `--test-name-pattern`); jest and vitest run the whole file, as their runs do.
- **Breakpoints** in the gutter and with `⌘F8` in `.py`, `.js`, `.jsx`, `.mjs`, `.cjs`, `.ts`, `.tsx`, `.mts`, `.cts` files, and in files of a language an enabled extension debugs. They are stored and restored with the session as Go's are (the session stores every path already). A session gets only the breakpoints of its adapter's file types.
- **Exceptions.** Python and Node sessions stop on uncaught exceptions (exception filter `uncaught`), so **Fix with agent** appears as it does on a Go panic.
- **Starting.** The console's first line says what starts: "Building and starting <name>…" for Go (unchanged), "Starting <name> with debugpy (/path/.venv/bin/python)…" or "Starting <name> with js-debug…".
- **When the adapter is missing**, the console says what to do, with the interpreter it used:
  - "debugpy isn't installed for /work/app/.venv/bin/python. Install it with `/work/app/.venv/bin/python -m pip install debugpy` (or add it to the project's dev dependencies), then try again. Settings ▸ Debugger chooses another interpreter."
  - "No Python interpreter found: Flint looked for .venv/bin/python and venv/bin/python in the folder, then python3 and python on your PATH. Set one in Settings ▸ Debugger ▸ Python interpreter."
  - "js-debug isn't installed. Download js-debug-dap-<version>.tar.gz from https://github.com/microsoft/vscode-js-debug/releases, unpack it, and set Settings ▸ Debugger ▸ js-debug to the path of js-debug/src/dapDebugServer.js (or install Mason's js-debug-adapter so it is on your PATH)."
- **Restricted Mode.** Python and Node debugging start only in a trusted folder: "Debugging app.py is off in Restricted Mode, because debugpy runs this folder's code (and its .venv's Python). Run Trust Folder from the command palette (or click Trust Folder in the Restricted Mode banner), then try again."

## Run configurations

`internal/runconfig` gets one type and two fields, and `Debug.Adapter` learns two names:

| Field | Type | Used by | |
|---|---|---|---|
| `type: "python"` | | | Runs `<interpreter> <program> <args…>` or `<interpreter> -m <module> <args…>`. |
| `program` | string | `python` | A `.py` file relative to `cwd` (not absolute, not escaping the folder, not starting with `-`, which Python would take as an option: write `./-x.py`). |
| `module` | string | `python` | A module name (`pytest`, `app.main`), checked against `^[A-Za-z_][A-Za-z0-9_.]*$`. Exactly one of `program` and `module`. |
| `debug.adapter` | `"dlv"` \| `"debugpy"` \| `"js-debug"` | all | Optional; when set it must match what the configuration debugs with (`dlv` for `go`, `debugpy` for Python, `js-debug` for Node). A name, never a path: the adapter's program comes from settings only. |

`debug.stopOnEntry` works for all three adapters. `debug.args` stays Delve-only and is ignored by debugpy and js-debug (documented), so a committed file cannot add adapter arguments.

A pytest run is a `python` configuration with `module: "pytest"` and `args: ["tests/test_api.py::test_login", "-x"]`.

**Which configurations debug** is one pure function, `runconfig.DebugTargetOf(c Config) (DebugTarget, bool)`, used by `CapabilitiesOf` (so the UI's `capabilities.debug` is right) and by `DebugAPI.Start`:

- `go` → Delve (unchanged).
- `python` → debugpy with `program` or `module`.
- `npm` → js-debug with `runtimeExecutable` = the package manager (`PackageManager(cwd)`), `runtimeArgs` = `run <script> [--] <args…>` (the same command `Resolve` runs).
- `command` with arguments, or a shell line made only of plain words (letters, digits, `-_./=:,+@%`, spaces: no quotes, variables or operators, so splitting on spaces is exact), whose program is
  - `python`, `python3`, `python3.N` or a path ending in `/python…`: debugpy, with `-m <module>` or the first argument as `program`; interpreter flags before them (`-u`, `-X dev`) are not supported and make the configuration run-only;
  - `node` or a path ending in `/node`: js-debug with `program` = the first argument not starting with `-`, the flags before it as `runtimeArgs`.
- Everything else: not debuggable.

`Resolve` gets the interpreter through `ResolveWith(root, c, Tools{Python: string})`; `Resolve(root, c)` stays and is `ResolveWith` with the defaults, so existing callers compile unchanged. The run path (`RunAPI`, the `run_configuration` MCP tool, `flint run`) passes the `debug.python` setting so Run and Debug use the same interpreter. `Launch` gets `Python *PythonTarget` (`Interpreter`, `Program`, `Module`, `Args`) next to `Go`, for the debugger.

Detection of Python entry points (`manage.py`, `[project.scripts]`) is [Not yet](#not-yet); "Debug File" covers the common case without a configuration.

## Settings

A new section `debug` in `internal/settings` (`debug.go`), shown as **Settings ▸ Debugger** (order 95, after Language Servers):

| Key | Type | Default | |
|---|---|---|---|
| `debug.python` | string | `""` | The Python interpreter for `python` configurations and debugpy. Empty: the folder's `.venv/bin/python`, then `venv/bin/python`, then `python3`, then `python` on the login `PATH`. |
| `debug.jsDebug` | string | `""` | js-debug's DAP server: the path of `dapDebugServer.js`, or of an executable that starts it (Mason's `js-debug-adapter`). Empty: `js-debug-adapter` on `PATH`, then Mason's default `~/.local/share/nvim/mason/packages/js-debug-adapter/js-debug/src/dapDebugServer.js`. |
| `debug.node` | string | `""` | The `node` that runs `dapDebugServer.js` and the program. Empty: `node` on `PATH`. |

Each value is a name looked up on `PATH`, an absolute path, or a path starting with `~/`; one starting with `-`, containing a NUL or a newline, or longer than 1,024 bytes is refused when saving (the same check as `languageServers.*.command`). The settings page shows, for each, what Flint would use now ("Using /work/app/.venv/bin/python" / "Not found"), from a bound `DebugAPI.Tools(root)` that only looks files up and runs nothing.

These are user settings (`settings.json`), never project files: a repository can't choose the adapter's program.

## How it is built

**`internal/dap`**:
- `conn.go`: reverse requests go to an optional `onRequest func(command string, args json.RawMessage) error` given to `newConn`; without one (Delve, debugpy, extensions) they are refused as today. The response is sent after the handler returns.
- `adapter.go`: `Adapter` gets `ExceptionFilters []string` and `Files []string` (file extensions whose breakpoints it takes; empty: all, as today). `launch` sends `setExceptionBreakpoints {filters}` after the breakpoints when filters are set; Delve and extension adapters set none, so their handshake is byte-for-byte unchanged.
- `debugpy.go`: `FindPython(root, setting, home string) (string, error)` (the order above; `.venv/bin/python` is taken when it is, after following symbolic links, an executable regular file: venvs link to the system Python, so the link's target may be anywhere, and the folder is trusted before any of this runs); `DebugpyAdapter(python, dir string, env []string) Adapter` (`[python, -m, debugpy.adapter]`, ID `debugpy`, `Files` `.py`, filters `uncaught`); `PythonLaunch{Python, Program, Module, Args, Cwd, Env, StopOnEntry}.JSON() json.RawMessage`: `{type: "debugpy", request: "launch", program | module, args, cwd, env, python: [interpreter], console: "internalConsole", redirectOutput: true, justMyCode: true, subProcess: false, stopOnEntry}`. A launch error whose stderr says `No module named debugpy` becomes the install hint.
- `jsdebug.go`: `FindJSDebug(setting, node string, nodeErr error, home string) ([]string, error)` returns the server's command line (`[node, dapDebugServer.js]` or `[js-debug-adapter]`); `NodeLaunch(...) json.RawMessage`: `{type: "pwa-node", request: "launch", program | runtimeExecutable + runtimeArgs, args, cwd, env, console: "internalConsole", outputCapture: "std", autoAttachChildProcesses: true, sourceMaps: true, stopOnEntry}`, `runtimeExecutable` defaulting to `debug.node`.
- `server.go`: `StartServer(ctx, Server, args, breakpoints, onEvent) (*Session, error)` for an adapter that listens on TCP and hands each debugged process to a child session (js-debug):
  1. Start `<argv…> 0 127.0.0.1` in its own process group (as every adapter). Read its stdout until a line `… listening at <host>:<port>` (at most 64 KiB and `startTimeout`); refuse a host that is not loopback; keep draining stdout into the stderr tail afterwards.
  2. Dial it; the root connection's `initialize` adds `supportsStartDebuggingRequest: true`; `launch` as usual.
  3. On a reverse `startDebugging {request, configuration}`: dial a new connection, `initialize`, send `request` (`launch` or `attach`) with `configuration` unchanged, wait for `initialized`, set the breakpoints and exception filters, `configurationDone`; then answer the reverse request. Children may ask for children (a script's `node` under `npm`). At most 16 live child connections per session: a child whose connection ended frees its slot (jest and vitest start and end workers), and one over the bound is refused with a message in the console. Every connection, root or child, has its `launch`/`attach` written right after the `initialize` answer and before waiting for `initialized`, so the configuration requests never precede it (js-debug and debugpy send `initialized` at once).
- `session.go`: `Session` keeps its connections as a root plus children. A small `target()` picks where a request goes: the child whose `stopped` event came last, else the newest live child, else the root. Stepping, threads, stack, scopes, variables, evaluate and exception info go to `target()`; `SetBreakpoints` goes to every connection (the answer from `target()`); `Stop` disconnects the children, then the root, then kills the process group. A child's `terminated`, `exited` and `initialized` events end that child only and are not forwarded; its `stopped`, `continued`, `output` and `breakpoint` events are. With no children (Delve, debugpy, extensions) `target()` is the root, so their behaviour is unchanged.
- `manager.go`: `StartAdapter` takes the `Adapter` with its new fields; `StartServer` next to it; `StartGo` unchanged.
- `ForFiles(bps map[string][]SourceBreakpoint, exts []string)` filters breakpoints to an adapter's file types.

**`internal/runconfig`**: the `python` type (its interpreter comes in `Tools`, found once per run: a workflow's script step finds it in the checkout, as the preview and a schedule's fingerprint do, and runs it in the worktree), `program` / `module`, validation, `ResolveWith`, `DebugTargetOf`, `CapabilitiesOf` from it, and the plain-word splitter for shell lines (`plainWords(line) ([]string, bool)`).

**`internal/settings`**: the `debug` section, defaults and the path check.

**App** (`api_debug.go`, with the adapter choice in a new `debug_adapters.go`):
- `DebugAPI.Start(id, root, cfg, bps)`: `DebugTargetOf(cfg)`; Go as today (no change to that branch); Python and Node first check `a.runTrusted(root)` (which also keeps a sandboxed agent task's worktree out), run the configuration's `before` step as Go does, find the adapter, and start it with `terminal.Environ()` plus the configuration's environment, the breakpoints filtered to its files.
- `DebugAPI.StartFile(id, root, path, bps)`: an enabled extension debugger for the file's language wins (unchanged code path); otherwise `.py` → debugpy (pytest for test files), JavaScript and TypeScript → js-debug with `node <file>`; otherwise the existing "no debugger" message. Same trust check.
- `DebugAPI.StartJSTest(id, root, file string, tests []string, bps)`: `fileInRoot`, trust, `testrun.PlanRun({Lang: js, Dirs: [dir of file], File, Tests})`, and its single step as js-debug's `runtimeExecutable` and `runtimeArgs` with the plan's `Cwd` and `Env`.
- `DebugAPI.Tools(root)` for Settings ▸ Debugger (paths only).
- Errors are written for the user, as the extension adapter's are: the file or configuration, what is missing, how to install it, the setting.

**Frontend**:
- `lib/debugFiles.ts` (pure, `node:test`): `builtinDebugger(path): 'go' | 'debugpy' | 'js-debug' | null` from the extension, `isPytestFile(path)`, `canSetBreakpoints(path, extensionDebugger)`, and the labels and console start lines.
- `FileView.tsx`: the breakpoint gutter when `canSetBreakpoints`; `featureCommands.ts`: `debug.toggleBreakpoint` the same, `debug.file` also for built-in files, `debug.testsInFile` also for JavaScript test files.
- `lib/testGutter.ts`: ⇧-click and the tooltip's "⇧-click: debug" for `testLang` `js` too; `store/debug.ts`: `debugTestMark` / `debugTestsInFile` call `StartJSTest` for JavaScript, `canDebug` falls back to `go`, `python` and `npm` when capabilities aren't loaded, the "only Go" toasts become the message above.
- `lib/runMenu.ts`, `RunWidget.tsx`: the disabled hint and the bug button's tooltip say "Debugging needs a Go, Python, npm or node configuration".
- `RunConfigDialog.tsx`: the `python` type with **Script** / **Module** (a switch) and **Arguments**; under the form, which debugger the configuration uses ("Debugging uses debugpy with the interpreter from Settings ▸ Debugger, or the folder's .venv" / "Debugging uses js-debug (Settings ▸ Debugger)") from the capabilities.
- `components/settings/DebuggerSection.tsx`: the three fields with their "Using …" line and the js-debug download link.
- Bindings regenerated (`runconfig.Config`, `DebugAPI`, settings).

No new Go module and no new npm package.

## Security

- **The adapter's program comes from the user.** It is `debug.python`, `debug.jsDebug` and `debug.node` from `settings.json`, or found on the login `PATH`, or — for Python only — the folder's `.venv` / `venv` interpreter. `.flint/run.json` can name an adapter (`debugpy`, `js-debug`) but never a program or adapter arguments.
- **Restricted Mode.** Every Python and Node debug start checks `runTrusted(root)` in Go, before anything is looked up or started: a virtualenv's interpreter, an npm script and `node <file>` all run the repository's code, so an untrusted folder starts nothing. This is the same rule as extension debuggers. The Go branch keeps its current behaviour.
- **Arguments.** Program, module, script and arguments travel in the DAP launch request as JSON values, never through a shell. Only a configuration's `before` step and a JavaScript test plan's step run through the user's shell, as they do for Run and for test runs. `module` is checked against a strict pattern; `program` and `cwd` stay inside the folder.
- **js-debug's socket.** Flint asks the server to listen on `127.0.0.1` with a port the system picks, and dials only a loopback address it printed. The listener is the server's own and unauthenticated, as with every DAP server; another local process could connect during the session (the same exposure as `dlv dap` and VS Code's js-debug). A session holds at most 16 live child connections.
- **Bounded.** The stdout read for the listening line (64 KiB), the start timeout (30 s), the number of live child sessions (16) and the exception text sent to the UI (4 KiB, as today) are constants.
- **Agent hand-offs** are unchanged: Ask agent / Fix with agent build the draft from what the debugger already shows, through `askAgent` and `redact`.

## Tests

No test needs debugpy, js-debug or Node; fake adapters speak DAP, as in `internal/dap/adapter_test.go`.

- `dap`:
  - A fake stdio adapter (the test binary re-executed, as `TestStartAdapterOverStdio` does) records the handshake: `setExceptionBreakpoints {filters: ["uncaught"]}` after the breakpoints when the adapter has filters and never otherwise (Delve's and an extension's handshake unchanged); breakpoints filtered by `Files`.
  - A fake TCP server prints `Debug server listening at 127.0.0.1:<port>`, answers the root's launch, sends `startDebugging`; the test checks that Flint dialed a second connection with the given configuration, set the breakpoints there, that `stopped` from the child is forwarded and requests (stack, variables, evaluate, next) go to the child, that `SetBreakpoints` reaches both, that a child's `terminated` does not end the session and the root's does, a 17th live child is refused while one that ended frees its slot, a non-loopback listening address is refused, no listening line within the timeout fails with the stderr tail, and `Stop` disconnects children before the root and leaves no process.
  - `conn`: a reverse request with a handler is answered with its result; without one it is refused as before.
  - `FindPython` (setting, `.venv`, `venv`, `PATH` order with fakes in a temporary folder; a `.venv/bin/python` link to an absolute interpreter accepted; a missing one), `FindJSDebug` (setting as `.js` and as an executable, `PATH`, Mason path under a temporary `HOME`, missing → the download hint), the debugpy "No module named debugpy" hint, `PythonLaunch` and `NodeLaunch` JSON (golden values).
  - Behind the `integration` build tag, `delve_test.go`'s companions `debugpy_test.go` and `jsdebug_test.go` debug a two-line program with the real adapters when installed (skipped otherwise): break, stack, variables, evaluate, step, exit.
- `runconfig`: the `python` type (program or module, both or neither refused, bad module, escaping program), `debug.adapter` names and mismatches, `DebugTargetOf` table (go, python, npm with each package manager, `command` with `python3 app.py`, `python -m pytest -x`, `/usr/bin/node --inspect-brk srv.js`, a quoted shell line, `make`, a `command` for `ls`), `CapabilitiesOf`, `ResolveWith` with and without an interpreter.
- `settings`: defaults, the path check.
- App: an untrusted root refuses `Start` (Python, Node), `StartFile` and `StartJSTest` before any process starts (a fake on `PATH` records none); an extension debugger still wins `StartFile` for its language; `Start` of a `go` configuration takes the unchanged path (the existing `api_debug_test.go` tests pass as they are); `StartJSTest` passes the plan's step and environment to the launch.
- Frontend: `lib/debugFiles.test.ts` (debugger by extension, pytest files, breakpoint files with and without an extension debugger, start lines), `lib/runMenu.test.ts` (the new hint), `lib/testGutter`'s debug decision for `js`.

## Documentation to update with the code

`docs/FEATURES.md` (Run configurations: the `python` type and which configurations debug; Debugger: Python and Node, breakpoint file types, requirements, Restricted Mode; the file tree's Debug Tests/Debug File), `site/guides/run-debug-test.md` ("Debugger (Go)" becomes "Debugger" with Go, Python and Node requirements and how to get js-debug; the types table; Debug File; JavaScript test debugging), `site/reference/settings.md` (the `debug` keys), `docs/ARCHITECTURE.md` (the `internal/dap` line: Delve, debugpy, js-debug; the reverse `startDebugging` and child sessions in the debugger paragraph; `.flint/run.json`'s new type in the stored files table).

## Unverified behaviour to check before the step that relies on it

Checked during implementation with debugpy 1.8.22 and js-debug-dap 1.97.1 (the `integration` tests): port 0 and the listening line, `startDebugging` with `launch` and `__pendingTargetId`, breakpoints on the root, debugpy's output events, a node command line given as `runtimeArgs` only (no `program`) and an npm script whose `node` is a nested child all work as assumed. Two surprises: js-debug numbers stack frames from 0, so "no frame" for evaluate is now -1; Python quotes the module in `No module named 'debugpy'`. A `command` configuration running `node` passes all of its arguments as `runtimeArgs` rather than splitting out `program`, so flags with values (`-r ts-node/register`) need no parsing. TypeScript through `node <file>` was not checked (Node 22 here).

- **js-debug's server with port 0.** That `dapDebugServer.js 0 127.0.0.1` listens on a free port and prints `Debug server listening at 127.0.0.1:<port>` on stdout (the current source does `server.listen(port, host)` and logs `server.address()`); if not, Flint picks a free port itself and passes it.
- **The child request.** That `startDebugging` asks for `launch` or `attach` with a configuration carrying `__pendingTargetId`, and that the child accepts it after `initialize` without `supportsStartDebuggingRequest`. nvim-dap does exactly this.
- **Breakpoints on the root.** That the root js-debug session accepts and ignores `setBreakpoints` and `configurationDone`; if it refuses them, they go to children only.
- **debugpy's output.** That `redirectOutput: true` with `console: "internalConsole"` sends the program's stdout and stderr as `output` events, and that `subProcess: false` keeps debugpy from sending its `debugpyAttach` event.
- **TypeScript files with `node <file>`.** Node 22.18 and later strip types by default, and the lines stay where they are, so breakpoints in `.ts` files match; older Node needs a configuration that runs `tsx` (js-debug follows its source maps).

## Not yet

- **Python test gutter** (▶ and ⇧-click next to `def test_…`): Flint has no Python test marks or pytest runs today; debug pytest through a `python` configuration or "Debug File" on a test file.
- **Per-test selection for jest and vitest** when debugging (they run the whole file, as their runs do).
- **Detected Python configurations** (`manage.py`, `[project.scripts]`, `__main__.py`).
- **Several processes at once in the UI**: a Node session follows the process that stopped last; a thread or process picker, and Python subprocesses (`subProcess: true`, debugpy's `debugpyAttach`).
- **Attach** to a running Python or Node process (`debugpy --listen`, `node --inspect`). Debugging a run configuration on a remote machine is built: [remote-workspaces-code.md](remote-workspaces-code.md).
- **Node's own inspector** without js-debug (Chrome DevTools Protocol), and browser debugging (`pwa-chrome`).
- **Choosing exception breakpoints** (all raised exceptions, user-unhandled) and `justMyCode` per configuration; conditional breakpoints and logpoints in the UI (the protocol fields exist).
- **Tool check rows** for debugpy and js-debug (the Settings page shows what is found).
- **Debugging from the `flint` command line** (Go has none either: a debug session is interactive), and in the headless daemon.
- **Installing the adapters** for the user (`pip install debugpy` into the venv, downloading js-debug): Flint shows the command and the link.
