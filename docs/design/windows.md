# Windows: a staged port, stage (a): Flint builds for Windows and CI tests it

Status: stage (a) is implemented; stages (b) to (d) are designed here only in outline. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request. Later stages get their own section here when they are designed.

## Problem

Flint runs on macOS and Linux. [site/why-flint.md](../../site/why-flint.md) tells Windows users "Windows is planned", but nothing in the repository works toward it: `GOOS=windows go build ./...` fails, so nobody who works on macOS or Linux notices when a change makes a port harder, and nobody on Windows can even try a build.

Wails v3 supports Windows (WebView2), and almost all of Flint is portable Go driving portable CLIs. What is not portable is a short list of Unix calls written straight into feature code, and a few subsystems that are Unix by nature: pseudo-terminals, Unix sockets with peer credentials, and the operating system's sandbox (Landlock and seccomp, `sandbox-exec`).

A port in one step would be large and half-done. Flint gets Windows in four stages, each shippable on its own:

| Stage | What it adds | What stays refused on Windows |
|---|---|---|
| **(a) Builds and is tested** (this design) | `GOOS=windows` builds and `go vet` for amd64 and arm64; Unix calls behind build tags with Windows implementations where they are simple and correct; a Windows CI job that tests the portable packages and builds the app unsigned; documentation of the preview | Terminals, the background session host, the command-line socket, agents, workflows, extension programs, the OS sandbox |
| **(b) Terminals and the command line** | Terminals on ConPTY, a Windows shell default (PowerShell, `cmd.exe`, Git Bash), the login-shell `PATH` import replaced by the registry's environment, named pipes instead of Unix sockets for the background host and the `flint` command line (with the caller identified by the pipe's client process and token) | Agents, workflows, extension programs, the OS sandbox |
| **(c) Agents and workflows unconfined, with a warning** | Agent chats, agent tasks, workflows and extension programs run without a sandbox after the user acknowledged a clear warning; every setting that asks for a sandbox still fails closed | The OS sandbox |
| **(d) A Windows sandbox** | An implementation of `internal/extensions/sandbox` for Windows (AppContainer or a restricted token with a job object; to be designed) | |

Stage (a) is what this document designs in full. It deliberately adds no Windows feature a user would notice beyond "it builds and opens": its value is that the code stops drifting away from Windows, and that stages (b) to (d) each fill a seam this stage leaves, instead of reworking feature code.

## What the user sees

- **A preview build from source.** On Windows 10 (1809+) or 11, amd64 or arm64, with Go, Node (for the frontend build only) and `wails3`, `wails3 task package:windows` builds `build\bin\flint.exe`. CI uploads an unsigned amd64 `flint.exe` from every run as an artifact. There is no release download, no installer and no code signing yet, so SmartScreen warns on first launch.
- **What works in the preview:** the window (WebView2, which Windows 10 and 11 ship), opening folders, the editor, search (ripgrep when installed, else the built-in search), Git through the user's `git` (Git for Windows), language servers, run configurations without a terminal (output through pipes, see [Runs](#runs-without-a-terminal)), the debugger, databases, the HTTP client, the project board, settings, and stored passwords in the Windows Credential Manager (`go-keyring` already uses it). Nothing of this is new code: it is the same code as on macOS and Linux, now compiled for Windows. Only the build and the portable packages' tests are verified in CI; the rest is "should work" and the docs say so.
- **What is refused, with a message that names Windows and the later stage:**
  - **Terminals** (New Terminal, run configurations that ask for a terminal fall back to pipes, Claude in a terminal tab): "Terminals are not supported on Windows yet."
  - **Background terminals** (`sessions.background`) and the **`flint` command line**: the background host and the command-line socket do not start ("… not supported on Windows yet"), exactly as they already refuse a system that cannot identify a socket's peer.
  - **Agents** (chats, agent tasks, Delegate, headless agents for commit messages and inline edits), **workflows** (every run), and **extension programs** (an extension's own process; themes, grammars, snippets and other declarative contributions still load): "Flint does not run agents, workflows or extension programs on Windows yet: it has no sandbox for Windows, and running them unconfined will need your explicit agreement (a later version)."
  - **Move to Trash** (file tree Delete), **Reveal in File Explorer** and **file watching** keep their existing honest fallbacks ("not supported on this system yet"; the tree refreshes on demand).
- **Where Flint keeps its files on Windows:** settings and state in `%AppData%\flint` (`os.UserConfigDir`, unchanged code), logs in `%LocalAppData%\Flint\Logs` (new, see [Logs](#logs)), passwords in the Credential Manager.

## How it is built

The rule stays the one in [ARCHITECTURE.md, Platforms](../ARCHITECTURE.md#platforms): what differs per system lives behind one small API with a file per system, and feature code does not branch on the system. Stage (a) applies it to every place that does not compile for Windows today, and adds `_windows.go` files only where the Windows version is short, correct and testable; everywhere else the `!unix` / `_other.go` fallback says what is not supported.

### What fails to build today

Found with `GOOS=windows go vet ./...` on `main` (iterating past each layer):

| Where | Unix-only use | Stage (a) change |
|---|---|---|
| `internal/terminal/terminal.go` (`hangUp`), `fg_other.go` | `syscall.Kill` on the process group, `unix.IoctlGetInt(TIOCGPGRP)` | `hangUp` moves to `hangup_unix.go`; `fg_other.go` becomes `fg_linux.go` (`linux`), and `pty_windows.go` holds `hangUp`, `foregroundGroup` and `processArgs` stubs that are never reached because `Start` refuses first (`ErrUnsupported`, [Terminals](#terminals)) |
| `internal/workspace/workspace.go` (`hardLinked`) | `*syscall.Stat_t` `.Nlink` | `osfile.LinkCount` ([below](#internalosfile-a-small-portable-file-api)) |
| `internal/dap/session.go`, `internal/lsp/server.go`, `internal/runner/runner.go`, `api_debug.go` | `Setpgid`, `syscall.Kill(-pid, …)` | `proctree.Isolate` / `Kill` / `Interrupt` ([below](#internalproctree-process-trees-on-windows)) |
| `internal/git/task.go` (`countLines`), `internal/agentsession/acpdriver/acpdriver.go` (`readRegular`) | `syscall.O_NOFOLLOW` | `osfile.OpenRegular` |
| Test files: `background_e2e_test.go`, `remote_app_test.go`, `cmd/flint-host/{main,helpers}_test.go`, `internal/agenthooks/agenthooks_test.go`, `internal/agenthost/hostmode/{e2e,relay_e2e}_test.go`, `internal/agentsession/acpdriver/{confine,driver}_test.go`, `internal/extensions/host/{host,sandbox,themes}_test.go`, `internal/extensions/sandbox/main_test.go`, `internal/git/task_test.go`, `internal/remote/helpers_test.go`, `internal/shellenv/shellenv_test.go`, `internal/vscodeimport/extensions_test.go` | `syscall.Kill`, `Mkfifo`, `Setsid`, `Getrlimit` | The Unix-only test, or the helper it uses, moves into a `_unix_test.go` file of the same package (a FIFO test tests a Unix feature); a file that is Unix-only throughout gets `//go:build unix`. Tests that are portable stay untagged. Where a helper kills a process group in a test, it uses `proctree.Kill` instead and stays portable |
| `internal/features/workflows/unsandboxed_test.go` | uses `newCLIFixture` from a `darwin \|\| linux` file without the tag | gets `//go:build darwin \|\| linux` (a latent bug on any other system) |
| `daemon_headless.go` (`-tags server,headless`) | `Setsid`, `ExtraFiles`, `CloseOnExec(int)` | Not ported: the headless build is Linux-only by design ([headless.md](headless.md)). `headless_guard.go` becomes `headless && (cgo \|\| !server \|\| windows)`, so `-tags server,headless` on Windows stops at the guard's undefined name like every other unsupported combination |

With a crude stub at each of these, every package, the `production` and `server` tags and `./cmd/...` vet and build for `windows/amd64` and `windows/arm64`, and `GOOS=windows CGO_ENABLED=0 go build -tags production -ldflags -H=windowsgui .` produces a working-size `flint.exe`: no cgo is needed on Windows (Wails v3 uses WebView2 through pure Go, `window_darwin.go` is the only cgo file of Flint and is `darwin`-only).

### `internal/proctree`: process trees on Windows

`proctree` already is the one API for "start in a group, signal the group" (`Isolate`, `Kill`, `Terminate`; `proctree_unix.go` and a `!unix` fallback that kills only the process). Stage (a):

- **Adds `Interrupt(p)`**: `SIGINT` to the group on Unix (what `runner.Stop` sends first today), `Kill` on Windows.
- **Moves the process-group callers that did not compile onto it**: `dap`, `lsp`, `runner` and `api_debug.go`. The four private copies in `internal/acp`, `internal/agentsession/claude`, `internal/agentsession/codex` and `internal/remote` (`process_unix.go` / `process_other.go` pairs) already compiled for Windows, with their own `taskkill` fallback, and belong to agent and remote code that stage (a) refuses on Windows; they are left as they are and move onto `proctree` with stage (c), where they start to matter. Behaviour on macOS and Linux is unchanged.
- **`proctree_windows.go`** replaces the `!unix` fallback on Windows (the fallback stays for other systems):
  - `Isolate(cmd)` sets `SysProcAttr{CreationFlags: CREATE_NO_WINDOW}`: a child of the GUI build (`-H windowsgui`) would otherwise open a console window. There is no process group to create: Windows does not deliver signals to groups.
  - `Kill(p)` runs `%SystemRoot%\System32\taskkill.exe /T /F /PID <pid>` (the path from `windows.GetSystemDirectory`, never `PATH`; the pid is an integer Flint formats itself, so there is nothing to validate) and waits for it. `/T` kills the tree by parent process id, as process groups do on Unix. Exit status 128 ("process not found") is a process already gone and returns nil, as `ESRCH` does on Unix; a nil `p` returns nil.
  - `Terminate(p)` and `Interrupt(p)` are `Kill(p)`: a GUI process has no console to send Ctrl+C or Ctrl+Break to, and `taskkill /T` without `/F` only posts `WM_CLOSE`, which console programs ignore. The grace periods callers wait before force-killing simply end early.
- **Why `taskkill` and not a job object:** a job object catches descendants that were re-parented and is the better tool, but assigning a process to one after `cmd.Start` races with its first children, and `os/exec` cannot create a process suspended. `taskkill /T` is a few lines, ships with every Windows, and is what the task needs now; a job object is the natural place for stage (d)'s sandbox to put a confined tree, and `proctree` is where it would replace `taskkill` ([Not yet](#not-yet)).

### `internal/osfile`: a small portable file API

A new package with two functions, each a file per system, used where feature code reached for `syscall` directly:

```go
// OpenRegular opens path read-only if, at the moment it is opened, it is a
// regular file and not a symbolic link (or any other reparse point). It never
// blocks on a FIFO or a device. The caller reads from the returned file only.
func OpenRegular(path string) (*os.File, error)

// LinkCount is the number of hard links to the file at path (not following
// a final symbolic link).
func LinkCount(path string) (uint32, error)
```

- **Unix (`osfile_unix.go`)**: `OpenRegular` is exactly what `git.countLines` and `acpdriver.readRegular` do today: `os.OpenFile(path, O_RDONLY|O_NONBLOCK|O_NOFOLLOW)`, then `f.Stat()` must be regular. `LinkCount` is `os.Lstat` and `Stat_t.Nlink` (moved from `workspace.hardLinked`).
- **Windows (`osfile_windows.go`)**: `OpenRegular` calls `windows.CreateFile(path, GENERIC_READ, FILE_SHARE_READ|FILE_SHARE_WRITE|FILE_SHARE_DELETE, nil, OPEN_EXISTING, FILE_FLAG_OPEN_REPARSE_POINT, 0)` and then `windows.GetFileInformationByHandle`: a handle whose attributes include `FILE_ATTRIBUTE_REPARSE_POINT` (a symbolic link, a junction) or `FILE_ATTRIBUTE_DIRECTORY` is closed and refused, otherwise it is wrapped with `os.NewFile`. `FILE_FLAG_OPEN_REPARSE_POINT` opens the link itself instead of its target, so this is the same single, race-free check as `O_NOFOLLOW` plus `fstat`, not an `Lstat` followed by an open. Windows has no FIFOs in the file system (named pipes live under `\\.\pipe\`), so there is nothing that could block. `LinkCount` opens the same way (with access 0, only attributes) and returns `NumberOfLinks`.
- **Callers**: `git.countLines` and `acpdriver.readRegular` call `OpenRegular` (their `Lstat` pre-check in `countLines` stays: it is a cheap early exit, not the guard); `workspace.hardLinked(info)` becomes `hardLinked(path)` with `LinkCount(path) > 1` (an error is "not hard-linked", as a failed type assertion is today).
- **Why a package and not a file in each caller:** the two callers had the same code, and a portable package is one that the Windows CI job can test (`workspace`, `git` and `acpdriver` are not, see [CI](#ci)). Its tests run on all three systems.

### Terminals

`internal/terminal` does not get a Windows terminal in stage (a). `terminal.Start` returns `terminal.ErrUnsupported` ("terminals are not supported on Windows yet") before it builds a command, from a one-line `ptySupported` constant (`pty_windows.go`: false; `pty_unix.go`: true). `creack/pty` builds on Windows and fails at run time; the constant makes the refusal explicit and the error Flint's own. Callers already show a terminal that failed to start as an error in its tab. Stage (b) replaces `pty_windows.go` with a ConPTY implementation of the same functions.

`internal/agent.InteractiveCommand` (merge conflicts in a terminal) is behind the same refusal as terminals, and behind the agent refusal below.

### Runs without a terminal

`internal/runner` runs a spec with `PTY: true` in a pseudo-terminal. On Windows it runs it with pipes instead (`useTerminal(spec) = spec.PTY && ptySupported`, the same constant pattern, in a pure function), and the console's first line says "(Windows: no terminal yet; output without colours, no input)". Run configurations, tests and debug launches then work, with plain output; refusing them would take away most of what the preview can do, and pipe mode is the runner's existing, tested path. `Stop` uses `proctree.Interrupt`, then `proctree.Kill`; `exitResult` already reads `syscall.WaitStatus`, which exists on Windows (never `Signaled`).

### Agents, workflows and extension programs: one refusal, one seam

Stage (c) will let these run unconfined after a warning, and stage (d) confined. So stage (a) refuses them at **one** function that both later stages replace, in the package that already answers "what can this system confine":

```go
// internal/extensions/sandbox
// CheckUnconfined reports whether Flint may run an agent, a workflow or an
// extension program on this system outside the sandbox when the user's
// settings allow that. nil on macOS and Linux (unchanged behaviour).
func CheckUnconfined() error
```

- `unconfined_windows.go` returns `ErrNoWindowsSandbox` (the message in [What the user sees](#what-the-user-sees)); `unconfined_other.go` returns nil. `sandbox` imports no Flint package, so every caller can use it without a cycle.
- **Called at the start of every path that launches such a process**, before any process exists:
  - `agentsession.Manager.open` (Start, Resume, StartWith, ResumeWith: every chat, agent task, Delegate, reviewer and defined agent, ACP drivers included).
  - `agent.Headless` and `agent.InteractiveCommand` (commit messages, inline edits, merge conflicts).
  - The workflow engine's run check (`checkRun` in `internal/features/workflows`, which every start goes through: `Start`, the panel, `flint workflow run`, schedules, `start_workflow`, a project item's workflow), so a run fails as a whole at once instead of at its first agent or script step. A run restored at startup cannot exist on Windows (none could have started), and would meet the refusal at its first agent anyway.
  - The extension host's program start (`internal/extensions/host`), for every extension with a program, whatever its manifest says about the sandbox. Extensions without a program are unaffected.
  Paths that start an agent CLI or an extension program: `agentsession.Manager.open` (all drivers: claude, codex, ACP), `agent.Headless`, `agent.InteractiveCommand`, the extension host's `ext.start` and the workflow `checkRun`. Agents started in a terminal tab need a terminal, which Windows refuses.
- **Fail closed where the user asked for a sandbox:** unchanged and independent of the above. `sandbox_other.go` already makes `Probe` unavailable and `wrap` and `launch` fail on Windows, so a confined chat (`agentTasks.sandbox: "on"`), a sandboxed script step and an extension with `RequireSandbox` never start there ([agent-sandbox.md, "Fails closed"](agent-sandbox.md)). Stage (a) keeps `sandbox_other.go` as it is (its `Reason` names `runtime.GOOS`) and adds no Windows sandbox code. In stage (d) a `sandbox_windows.go` takes Windows out of `sandbox_other.go`.
- **Seams for (c) and (d):** stage (c) changes `unconfined_windows.go` to return nil once the user acknowledged the warning (a setting, read through a function the app passes in, to be designed in (c)), and adds the warning to the UI; it does not touch a caller. Stage (d) adds `sandbox_windows.go` (`Probe`, `wrap`, `launch`, the probes) behind the existing `Support` and `Policy` types; it does not touch a caller or the refusal either. Neither needs a feature module to branch on the system.
- **Testable on Linux:** each caller reads the check through a package variable (`var checkUnconfined = sandbox.CheckUnconfined`), so a Linux test can make it fail and assert that nothing started (see [Tests](#tests)).

### Background host and command-line socket

Unchanged code. `hostmode.peerCredSupported` is false on Windows (`peercred_other.go`), so the background session host refuses to start and `clisock.Start` refuses to listen: no Unix socket is ever served to a peer Flint cannot identify. The app already treats a socket that did not start as "no command line" in the desktop build. Stage (a) only rewords the errors on Windows to say "not supported on Windows yet" (`hostmode.NoPeerCredMessage(goos, consequence)`, a pure function with a test; used by the host, the relay and `clisock`). Stage (b) replaces the transport with named pipes (`GetNamedPipeClientProcessId` and the client's token instead of peer credentials, a pipe DACL for the user only instead of `0700` folders); `clisock` and `hostmode` keep their APIs.

### Login-shell `PATH`

`shellenv.Load` asks the login shell for `PATH` and joins lists with `:`. On Windows that would corrupt `PATH` (`C:\…` contains a colon) and run `/bin/sh`, which is not there. A GUI process on Windows already inherits the user's full environment from the registry, so `Load` does nothing there: `importLoginPath(goos) bool`, a pure function (false for `windows`), decides it, and `Wait` returns at once. `UserShell` and its default are stage (b) (terminals). The sandbox policy's `strings.Split(PATH, ":")` (`sandbox/policy.go`) is never reached on Windows (no sandbox) and is left for stage (d).

### Logs

`diag.logDir(goos, stateHome)` gets a Windows case: `%LocalAppData%\Flint\Logs` (`os.UserCacheDir()` is `%LocalAppData%` on Windows; it is passed in like `stateHome`, so the function stays pure and the existing table test gets a `windows` row). Config stays `os.UserConfigDir()`/`flint` (`%AppData%\flint`) with no code change.

### Building the app: `wails3 task package:windows`

A new task in `Taskfile.yml`, next to `package:linux`:

```yaml
  package:windows:
    summary: Builds build/bin/flint.exe with its icon and manifest (Windows; unsigned)
    deps: [frontend]
    env:
      CGO_ENABLED: 0          # Wails v3 needs no cgo on Windows
      GOOS: windows
      GOARCH: '{{ARCH}}'
    cmds:
      - wails3 generate syso -arch {{ARCH}} -icon build/windows/icon.ico -manifest build/windows/wails.exe.manifest -info build/bin/windows-info.json -out flint_windows_{{ARCH}}.syso
      - go build -tags production -trimpath -ldflags="{{.LDFLAGS}} -H windowsgui" -o {{.BIN_DIR}}/{{.APP_NAME}}.exe
      - rm -f flint_windows_{{ARCH}}.syso
```

- `build/windows/` (icon, manifest, the NSIS files) was generated with the project and is used for the first time; `wails3 generate syso` does not fill the `{{.Info…}}` templates of `info.json` (they would end up literally in the file's properties), so the task writes `build/bin/windows-info.json` itself with the values of `build/config.yml` as plain text and the real `VERSION` (`0.0.0` for a dev build). The `.syso` file is generated in the root package (Go links a `*_windows_<arch>.syso` there) and removed after the build; `/*.syso` goes into `.gitignore` in case a build is interrupted.
- The header comment of `Taskfile.yml` lists the task. The Windows CI job installs `wails3` at the version of the module in `go.mod` (`go install github.com/wailsapp/wails/v3/cmd/wails3`, v3.1.0, whose `generate syso` has these flags) instead of `WAILS_VERSION`, so the CLI and the library match; the task refuses to run on a system other than Windows.
- No installer (`build/windows/installer` stays unused), no zip (the CI artifact is zipped by GitHub), no signing.

### CI

`.github/workflows/ci.yml` gets a Windows job and a cross-compile check in the Linux job.

**The package list, `.github/windows-packages.txt`.** Every Go package of the module is classified, one line each:

```
# test <package>: its tests run on windows-latest.
# skip <package> <stage>: <why>: not tested on Windows until that stage.
test flint/internal/fuzzy
skip flint/internal/terminal b: terminals need ConPTY
skip flint/internal/git -: tests drive fake git scripts written for sh
```

`scripts/windows-packages.sh` (bash, no dependencies) reads it, compares the `test` and `skip` lines with `GOOS=windows go list ./...`, fails with the names of packages that are missing from the file or listed but gone (so a new package must be classified in the pull request that adds it), and with `test` prints the packages to test. A package is skipped as a whole, never a single test, and every skip line says why and from which stage (`-` when the reason is the tests' fakes, not the feature).

The `test` list in the file is what the implementation could establish without a Windows machine: packages whose tests are pure Go with no shell fakes, PTYs, Unix sockets, signals, sandbox or Unix file modes (tests that assert `0o600` fail on Windows, which put `diag`, `restore`, `scratch`, `usage`, `config`, `settings` and `db` in `skip`), and packages without tests (built, nothing to run). The list was reviewed by reading the tests for Unix paths, shells and file modes; two packages (`internal/tools`, `internal/extensions/vars`) had Unix-only expectations and their tests now build expected values with `filepath` and re-exec the test binary. It has still not run on a Windows machine: the first `windows-latest` run may move a package to `skip` or show a path bug, and whoever opens the first pull request fixes it then. The design's starting candidates were: `internal/osfile` (new), `internal/proctree`, `internal/accounts`, `internal/clickhouse`, `internal/completions`, `internal/console`, `internal/daemon`, `internal/diag`, `internal/egress`, `internal/extensions/vars`, `internal/feature`, `internal/feature/featuretest`, `internal/features/todo`, `internal/features/update`, `internal/fuzzy`, `internal/jsonrpc`, `internal/redact`, `internal/release`, `internal/restore`, `internal/scratch`, `internal/textdiff`, `internal/textsafe`, `internal/tools`, `internal/update`, `internal/usage`, `cmd/nextversion`. The implementation runs this list on `windows-latest` (a draft pull request is enough), moves a package that fails for a reason outside stage (a) to `skip` with that reason, and fixes the code where the failure is a real Windows bug in a stage-(a) path (for example a `/`-joined path where `filepath.Join` belongs). It also tries the next candidates (`internal/config`, `internal/settings`, `internal/db`, `internal/prfeedback`) and adds the ones that pass. Known skips: `internal/watcher` (a no-op on Windows; its tests wait for events), the root package `flint` (the app; end-to-end tests with Unix processes), `internal/terminal`, `internal/runner`, `internal/shellenv` (stage b), `internal/agenthost/...`, `internal/cli/clisock` (stage b), `internal/agentsession/...`, `internal/agent`, `internal/features/workflows`, `internal/extensions/host` (stage c), `internal/extensions/sandbox` (stage d), and packages whose tests use fake CLIs written as shell scripts (`internal/git`, `internal/github`'s CLI parts, `internal/remote`, …).

**The Windows job:**

```yaml
  windows:
    name: Build and test (Windows, preview)
    runs-on: windows-latest
    timeout-minutes: 30
    defaults:
      run:
        shell: bash
    steps:
      - checkout, setup-go, setup-node (same pinned SHAs as the other jobs)
      - name: Install frontend dependencies (no install scripts)   # npm ci --ignore-scripts
      - name: Frontend tests and build                             # go run ../cmd/webbuild --test; go run ../cmd/webbuild
      - name: go vet
        run: go vet ./...
      - name: go test (portable packages, .github/windows-packages.txt)
        run: go test $(scripts/windows-packages.sh test)
      - name: Install wails3
        run: go install github.com/wailsapp/wails/v3/cmd/wails3
      - name: Package (unsigned flint.exe)
        run: wails3 task package:windows
      - uses: actions/upload-artifact@<pinned SHA>
        with:
          name: flint-windows-amd64-unsigned
          path: build/bin/flint.exe
          retention-days: 14
```

- No `-race`: on Windows it needs a C toolchain for cgo; the same code runs with `-race` on macOS and Linux. No bindings, gofmt, govulncheck or npm audit: they do not depend on the system and run in the macOS job.
- The arm64 Windows binary is not built on a runner (there is no free Windows arm64 runner to test it on); its build is checked by the cross-compile step below.
- `actions/upload-artifact` is a new action, pinned by commit SHA like every action ([PRINCIPLES.md](../PRINCIPLES.md)); `contents: read` stays the workflow's only permission.

**The cross-compile check on Linux**, in the `linux` job's x86_64 leg after the frontend build (`main.go` embeds `frontend/dist`, which must exist):

```yaml
      - name: Windows cross-compile (vet amd64 and arm64, production build, package list)
        if: matrix.arch == 'x86_64'
        run: |
          for arch in amd64 arm64; do
            GOOS=windows GOARCH=$arch go vet ./...
            GOOS=windows GOARCH=$arch CGO_ENABLED=0 go build -tags production -o /dev/null .
          done
          scripts/windows-packages.sh check
```

A macOS or Linux developer runs the same with `make vet-windows` (a new Makefile target with these lines; it needs a built frontend, which `make dev` or `go run ./cmd/webbuild` in `frontend/` produces). `make lint` does not call it, to keep `lint` fast.

### Settings and stored files

No new setting. Stored files on Windows: as on the other systems, under `%AppData%\flint`; logs under `%LocalAppData%\Flint\Logs`. No new file on macOS or Linux. `.github/windows-packages.txt` is a repository file for CI only.

### UI

No new UI. Errors appear where the action failed (the terminal tab, the chat's start error, the workflow run's error, the extension's state), as they do for any failure there. `lib/platform.ts` already treats a non-Mac user agent as Ctrl-modifier, which is correct for WebView2.

## Security

- **Nothing runs unconfined on Windows that would be confined elsewhere, and nothing runs unconfined that Flint confines nowhere either:** agents, workflows and extension programs do not start at all in stage (a) (`CheckUnconfined`), and the existing fail-closed paths (`sandbox_other.go`) still stop a confined chat, a sandboxed script step and an extension under `RequireSandbox` before any process starts. Stage (c) lifts the first refusal only behind the user's explicit agreement; the second only stage (d) lifts.
- **No socket without an identified peer.** The background host and the command-line socket keep refusing to start where peer credentials are unavailable; no Windows code path listens on a Unix socket or a pipe in stage (a).
- **`OpenRegular` on Windows is as strict as `O_NOFOLLOW` on Unix**: the final component is opened as itself (`FILE_FLAG_OPEN_REPARSE_POINT`), and a link, junction or directory is refused from the handle's own attributes, so there is no window between a check and the open. Intermediate components are resolved as before (`resolveInside` in `acpdriver`, the repository path in `git`).
- **`taskkill` is run by absolute path** (with `Isolate`, so no console window opens) from the system directory, with an integer pid and fixed flags: no `PATH` lookup, no user string on its command line.
- **Restricted Mode** is unchanged: language servers and run configurations, the things the preview does run, check workspace trust the same way on every system.
- **Unsigned artifact:** the CI artifact is for testers who build trust in it the same way as a source build; the docs say it is unsigned and preview-only. No release channel publishes it.

## Tests

- **`internal/osfile`** (runs on macOS, Linux and Windows CI): a regular file opens and reads; a directory, a symbolic link to a regular file, and a missing file are refused; on Unix a FIFO is refused without blocking (`osfile_unix_test.go`); `LinkCount` is 1 for a new file and 2 after `os.Link`. On Windows the symbolic-link case needs the privilege to create one, which `windows-latest` runners have; the test fails, not skips, if `os.Symlink` fails there, so a lost privilege is noticed.
- **`internal/proctree`** (all three systems): a test re-executes its own binary (a helper mode chosen by an environment variable) that starts a grandchild and blocks; `Kill` on the child ends both (the grandchild's pid, printed by the helper, is gone within a few seconds: `os.FindProcess` plus a zero-signal on Unix, `OpenProcess` plus `GetExitCodeProcess` on Windows, in a `_unix_test.go` / `_windows_test.go` helper). The existing "gone or never started is nil" test covers `Interrupt` too. `proctree_windows_test.go` checks that `Isolate` sets `CREATE_NO_WINDOW`.
- **Runner, dap, lsp, acp, claude, codex, remote** keep their tests on macOS and Linux; they now go through `proctree`, so those tests cover the move. `runner` gets a table test for `useTerminal(spec, supported)`.
- **The refusal's wiring, on Linux:** with `checkUnconfined` set to return an error, `agentsession.Manager.Start` returns it and the driver's `Start` is never called; `agent.Headless` returns it without running the fake agent; a workflow run start returns it and creates no run; the extension host does not start a program extension and reports the error in its state, while a declarative extension still loads.
- **Pure functions with a `windows` row:** `diag.logDir`, `shellenv.importLoginPath`, the host and socket messages, `terminal`'s `ptySupported` use.
- **Compile coverage:** every package vets for `windows/amd64` and `windows/arm64` on every Linux CI run, tests included (`go vet` type-checks test files), so a Unix-only call added to an untagged file fails CI on Linux, not only in the Windows job. The Windows stub files in skipped packages (`terminal`'s `pty_windows.go`, the refusals) are one-liners covered by that and by the wiring tests above.
- **The package list:** `scripts/windows-packages.sh check` fails CI when a package is unclassified or stale.
- **Not tested in CI:** that the window opens and the app is usable on Windows. A manual smoke test (start `flint.exe`, open a folder, edit and save a file, run a Git commit, start a run configuration, see the terminal and agent refusals) is listed in the pull request description with its result.

## Documentation

- **`docs/design/windows.md`**: this document; the implementation updates "Status".
- **`site/installation.md`**: a "Windows (preview)" section: build from source (`wails3 task package:windows`, the requirements: Windows 10 1809+ or 11, Go, Node for the frontend build, Git for Windows, WebView2, which Windows ships), or the unsigned CI artifact; SmartScreen on first launch; what is missing (terminals, background terminals and the `flint` command, agents, workflows and extension programs, Move to Trash, Reveal, file watching) and that they come in later versions. The "Requirements" lead mentions it.
- **`docs/FEATURES.md`**: a short "Platforms" entry: Windows preview, what works and what is refused, linking here; the headless entry already says "Not on macOS or Windows".
- **`README.md`**: the intro and "Requirements" say macOS and Linux, and a Windows preview built from source; "Build from source" gets the one Windows command.
- **`site/why-flint.md`**: "You work on Windows." becomes: Windows is a preview you build from source: the editor, Git, run and debug work, but terminals, agents and workflows do not run there yet.
- **`site/reference/faq.md`**: "Does Flint run on Windows or Linux?" says the same.
- **`docs/ARCHITECTURE.md`, Platforms**: a Windows column (WebView2; menu as Linux; watcher, Trash, Reveal: not yet; secrets: Credential Manager; logs and config paths), the `_windows.go` convention next to `_other.go`, `internal/osfile` and `proctree` named as the APIs for file identity and process trees, and a pointer to the staged plan here.
- **`docs/DEVELOPMENT.md`**: "Building on Windows" (the task, `make vet-windows` for developers on other systems, the package list and how to classify a new package).

## Not yet

Deliberately left out of stage (a), most of it planned for a later stage:

- **Terminals** on ConPTY, a Windows shell default, the `PATH` from the registry instead of a login shell, background terminals, the background host and the `flint` command line on named pipes: stage (b).
- **Agents, workflows and extension programs** without a sandbox, after a warning the user acknowledges: stage (c). **A Windows sandbox**: stage (d), including a job object for confined trees in `proctree`.
- **File watching** (`ReadDirectoryChangesW`), **Move to Trash** (the Recycle Bin, `SHFileOperation` or `IFileOperation`), **Reveal in File Explorer** (`explorer /select,`), the colour scheme from the registry: small, independent follow-ups through the existing `_other.go` seams; not needed to build or test.
- **Console windows of children not started through `proctree`**: `git` and other CLIs started with plain `exec.Command` may flash a console window in the GUI build. Fixing it means one exec helper with `CREATE_NO_WINDOW` for every child; it comes with stage (b), which touches process start-up anyway.
- **Release builds**: no Windows artifact in the release workflow, no installer (NSIS files exist in `build/windows/installer`), no code signing, no `winget` or Scoop, no auto-update, no arm64 binary built on a runner.
- **A `-race` Windows test run, and the root package's and skipped packages' tests on Windows.**
- **Case-insensitive path comparison**: trust and the sandbox `within` helpers compare paths case-sensitively. On Windows they must become case-insensitive before stages (c) and (d) rely on deny-lists, or a differently cased path walks past one.
- **Reparse points**: `osfile.OpenRegular` refuses every reparse point, OneDrive placeholders included, for now.
- **The headless build and `flint-host` (remote machines) for Windows.**
- **Windows remote machines** (already out of scope in [FEATURES.md](../FEATURES.md)).
