# Windows: a staged port

Status: stage (a), Flint builds for Windows and CI tests it, is implemented (the sections up to [Not yet](#not-yet)). Stage (b), terminals on ConPTY, shells and named pipes, is implemented ([Stage (b)](#stage-b-terminals-shells-and-the-command-line); [what was decided while building it](#implementation-notes-stage-b) and [what is left](#not-yet-stage-b)); it was written without a Windows machine and is verified by the Windows CI job, so its manual smoke test below is still to be run by a person. Stage (c), agents and workflows without a sandbox after the user's explicit choice, is implemented ([Stage (c)](#stage-c-agents-workflows-and-extension-programs-without-a-sandbox); [what was decided while building it](#implementation-notes-stage-c)); like stage (b) it was written without a Windows machine, so the manual smoke test listed under its Tests is still to be run by a person. Stage (d) is designed here only in outline (with the seams stage (c) leaves for it). The small gaps the stages left (file watching, the Recycle Bin, File Explorer, the colour scheme, console windows, paths in the interface) were closed afterwards, see [After stage (c)](#after-stage-c-the-small-gaps). What is still missing before Windows can be called supported is one list, [What separates the preview from supported](#what-separates-the-preview-from-supported). This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request. Later stages get their own section here when they are designed.

## Problem

Flint runs on macOS and Linux. [site/why-flint.md](../../site/why-flint.md) tells Windows users "Windows is planned", but nothing in the repository works toward it: `GOOS=windows go build ./...` fails, so nobody who works on macOS or Linux notices when a change makes a port harder, and nobody on Windows can even try a build.

Wails v3 supports Windows (WebView2), and almost all of Flint is portable Go driving portable CLIs. What is not portable is a short list of Unix calls written straight into feature code, and a few subsystems that are Unix by nature: pseudo-terminals, Unix sockets with peer credentials, and the operating system's sandbox (Landlock and seccomp, `sandbox-exec`).

A port in one step would be large and half-done. Flint gets Windows in four stages, each shippable on its own:

| Stage | What it adds | What stays refused on Windows |
|---|---|---|
| **(a) Builds and is tested** (this design) | `GOOS=windows` builds and `go vet` for amd64 and arm64; Unix calls behind build tags with Windows implementations where they are simple and correct; a Windows CI job that tests the portable packages and builds the app unsigned; documentation of the preview | Terminals, the background session host, the command-line socket, agents, workflows, extension programs, the OS sandbox |
| **(b) Terminals and the command line** (implemented) | Terminals on ConPTY, a Windows shell default (PowerShell, `cmd.exe`, Git Bash), the login-shell `PATH` import replaced by the registry's environment, named pipes instead of Unix sockets for the background host and the `flint` command line (with the caller identified by the pipe's client process and token) | Agents, workflows, extension programs, the OS sandbox |
| **(c) Agents and workflows unconfined, with a warning** ([implemented](#stage-c-agents-workflows-and-extension-programs-without-a-sandbox)) | Agent chats, agent tasks, workflows and extension programs run without a sandbox once the user turned on a per-kind switch (`windows.allowUnconfined`) and confirmed it in a native dialog; off by default, everything stays refused with a message that says how to turn it on | The OS sandbox; Flint typing an agent into a terminal tab |
| **(d) A Windows sandbox** | An implementation of `internal/extensions/sandbox` for Windows (AppContainer or a restricted token with a job object; to be designed) | |

Stage (a) is what the first half of this document designs in full. It deliberately adds no Windows feature a user would notice beyond "it builds and opens": its value is that the code stops drifting away from Windows, and that stages (b) to (d) each fill a seam this stage leaves, instead of reworking feature code.

## What the user sees

- **A preview build from source.** On Windows 10 (1809+) or 11, amd64 or arm64, with Go, Node (for the frontend build only) and `wails3`, `wails3 task package:windows` builds `build\bin\flint.exe`. CI uploads an unsigned amd64 `flint.exe` from every run as an artifact. There is no release download, no installer and no code signing yet, so SmartScreen warns on first launch.
- **What works in the preview:** the window (WebView2, which Windows 10 and 11 ship), opening folders, the editor, search (ripgrep when installed, else the built-in search), Git through the user's `git` (Git for Windows), language servers, run configurations without a terminal (output through pipes, see [Runs](#runs-without-a-terminal)), the debugger, databases, the HTTP client, the project board, settings, and stored passwords in the Windows Credential Manager (`go-keyring` already uses it). Nothing of this is new code: it is the same code as on macOS and Linux, now compiled for Windows. Only the build and the portable packages' tests are verified in CI; the rest is "should work" and the docs say so.
- **What is refused, with a message that names Windows and the later stage:**
  - **Terminals** (New Terminal, run configurations that ask for a terminal fall back to pipes, Claude in a terminal tab): "Terminals are not supported on Windows yet."
  - **Background terminals** (`sessions.background`) and the **`flint` command line**: the background host and the command-line socket do not start ("… not supported on Windows yet"), exactly as they already refuse a system that cannot identify a socket's peer.
  - **Agents** (chats, agent tasks, Delegate, headless agents for commit messages and inline edits), **workflows** (every run), and **extension programs** (an extension's own process; themes, grammars, snippets and other declarative contributions still load): "Flint does not run agents, workflows or extension programs on Windows yet: it has no sandbox for Windows, and running them unconfined will need your explicit agreement (a later version)."
  - ~~**Move to Trash** (file tree Delete), **Reveal in File Explorer** and **file watching** keep their existing honest fallbacks~~: done, see [After stage (c)](#after-stage-c-the-small-gaps).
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

- ~~**Terminals** on ConPTY, a Windows shell default, the `PATH` from the registry instead of a login shell, background terminals, the background host and the `flint` command line on named pipes~~: done in stage (b), see [Stage (b)](#stage-b-terminals-shells-and-the-command-line).
- ~~**Agents, workflows and extension programs** without a sandbox, after a warning the user acknowledges~~: done in stage (c), see [Stage (c)](#stage-c-agents-workflows-and-extension-programs-without-a-sandbox). **A Windows sandbox**: stage (d), including a job object for confined trees in `proctree`.
- ~~**File watching** (`ReadDirectoryChangesW`), **Move to Trash** (the Recycle Bin), **Reveal in File Explorer** (`explorer /select,`), the colour scheme from the registry~~: done, see [After stage (c)](#after-stage-c-the-small-gaps).
- ~~**Console windows of children not started through `proctree`**~~: done with `proctree.NoWindow`, see [After stage (c)](#after-stage-c-the-small-gaps).
- **Release builds**: no Windows artifact in the release workflow, no installer (NSIS files exist in `build/windows/installer`), no code signing, no `winget` or Scoop, no auto-update, no arm64 binary built on a runner.
- **A `-race` Windows test run, and the root package's and skipped packages' tests on Windows.**
- **Case-insensitive path comparison**: stage (c) moved the comparisons agents and workflows rely on (trust, task worktrees, workspace file operations, the `..\` escape) to `internal/pathcmp`; the sandbox policy's own `within` helpers and the comparisons listed under [Not yet (stage c)](#not-yet-stage-c) still compare case-sensitively, which refuses rather than admits. Stage (d)'s deny-lists must also ask the system for the final path.
- **Reparse points**: `osfile.OpenRegular` refuses every reparse point, OneDrive placeholders included, for now.
- **The headless build and `flint-host` (remote machines) for Windows.**
- **Windows remote machines** (already out of scope in [FEATURES.md](../FEATURES.md)).

## Stage (b): terminals, shells and the command line

Status: implemented. Stage (a) left four refusals that this stage removes on Windows: terminals (`terminal.ErrUnsupported`), the background session host and the command-line socket (`hostmode.peerCredSupported` false), and the shell default (`shellenv.UserShell` has no Windows answer). It fills them through the seams stage (a) left, with no new module: everything Windows-specific is `golang.org/x/sys/windows` (and its `registry` package), already a dependency. Agents, workflows and extension programs stay refused (`sandbox.CheckUnconfined`, stage c), and nothing that a sandbox confines on macOS or Linux runs on Windows.

### What the user sees

- **Terminals work.** New Terminal opens the user's shell in a pseudo-console (ConPTY, Windows 10 1809 or later): colours, full-screen programs, resizing, Ctrl+C, input. Closing a tab hangs the shell up and, after the same grace as on Unix (`terminal.DefaultKillGrace`, 5 s), ends every process the tab started (a job object), so nothing it started outlives it. Tab titles follow the running command ("npm run dev"). Background terminals (`sessions.background`) keep running when the window closes, as on macOS and Linux.
- **The shell.** By default PowerShell 7 (`pwsh.exe`) when it is installed, else Windows PowerShell, else `cmd.exe`. A new setting, `terminal.shell` (with `terminal.shellArgs`), picks another one on every system: Git Bash (`C:\Program Files\Git\bin\bash.exe`), a specific PowerShell, or on macOS and Linux a shell other than `$SHELL`. Empty, the default, keeps today's behaviour on macOS and Linux.
- **`PATH`.** New terminals, Git, language servers and runs see the `PATH` the registry holds now (system and user), so a tool installed after Windows Explorer started is found without signing out.
- **Run lines.** A run configuration's shell line (`command` without arguments, `before`) and the test runner's project scripts run with `cmd.exe /d /s /c` on Windows, as `npm` runs scripts there, with Flint's own words (test file paths) quoted for `cmd.exe`.
- **The `flint` command line.** Typed in a Flint terminal tab, `flint workflow list`, `flint run approve …` and the other commands work, through a named pipe. `build\bin\flint.com` is the console program for it (a terminal finds `flint.com` before `flint.exe`); `flint <folder>` from a terminal opens the folder in the app. Commands that only read work from any terminal; commands that change something are accepted from Flint's own terminal tabs only (see [Classifying callers](#classifying-callers-on-windows)), and the refusal says so.
- **Still refused on Windows**, unchanged from stage (a): agent chats, agent tasks, workflows, extension programs, and now also the two ways Flint itself would type an agent into a terminal: **New Claude Terminal** and **reopening the agent a terminal ran** after a restart. They name the reason (`sandbox.ErrNoWindowsSandbox`). An agent CLI the user types into a terminal tab themselves runs as it would in any terminal emulator, as it does on macOS and Linux, where terminals are not sandboxed either.
- **Known differences from macOS and Linux**, in the docs: a tab's folder does not follow `cd` (the tab reopens where it started), agent CLIs in a tab show no working/waiting badge (Claude Code's hooks write to `/dev/tty`; stage c), and run configurations still run with pipes, not a terminal (no colours, no input).

### How it is built

#### Terminal sessions behind one small interface

`internal/terminal` today holds an `*exec.Cmd` and the PTY's `*os.File` in `session`, and calls `creack/pty`, `syscall.Kill(-pid)` and `TIOCGPGRP` from `terminal.go`, `title.go`, `resume.go` and `hangup_unix.go`. ConPTY cannot be started through `os/exec` (there is no `SysProcAttr` for a pseudo-console), so the session gets a private interface with a file per system:

```go
// console is a shell running in a pseudo-terminal: creack/pty on Unix
// (console_unix.go), ConPTY on Windows (console_windows.go, internal/conpty).
type console interface {
	io.ReadWriter          // output of the terminal / input to it
	Resize(cols, rows int) error
	Pid() int              // the shell's
	// Foreground is the process the user is running in the terminal: the
	// shell's pid (or 0) at the prompt, a command's while one runs.
	Foreground() (int, error)
	// HangUp is closing the terminal window: SIGHUP to the group on Unix,
	// ClosePseudoConsole on Windows; after grace, unless gone is closed, the
	// whole tree is killed.
	HangUp(gone <-chan struct{}, grace time.Duration)
	// Wait waits for the shell and returns its exit code. Read returns EOF
	// once the shell has exited and its output is drained.
	Wait() (int, error)
	Close() error
}

func startConsole(shell string, args []string, dir string, env []string, cols, rows int) (console, error)
```

- **Unix (`console_unix.go`)** is the code that is there now, moved: `pty.StartWithSize`, `pty.Setsize`, `Foreground` through `SyscallConn().Control` and `foregroundGroup` (`fg_darwin.go`, `fg_linux.go`), `HangUp` is today's `hangUp`. `session` keeps `console` instead of `cmd` and `pty`; `inspect`, `Resume`, `Cwd`, `ShellPIDs` and `pump` call the interface. Behaviour on macOS and Linux does not change, and the existing PTY tests (moved into `_unix_test.go` files, see [CI](#ci-and-the-package-list)) are what proves it.
- **Windows (`console_windows.go`)** adapts `internal/conpty` (below). `ptySupported` becomes true on Windows; `ErrUnsupported` stays for a Windows older than 1809 (`conpty.ErrUnavailable`: "terminals need Windows 10 1809 or later"). `creack/pty` is imported only from `console_unix.go`.
- `Environ()` stays the same list (`TERM=xterm-256color`, `COLORTERM`, `TERM_PROGRAM=flint`, `LANG`): programs ported from Unix (Git's `less`, `vim`) read them, and Windows programs ignore them.

#### `internal/conpty`

A new package, Windows only (a `doc.go` without a tag so it lists everywhere; the code is `//go:build windows`), with what a terminal needs and nothing else:

```go
// Start runs argv[0] (an absolute path) with args in a new pseudo-console of
// cols×rows, in dir, with env ("NAME=value"), inside a job object of its own.
func Start(argv []string, dir string, env []string, cols, rows int) (*Console, error)

func (c *Console) Read(p []byte) (int, error)  // the console's output (UTF-8, VT sequences)
func (c *Console) Write(p []byte) (int, error) // input; "\x03" is Ctrl+C
func (c *Console) Resize(cols, rows int) error // ResizePseudoConsole
func (c *Console) Pid() int
func (c *Console) Wait() (int, error)          // exit code, once the process ended
func (c *Console) HangUp()                     // ClosePseudoConsole: CTRL_CLOSE_EVENT to its programs
func (c *Console) Kill() error                 // TerminateJobObject: the whole tree
func (c *Console) Processes() ([]Proc, error)  // the job's live processes (pid, parent pid, start time)
func (c *Console) Close() error                // releases the handles; closing the job kills what is left
```

- **Start**, in this order: two anonymous pipes (`CreatePipe`); `CreatePseudoConsole` on their console ends, which are then closed in Flint; a job object (`CreateJobObject`, with `JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | JOB_OBJECT_LIMIT_BREAKAWAY_OK`); a `ProcThreadAttributeList` with `PROC_THREAD_ATTRIBUTE_PSEUDOCONSOLE`; `CreateProcess` with `EXTENDED_STARTUPINFO_PRESENT | CREATE_UNICODE_ENVIRONMENT | CREATE_SUSPENDED`, `bInheritHandles` false, `STARTF_USESTDHANDLES` with null standard handles (so a Flint started from a console, `make dev`, does not hand its own to the shell); `AssignProcessToJobObject`; `ResumeThread`. Creating the process suspended is what stage (a)'s `proctree` could not do through `os/exec`: the shell is in the job before it runs a single instruction, so no child escapes it. Any failure undoes what was made, in reverse.
- **The command line** is `windows.ComposeCommandLine(argv)` (the Microsoft C runtime's rules, which `pwsh`, `powershell`, `bash` and `cmd`'s own argument parsing accept for the shells' plain flags; no user text goes on it: the shell and its arguments come from settings or detection). `argv[0]` must be absolute (`exec.LookPath` runs in `shellenv`, never here), and is also passed as `lpApplicationName`, so `CreateProcess` does not search for it.
- **The environment block** is built from `env`: names compared case-insensitively (`Path` and `PATH` are one variable on Windows; the last one wins, as `os/exec` does), sorted, UTF-16, double-NUL-terminated. Entries with a NUL are refused.
- **Exit and EOF.** ConPTY keeps its output pipe open after the shell exits. A goroutine waits for the process handle (`WaitForSingleObject`), reads the exit code (`GetExitCodeProcess`), then calls `ClosePseudoConsole` while `Read` keeps draining (before Windows 11 24H2 `ClosePseudoConsole` blocks until the output is read), and `Read` then returns `io.EOF`. `pump` in `terminal.go` already reads to EOF before it waits, so the order there is unchanged.
- **Hang-up and stop.** `HangUp` calls `ClosePseudoConsole` (once; the exit path above shares a `sync.Once`): the console host sends `CTRL_CLOSE_EVENT` to every process attached to the console, which is Windows' equivalent of `SIGHUP` from a closed terminal, and console programs end on it unless they handle it. `console_windows.go`'s `HangUp` does that, then waits for `gone` or the grace and calls `Kill` (`TerminateJobObject`, exit code 1), exactly the shape of the Unix version. `Close` closes the job handle last, and `KILL_ON_JOB_CLOSE` ends whatever is still in it (a GUI program started from the tab, a background `Start-Process`): when a tab is gone, so is everything it started, also when the shell exited by itself. A program that explicitly asks to leave (`CREATE_BREAKAWAY_FROM_JOB`) may, which `BREAKAWAY_OK` allows; that is the Windows version of `setsid`/`nohup`.
- **A job inside a job.** When Flint itself runs inside a job (started from another IDE's terminal), Windows 8 and later nest jobs, so the terminal's job is created inside it; nothing to do.
- **Processes** lists the job's processes (`QueryInformationJobObject(JobObjectBasicProcessIdList)`) joined with a `CreateToolhelp32Snapshot` for each one's parent pid, executable name and start time (`GetProcessTimes`). The foreground detection uses it.

#### Foreground process, titles, folder and resume on Windows

Windows has no foreground process group on a console. `Foreground` on Windows therefore picks, from `Processes`, the **newest live direct child of the shell** that is not the console host (`conhost.exe`, `OpenConsole.exe`); none means the prompt. That is right for the common case, a command typed at the prompt, and wrong for a background job of the shell (`Start-Job` and `&` in PowerShell 7 start a child process), which shows as the running command until it ends; the docs say so. It is a pure function over a `[]conpty.Proc` (`foregroundOf(shell int, procs []Proc) int`) with a table test.

- **Command lines** (`processArgs` on Windows, also `terminal.ProcessArgs` for `clisock`): `OpenProcess(PROCESS_QUERY_LIMITED_INFORMATION)`, `NtQueryInformationProcess(ProcessCommandLineInformation)` (Windows 8.1+; a `UNICODE_STRING`, bounded to 32 KiB, the system's own limit), split with `windows.DecomposeCommandLine`. A process of another user, or a protected one, cannot be opened: an error, as on Unix.
- **Program names.** `programName` (tab titles, `ProgramName` for the caller check) learns Windows names, decided by a pure function with the system as a parameter so Linux tests cover both: on Windows the base name is taken with `\` and `/` as separators, compared case-insensitively, and loses `.exe`, `.cmd`, `.bat`, `.com` or `.ps1`; `cmd.exe /c <program> …` (and `/d /s /c`) is named after `<program>` (npm's `.cmd` shims run that way); an interpreter (`node`, `bun`, `python`, …) running an absolute script is named after the script as on Unix, and a script inside `node_modules\<package>\` or `node_modules\@scope\<package>\` is named after the package with a trailing `-code` or `-cli` dropped (`@anthropic-ai\claude-code\cli.js` is `claude`, `@google\gemini-cli\…` is `gemini`, `@openai\codex\bin\codex.js` is `codex`), because npm's PowerShell shims start `node.exe` with the script's real path. On macOS and Linux nothing changes.
- **Folder.** Reading another process's current directory on Windows means reading its memory (the PEB), which is fragile across architectures and not worth it here: `processCwd` returns an error on Windows, `TerminalAPI.Cwd` returns "" (as for any terminal whose folder is unknown), the tab title keeps the folder it started in and a restarted Flint reopens it there. Shell integration sequences (OSC 7, Windows Terminal's OSC 9;9) are the better way and are [not in this stage](#not-yet-stage-b).
- **Resume** works through the same `Foreground` and `processArgs`, but on Windows Flint does not type an agent back in (next section), so it is only reached by tests there.

#### Agents Flint would start in a terminal

With terminals working, two paths would start an agent CLI on Windows without a sandbox and without the warning stage (c) will add: **New Claude Terminal** (`TerminalAPI.ClaudeCommand` returns the line the UI types) and **session restore** (`TerminalAPI.Resume` tells the UI to type `claude --resume <id>` or `codex resume --last`). Both call `sandbox.CheckUnconfined` through a package variable (`var checkUnconfined = sandbox.CheckUnconfined`, as `agent` and the extension host do): `ClaudeCommand` returns its error, which the UI shows as it shows any start error; `Resume` returns the zero `Resume`, so the terminal reopens with no command typed. On macOS and Linux both are unchanged (`CheckUnconfined` is nil there). Stage (c) lifts them together with the other refusals, without touching these callers.

#### Shells: detection, the setting, `PATH`, run lines and quoting

All in `internal/shellenv`, as pure functions with a system parameter where they differ, so the tables run on Linux:

**The terminal's shell.** A new type and one function decide it on every system:

```go
// Shell is a program to start in a terminal and its arguments.
type Shell struct {
	Path string
	Args []string
}

// TerminalShell is the shell new terminal tabs start: the setting when it
// names one (its arguments, or the default ones for its kind), else the
// system's default with its default arguments.
func TerminalShell(setting Shell) (Shell, error)
```

- **Default on Windows** (`defaultShell(goos, look)`, `look` being `exec.LookPath` after the `PATH` import): `pwsh.exe` on `PATH`, else `%ProgramFiles%\PowerShell\7\pwsh.exe` when it exists, else `<system directory>\WindowsPowerShell\v1.0\powershell.exe`, else `<system directory>\cmd.exe` (the system directory from `windows.GetSystemDirectory`, never `PATH` or `%ComSpec%`). `SHELL` is ignored on Windows: Git Bash and MSYS2 set it inside their own environment, and a stray user variable must not pick a Unix path. **On macOS and Linux** the default is today's `$SHELL`, else `/bin/zsh` or `/bin/bash` / `/bin/sh`, with `-l`.
- **Default arguments by kind** (`shellKind(path)`, by base name without extension, case-insensitive on Windows): POSIX shells (`sh`, `bash`, `zsh`, `dash`, `ksh`, `fish`) get `-l`, as today; `pwsh` and `powershell` get `-NoLogo` (PowerShell's `-Login` exists only on Unix); `cmd` gets none; an unknown program gets `-l` on Unix, as today, and none on Windows.
- **The setting.** `terminal.shell` (string, default "") and `terminal.shellArgs` (list, default empty) in `settings.json`. `settings.Terminal` becomes `TerminalSettings{Font; Shell string; ShellArgs []string}` with `Font` inlined, as `EditorSettings` does, so existing files read the same. Validation (`settings.validateTerminalShell`): `shell` is empty, an absolute path, or a bare program name (`^[A-Za-z0-9._+-]{1,64}$`, resolved with `exec.LookPath` when a terminal starts, never relative to a folder), at most 1,024 bytes; `shellArgs` at most 16 words of at most 256 bytes, no NUL, CR or LF; `shellArgs` without `shell` is a problem. An invalid value is reported like other settings problems and the default is used. A missing program is the terminal's start error, in its tab. The setting is the user's own file, so Restricted Mode does not apply, as for the font.
- **Who reads it.** `terminal.Manager.SetShell(shellenv.Shell)` (default: the zero value, detection) is called by the window on startup and on every settings reload, and by the background host at start and in its `OnSettingsChanged` (`hostShell(configDir)`, next to `hostReplayKiB`). `Start` uses `Options.Shell` when the caller set one (tests, `AllowShell`), else `TerminalShell(manager's setting)`. The host still refuses a shell sent over the wire: it reads the setting from `settings.json` itself. A Settings ▸ Terminal field "Shell" (placeholder "Automatic") and "Arguments" edit the two keys; bindings are regenerated.

**`PATH` from the registry.** Stage (a) made `Load` do nothing on Windows. Stage (b) replaces the login-shell probe there with a registry read (`importPath(goos)` returns `"login"` or `"registry"`): `HKLM\SYSTEM\CurrentControlSet\Control\Session Manager\Environment\Path` then `HKCU\Environment\Path` (`golang.org/x/sys/windows/registry`, read-only; `REG_EXPAND_SZ` expanded with `ExpandEnvironmentStrings`, `REG_SZ` as is; anything else or a value over 32 KiB ignored), joined, then every entry of the current `PATH` that is not already there. `mergePaths` takes the separator (`os.PathListSeparator`) and a key function (case-insensitive and without a trailing `\` on Windows; unchanged on Unix). `fallbackDirs` is Unix-only (Windows installers write `PATH` into the registry). No login shell runs on Windows; `Wait` returns once the read is done (a few milliseconds). The rest of the environment is inherited as before.

**Run lines.** `runconfig.Shell(line)` runs a line with `shellenv.UserShell() -c line` today, which on Windows is `/bin/sh`, which is not there. It becomes `shellenv.LineCommand(goos, line)`:

- **macOS and Linux:** unchanged, `$SHELL -c line` (the terminal setting does not apply to runs, so nothing changes for anyone who sets it).
- **Windows:** `<system directory>\cmd.exe` with the exact command line `cmd.exe /d /s /c "<line>"`. `cmd.exe` because exit codes are exact (PowerShell's `-Command` reports 1 for most failures), because `npm` runs `package.json` scripts with it on Windows, and because a project's `.flint/run.json` shared by a team must not run differently for people who picked different terminal shells. `/d` skips AutoRun from the registry; `/s` with the outer quotes passes the line through unchanged. Go's argument quoting would escape the line's own quotes with backslashes, which `cmd.exe` does not read, so `runconfig.Command` gets a `CmdLine string` field, set only here, that the runner puts in `SysProcAttr.CmdLine` (`cmdline_windows.go`; on Unix the field is never set and a file `cmdline_other.go` ignores it). The line is the user's own (their run configuration) or a project's script, exactly as on Unix; Flint does not make it up.

**Quoting Flint's own words.** Where Flint adds words to a line that a shell will read, they are quoted for that shell (`shellenv.Quote(kind, word) (string, error)`):

| Kind | Rule | Refused |
|---|---|---|
| POSIX | as today: plain words as they are, else `'…'` with `'` as `'\''` | — |
| PowerShell | plain words as they are, else `'…'` with every single quote doubled, including the typographic ones PowerShell also treats as quotes (`‘ ’ ‚ ‛`) | NUL |
| cmd | plain words (`[A-Za-z0-9_\-./:\\+@]`) as they are, else `"…"` (inside the quotes `&`, `<`, `>`, `^`, `(`, `)` and the pipe character are literal); `,`, `;` and `=` are not plain, because `cmd.exe` and a batch file's `%1` split at them, so `key=value` is quoted to stay one argument | a word with `"`, `%`, `!`, CR, LF or NUL, with an error naming it: `%VAR%` expands even inside quotes, and a `"` cannot be escaped reliably |

- **Callers in this stage:** `testrun`'s `quoteAll` (test file paths and reporter flags added to a project's script) uses the run line's kind (`cmd` on Windows, POSIX elsewhere, where it is today's `runconfig.Quote`); a refused word fails the test run with its error ("the file name … cannot be passed to cmd.exe") instead of running something else. `runconfig.Quote` (the label shown for a command) keeps POSIX quoting: it is a display string, not executed.
- **Not callers yet:** `agent.InteractiveCommand` (typed into a terminal, refused on Windows until stage c, which will quote for the terminal's shell kind), "Copy as curl" (`httpfile`, a clipboard text for the user) and the frontend's `describeRunCommand` (a description in prompts) stay POSIX; see [Not yet](#not-yet-stage-b).

#### Named pipes: `internal/winpipe`

The background host and the command line need a local stream with a kernel-checked peer. On Windows that is a named pipe. A new package, Windows only like `conpty`, about 300 lines on `x/sys/windows`:

```go
// Listen creates the pipe name (\\.\pipe\…) as its first instance, so a name
// someone else already holds is an error, not shared. Only the current user
// and SYSTEM may open it, remote clients are rejected, and a client of a
// lower integrity level than this process cannot write to it.
func Listen(name string) (*Listener, error)
func (l *Listener) Accept() (net.Conn, error) // *Conn; others are refused, see below
func (l *Listener) Close() error
func (l *Listener) Addr() net.Addr

// Dial opens name as a client that allows the server to identify it but not
// to impersonate it, and returns only after checking that the server process
// runs as the current user.
func Dial(ctx context.Context, name string) (*Conn, error)

// Conn is a net.Conn with deadlines; PeerPID is the client's process id
// (server side) or the server's (client side), as the kernel recorded it.
func (c *Conn) PeerPID() int

// CurrentUser is the SID this process runs as.
func CurrentUser() (*windows.SID, error)
```

- **The security descriptor** is built from SDDL with the current user's SID: `O:<user>D:P(A;;GA;;;<user>)(A;;GA;;;SY)S:(ML;;NW;;;<own integrity>)`. `P` makes the DACL protected (nothing inherited); only the user and SYSTEM are allowed, so another user's open fails with access denied in the kernel, before Flint sees anything; and the mandatory label at Flint's own integrity level (read from its token, `TokenIntegrityLevel`; setting a label at or below one's own level needs no privilege) with no-write-up stops a lower-integrity process of the same user (a sandboxed browser renderer, an AppContainer, a low-integrity download) from writing to it, and above all stops a normal process from driving an **elevated** Flint (run as administrator), which would otherwise be an elevation of privilege.
- **The pipe:** `CreateNamedPipe(name, PIPE_ACCESS_DUPLEX | FILE_FLAG_OVERLAPPED [| FILE_FLAG_FIRST_PIPE_INSTANCE on the first], PIPE_TYPE_BYTE | PIPE_READMODE_BYTE | PIPE_WAIT | PIPE_REJECT_REMOTE_CLIENTS, PIPE_UNLIMITED_INSTANCES, 64 KiB, 64 KiB, 0, &sa)`. Byte mode: both protocols are newline-delimited JSON-RPC on a stream (`internal/jsonrpc`), unchanged.
- **Accept** keeps exactly one instance waiting. It issues `ConnectNamedPipe` with an `OVERLAPPED` whose event it owns, and waits for that event or the listener's close event (`WaitForMultipleObjects`; one OS thread per listener, which is two at most). `ERROR_PIPE_CONNECTED` is a client that came first; `ERROR_NO_DATA` one that already left (disconnect and retry). On close it cancels with `CancelIoEx` and closes the waiting instance. It creates the **next** instance before it hands over the connected one, so the name never has zero instances, which is the moment another process could create it. The connected handle is then wrapped with `os.NewFile`: since Go 1.25 a handle opened with `FILE_FLAG_OVERLAPPED` joins the runtime's I/O completion port, which gives non-blocking reads and writes, deadlines (`SetReadDeadline`, used by both servers) and a `Close` that ends a pending read. `ERROR_BROKEN_PIPE` and `ERROR_PIPE_NOT_CONNECTED` read as `io.EOF`. `Conn` is that `*os.File` with `LocalAddr`/`RemoteAddr` (the pipe name) to satisfy `net.Conn`.
- **The peer, server side.** Before a byte is read, `Accept` gets the client's pid (`GetNamedPipeClientProcessId`), opens it (`PROCESS_QUERY_LIMITED_INFORMATION`), reads its token's user and integrity level (`OpenProcessToken(TOKEN_QUERY)`, `GetTokenUser`, `TokenIntegrityLevel`) and closes the connection unless the user is ours and the level at least ours (a pure function, `checkPeer(peerSID, peerLevel, ownSID, ownLevel) error`, with a table test). The DACL and label already make this unreachable for another user; it is the same defence in depth as the uid check after a `0600` socket on Unix, and the pid is what the command line's caller check needs. A client that cannot be opened (already gone) is refused. Impersonation (`ImpersonateNamedPipeClient`) would identify the connection rather than the pid, but needs a locked OS thread and a token level from the client; with the DACL in front, reading the pid's token is enough, and the pid-reuse window is the same as on Unix (documented there).
- **The peer, client side.** `Dial` opens the pipe with `CreateFile(GENERIC_READ|GENERIC_WRITE, 0, nil, OPEN_EXISTING, FILE_FLAG_OVERLAPPED | SECURITY_SQOS_PRESENT | SECURITY_IDENTIFICATION)`, so a server can learn who the client is but cannot act as it, waits with `WaitNamedPipeW` (not in `x/sys/windows`; loaded with `windows.NewLazySystemDLL("kernel32.dll")`, which only loads from the system directory) while all instances are busy, in slices bounded by `ctx`, then checks the server's process (`GetNamedPipeServerProcessId`, same token check) **before writing anything**: a pipe squatted by another user, who could then read the token in `hello`, is refused. `ERROR_FILE_NOT_FOUND` is "nobody listens" (`ErrNotRunning` for the callers).
- **Why not a library.** `github.com/Microsoft/go-winio` does this and more (its own completion port, message mode, security descriptor parsing, HVSock), with its dependencies; the part Flint needs is small, the Go runtime now integrates overlapped handles itself, and every call is in `x/sys/windows`. **Why not `AF_UNIX`**, which Windows 10 1803+ has and Go supports: its peer identity is only a pid ioctl (`SIO_AF_UNIX_GETPEERPID`), and how the socket file's ACL governs `connect` is not documented well enough to rest a security boundary on; a named pipe's DACL is checked by the kernel at open.

#### The background host and the command-line socket on pipes

`hostmode` and `clisock` keep their APIs and their protocol; what is system-specific moves behind the file-per-system functions that already exist (`sys_unix.go` / `sys_other.go`, `peercred_*.go`, `peer_*.go`), with Windows files:

- **Addresses.** `Paths.Sock` stays the field callers use; on Windows it holds a pipe name instead of a path: `\\.\pipe\flint-<hash>-host` and `\\.\pipe\flint-<hash>-cli`, where `<hash>` is 16 hex digits of SHA-256 over the user's SID, a NUL and the run directory lower-cased (paths are case-insensitive on Windows, so two spellings of one `FLINT_CONFIG_DIR` meet one host; the SID keeps users apart in the machine-wide pipe namespace). A pure function `sockAddr(goos, dir, sid, name)` decides it, with table rows for all three systems. `runDir` gets a Windows case: always `<config dir>\run`, never the `/tmp` fallback (that exists for the Unix socket path length, which a pipe does not have).
- **Transport functions** replace the Unix types in the shared helpers: `hostmode.Listen(addr) (net.Listener, error)`, `hostmode.Dial(ctx, addr) (net.Conn, error)`, `hostmode.CheckPeer(c net.Conn) error` (the uid check on Unix, done inside `winpipe.Accept` on Windows, so a no-op there) and `hostmode.PeerPID(c net.Conn) (int, error)` (`clisock`'s `peer_*.go` move here: `SO_PEERCRED`, `LOCAL_PEERPID`, `winpipe.Conn.PeerPID`). `acceptLoop`, `clisock.Server.accept`, `dialSocket` and `clisock`'s client use them instead of `*net.UnixConn`, `*net.UnixListener` and `"unix"`. `peerCredSupported` becomes true on Windows (`peercred_windows.go`); the stage-(a) message stays for other systems.
- **The run directory and its files.** Unix checks mode bits (`0700`, `0600`, `&0o077`) that mean nothing on Windows (Go reports `0777` and `0666`). The checks become one function per system, `checkPrivate(path string, fi fs.FileInfo) error`: on Unix today's mode and owner checks, moved; on Windows the object's owner is the current user, its DACL is protected and allows no one but the user and SYSTEM (`GetNamedSecurityInfo`, `GetAce`), and it is not a reparse point. `prepareDir` on Windows creates the directory and applies that DACL (inheritable to files, `OICI`) with `SetNamedSecurityInfo` (as `os.Chmod(0700)` repairs it on Unix); a directory owned by someone else, or a junction, is refused. The token file is created with `O_EXCL` as before and inherits the directory's DACL; `readToken` calls `checkPrivate` instead of the mode test. This matters for a `FLINT_CONFIG_DIR` outside the profile: `%AppData%` is already private to the user, an arbitrary folder may not be.
- **The lock** (`acquireLock`, `sys_windows.go`): `CreateFile(path, GENERIC_READ|GENERIC_WRITE, FILE_SHARE_READ|FILE_SHARE_WRITE, nil, OPEN_ALWAYS, FILE_FLAG_OPEN_REPARSE_POINT)` (a planted link is opened as itself and refused), then `LockFileEx(LOCKFILE_EXCLUSIVE_LOCK | LOCKFILE_FAIL_IMMEDIATELY)`; `ERROR_LOCK_VIOLATION` is `ErrAlreadyRunning`. Windows releases the lock when the process dies, as `flock` does. `withUmask` stays a no-op there; `removeStaleSocket` is not needed (a pipe disappears with its last handle) and is a no-op for a pipe name.
- **Spawning the host** (`spawnThen`). `ExtraFiles` is not supported on Windows. The readiness pipe's write end is passed in `SysProcAttr.AdditionalInheritedHandles` (Go's `os/exec` makes the listed handles inheritable itself, so Flint calls no `SetHandleInformation`; `TestSpawnReadinessThroughInheritedHandle` proves it with the test binary as host); the flag carries its handle value (`--ready-fd=<handle>`; `parseHostArgs` accepts the number on both systems, and `os.NewFile` takes it on both). `detach` on Windows sets `DETACHED_PROCESS | CREATE_NEW_PROCESS_GROUP | CREATE_NO_WINDOW | CREATE_BREAKAWAY_FROM_JOB`, and retries without `CREATE_BREAKAWAY_FROM_JOB` when the window's job forbids breaking away (`ERROR_ACCESS_DENIED`): the host must outlive the window when it can. Standard handles are `NUL`, as on Unix.
- **The host's terminals** live in the host's process, each in its job; when the host exits, closing the jobs ends their trees, as a dying host's PTYs hang up their shells on Unix.

#### Classifying callers on Windows

`clisock.Classify` (who runs a command that acts) walks ancestors with `proctree.Parent` and reads command lines with `terminal.ProcessArgs`. Both get Windows versions; `Classify` itself is unchanged except for one rule:

- **`proctree.Parent` on Windows** (`parent_windows.go`): the parent pid from a `CreateToolhelp32Snapshot` entry; `UID` is `proctree.SameUser` (0) when the process's token user is ours and `proctree.OtherUser` (`MaxUint32`) otherwise or when it cannot be opened, and `clisock.ThisProcess` takes its `UID` from `proctree.CurrentUID()` (`os.Getuid` on Unix, `SameUser` on Windows) instead of `os.Getuid`, which is -1 on Windows. `SID` is 0 and `TTY` false: Windows has neither sessions of this kind nor controlling terminals. **Stale parents:** Windows does not re-parent orphans, so a parent pid may name a process that started later with a recycled number; when the parent's start time is after the child's (`GetProcessTimes`), `PPID` is reported as 0, the top of the tree (a pure function `parentOf(childStart, parentStart, ppid)`, table-tested).
- **What follows, with `Classify` as it is:** a command typed in a **Flint terminal tab** walks `flint.com` → the tab's shell → Flint (or → the background host by its recorded pid), and is the user's unless an agent CLI is on the way, exactly as on Unix. A command from **outside Flint** (Windows Terminal, a console, a scheduled task) ends at the top of the tree or at a parent that cannot be read, and is detached or unknown: it may run read-only commands, and is refused those that act. Under the host, `fromTerminal` on Unix also requires the caller's session leader to be the tab's shell; on Windows there are no sessions, so the rule there is the chain's last process being a child of the host (a tab's shell), which `fromTerminal` gets as a `Facts.NoSessions` flag set by `ThisProcess` on Windows (pure, tested on Linux).
- **The refusal says why on Windows:** "this command did not come from one of Flint's terminal tabs: on Windows Flint cannot tell a terminal outside Flint from a background process, so it changes nothing for it. Run it in a Flint terminal tab." (`cli.RefuseText` with a reason the classifier sets.) This is fail-closed and deliberate; recognising other terminals is [not in this stage](#not-yet-stage-b).
- The agent-state rule (an agent CLI that reports working or waiting in a tab) never fires on Windows in this stage, because Claude Code's hooks cannot reach the terminal there (`/dev/tty`); program names are the only signal, which is why the Windows naming rules above recognise npm's shims.

#### The `flint` command on Windows: `flint.com`

`flint.exe` is built with `-H windowsgui`, so it has no console: run from a terminal, its output goes nowhere and the shell does not wait for it. A second, small program is the command line:

- **`cmd/flint-console`** (package main, Windows and other systems alike so it vets everywhere): `clisock.Main()` for a command; anything else (`flint .`, `flint C:\src\app`) starts `flint.exe` from its own directory (`os.Executable`, an absolute path, never `PATH`) with the same arguments, detached (`proctree.Isolate` plus `DETACHED_PROCESS`), and exits 0, which is what `scripts/flint` does on macOS. It imports `internal/cli/clisock` and the packages it needs, not Wails.
- **`wails3 task package:windows`** also builds it as `build\bin\flint.com` (console subsystem; `.com` is just a name for a PE file, and `PATHEXT` lists `.COM` before `.EXE`, so `flint` in `cmd`, PowerShell or Git Bash runs it when `build\bin` is on `PATH`). The CI artifact contains both files. `flint.exe` keeps calling `clisock.Main()`, so `flint.exe workflow list | more` works too, with output only when redirected.
- Putting `build\bin` on `PATH` is the user's step in this preview (the installation guide says how); an installer is out of scope.

#### Settings and stored files

- **New settings:** `terminal.shell` (string, default "") and `terminal.shellArgs` (list of strings, default empty), on every system ([above](#shells-detection-the-setting-path-run-lines-and-quoting)); `site/reference/settings.md` and the settings reference data under `site/reference/_settings` document them.
- **Stored files on Windows:** the run directory `%AppData%\flint\run\` (with a protected DACL) holds `host.lock`, `host.token`, `cli.lock` and `cli.token`; the pipes `\\.\pipe\flint-<hash>-host` and `-cli` exist while the host or the window listens. Nothing new on macOS or Linux. `docs/ARCHITECTURE.md` ("Where Flint stores data") and `site/reference/files-and-data.md` list them.

#### UI

The only new UI is the two fields in Settings ▸ Terminal. Errors appear where they do today: a terminal that did not start in its tab, New Claude Terminal's refusal where the command was given. No Windows-only component; `lib/platform.ts` already gives Ctrl+Shift+C / V to a focused terminal where Ctrl is the modifier.

#### CI and the package list

- **Moved to `test`** in `.github/windows-packages.txt`, each with tests that run on `windows-latest`: `internal/conpty` and `internal/winpipe` (new), `internal/terminal`, `internal/shellenv`, `internal/agenthost`, `internal/agenthost/client`, `internal/agenthost/hostmode`, `internal/cli`, `internal/cli/clisock`, `cmd/flint-console` (new; no tests, built). In each moved package, a test that is about Unix (it runs `/bin/sh`, signals a group, asserts mode bits, opens `/dev/ptmx`) moves unchanged into a `_unix_test.go` file; helpers that spawn a shell take the shell from a small per-system helper (`/bin/sh -c` or `cmd.exe /d /c`) where the test is about Flint's logic rather than Unix. The rule from stage (a) stays: a package is tested as a whole on Windows or skipped as a whole with its stage and reason. If one of the six packages above that are the substance of this stage (`conpty`, `winpipe`, `terminal`, `shellenv`, `hostmode`, `clisock`) cannot pass on `windows-latest`, stage (b) is not done; for the other three, the implementation may leave them on `skip` with a precise reason.
- **Stay skipped:** `internal/runner` (now `- tests run sh programs; runs keep pipes on Windows`), the root package, `cmd/flint-host` (the headless host stays Linux-only), and everything of stages (c) and (d).
- **The Windows job** runs the longer list unchanged (`go test $(scripts/windows-packages.sh test)`); `windows-latest` (Windows Server 2022/2025) has ConPTY, `cmd.exe`, Windows PowerShell and PowerShell 7. The package step builds `flint.com` and uploads it with `flint.exe`. The cross-compile check on Linux also builds `./cmd/flint-console` for both architectures.

### Security

- **Fail closed, as in stage (a).** Nothing that is confined on macOS or Linux runs unconfined on Windows: terminals are not sandboxed on any system, and agents, workflows and extension programs stay refused by `CheckUnconfined`; the two new ways Flint would itself start an agent in a terminal (New Claude Terminal, restoring a terminal's agent) are refused by the same check. Sandbox settings still fail closed (`sandbox_other.go`).
- **A pipe only the user can open, checked twice.** The kernel enforces the protected DACL (user and SYSTEM) and the integrity label at open; Flint then checks the client's token user and integrity level from its pid before reading a byte, and refuses remote clients. The client checks the server's process user before sending the token, and opens with identification-only quality of service, so a squatting server can neither read a token from a check that failed nor impersonate the client. `FILE_FLAG_FIRST_PIPE_INSTANCE` and never letting the instance count drop to zero keep another process from owning or joining the name; a host or window that finds its name taken refuses to start (logged) rather than share it. The token (`hello`, the CLI request) is still required, from a file in a run directory with the same DACL, read only after `checkPrivate`.
- **Elevation.** The label at the server's own integrity level means a Flint run as administrator cannot be driven by a non-elevated process of the same user, and a normal Flint cannot be driven by a low-integrity one.
- **No user strings on command lines.** The terminal's shell and its arguments come from the user's settings (validated: absolute path or plain name, bounded single-line arguments) or detection by absolute system paths; `CreateProcess` gets the application name explicitly. `cmd.exe` and `taskkill.exe` are run from the system directory. Run lines are the user's run configurations and projects' scripts, as on Unix; the words Flint adds are quoted per shell, and a word `cmd.exe` cannot carry safely (`"`, `%`, `!`, line breaks) is refused, not escaped by guesswork.
- **The job object** ends a closed tab's whole tree, including processes started in the gap between `CreateProcess` and the first instruction (the shell starts suspended inside the job).
- **Environment.** Terminal variables from the UI or the wire are checked by `terminal.CheckEnvVar` as before; the environment block refuses NUL and merges names case-insensitively, so a `Path` cannot shadow `PATH` unnoticed. The registry `PATH` import reads only the two documented values, bounded, and only adds directories the user's own registry lists.
- **Caller classification on Windows is weaker, and fails closed.** Without sessions and controlling terminals, Flint accepts commands that act only from its own terminal tabs (a walk through a tab's shell to Flint or its host); everything else may only read. Parent pids are checked against start times so a recycled pid does not link a process to Flint. The limits that remain on Unix (a renamed agent, a recycled client pid) remain here, and the human-decision dialog stays what protects decisions.
- **Restricted Mode** is unchanged: terminals start only when the user opens one, and New Claude Terminal still needs a trusted folder (and is refused on Windows anyway).

### Tests

- **`internal/conpty`** (`windows`, on `windows-latest`), with a helper mode of the test binary (re-executed, chosen by an environment variable): **start and output** (`cmd.exe /d /c echo flint-ok` arrives on `Read`, then EOF, `Wait` returns 0); **exit code** (`cmd.exe /d /c exit 3` returns 3); **input** (the helper echoes a line written to the console); **resize** (the helper prints its console size from `GetConsoleScreenBufferInfo` on `CONOUT$`, the test resizes to 100×30, writes a line, and the helper prints `100x30`); **hang-up** (the helper installs a console control handler that writes a marker file on `CTRL_CLOSE_EVENT`; after `HangUp` the marker exists and the process has ended); **stop the tree** (the helper starts a grandchild and blocks; `Kill` ends both, checked with `OpenProcess`/`GetExitCodeProcess` as in `proctree`'s Windows test); **close kills leftovers** (a grandchild left after the shell exited is gone after `Close`); **environment block** (pure: case-insensitive merge, order, NUL refused).
- **`internal/terminal`:** on Windows, `Manager.Start` with `cmd.exe`, `Write("echo hi\r")`, output and the `Exited` event; `Close` ends a tab whose shell ignores the close (the helper) after the grace and not before, the Windows twin of `TestCloseKillsAShellThatIgnoresHangUp`; a running helper child shows as the tab's `Title` command. Everywhere: `foregroundOf` table; `programName` tables for Unix and Windows names (`claude.exe`, `CLAUDE.CMD`, `cmd.exe /d /s /c "C:\…\claude.cmd" --resume`, `node.exe C:\…\node_modules\@anthropic-ai\claude-code\cli.js`, `@openai\codex\bin\codex.js`, and Unix's existing rows unchanged). The existing Unix tests, moved to `_unix_test.go`, prove macOS and Linux unchanged through the `console` refactor.
- **`internal/winpipe`** (`windows`): **round trip** (Listen, Dial, a JSON line each way, deadlines, `Close` ends a pending read, EOF after the peer closes); **one owner** (a second `Listen` on the same name fails); **the descriptor** (read back with `GetSecurityInfo`: owner is us, DACL protected with exactly two allow entries, user and SYSTEM, label at our level); **another SID is refused by the kernel**: a test thread impersonates the anonymous token (`ImpersonateAnonymousToken`, loaded from `advapi32` in the test) and its open fails with access denied; **a lower integrity is refused**: the helper started with a duplicate of our token lowered to low integrity (`CreateProcessAsUser` with a restricted copy of one's own token needs no privilege) cannot write to the pipe; **`checkPeer` table** (other SID, lower level, equal, higher) on Linux and Windows alike as a pure function over SID strings and levels; **many clients** (17 dials against a 16-connection server: the accept loop never leaves the name without an instance).
- **`internal/agenthost/hostmode`** and **`internal/cli/clisock`:** `sockAddr` and `runDir` tables with `windows` rows (case folding, SID in the hash, no `/tmp` fallback); on Windows, a host run (`run` with a test config) and a client `Dial` with `hello` over the pipe; `clisock.Start` and `RunIn` round trip; `checkPrivate` refuses a directory with an extra allow entry (`Everyone`) and one owned by another SID where the runner allows setting it (administrators may), else that case is a pure table on the parsed descriptor; the lock refuses a second holder; spawn readiness through an inherited handle (the test binary as host). The Unix tests stay as they are.
- **`internal/shellenv`:** `defaultShell` table for `windows` (pwsh on `PATH`; pwsh only in Program Files; only Windows PowerShell; none, so `cmd.exe`; `SHELL` set and ignored) and the existing `darwin`/`linux` rows; `TerminalShell` (the setting wins, default arguments by kind, explicit arguments kept); `shellKind` table; `Quote` tables for POSIX, PowerShell (typographic quotes) and cmd (plain, spaces, `&`, refused `"`/`%`/`!`/newline); `mergePaths` with `;` and case-insensitive keys; `LineCommand` for each system (the exact `cmd.exe /d /s /c "…"` line); on Windows, the registry read returns a `PATH` that contains the system directory.
- **`internal/settings`:** `terminal.shell` and `terminal.shellArgs` validation table; an old `terminal` object reads the same (`Font` inlined).
- **`proctree`:** `parentOf` start-time table; on Windows, `Parent` of a started child is this process and its `UID` is `SameUser`.
- **`clisock.Classify`** (fake tree, Linux): Windows-shaped trees: a command under a tab's shell under Flint is the user's; under the host's child with `NoSessions` is the user's; a walk to the top without Flint is detached with the Windows reason; `cmd.exe /c claude.cmd` and `node …\claude-code\cli.js` ancestors are agents.
- **Package main (Linux):** with `checkUnconfined` failing, `ClaudeCommand` returns the error and writes no hooks file, and `Resume` returns the zero value; `runconfig` builds `CmdLine` only for Windows shell lines and the runner sets it (Windows file covered by vet).
- **macOS and Linux unchanged:** the full existing suites, with `-race`, on the macOS and Linux jobs; the new settings default to the old behaviour, and a test asserts that an empty `terminal.shell` gives `$SHELL -l` on Unix.
- **Not tested in CI:** the app's window with a terminal and the `flint.com` launcher in a real terminal. The pull request lists a manual smoke test on Windows 11 with its result: open a terminal (pwsh), run `vim` or `less`, resize, Ctrl+C a running command, close the tab with a running `ping -t` and see it end, set `terminal.shell` to Git Bash, turn on background terminals and reopen the window, `flint workflow list` and an acting command in a tab, the same acting command from Windows Terminal refused, New Claude Terminal refused.

### Documentation

- **`docs/design/windows.md`:** this section; the implementation sets its Status to implemented, updates the stage table and the stage-(a) "Not yet" items it closes.
- **`site/installation.md`, "Windows (preview)":** terminals work (Windows 10 1809+), the shell default and `terminal.shell`, background terminals, the `flint` command (`flint.com`, putting `build\bin` on `PATH`, acting commands only from Flint's terminal tabs); still missing: agents, workflows, extension programs, New Claude Terminal, terminals for run configurations, a tab's folder following `cd`, Move to Trash, Reveal, file watching.
- **`docs/FEATURES.md`:** the Windows entry (terminals, background terminals, the command line, what is still refused); the terminal entry (the shell setting, Windows behaviour); the settings list.
- **`site/why-flint.md`** and **`site/reference/faq.md`:** Windows is a preview you build from source: the editor, Git, run and debug and terminals work; agents and workflows do not run there yet.
- **`site/reference/cli.md`:** Installing (Windows: `flint.com`), the transport paragraph (a named pipe on Windows, its DACL), and the Windows rule for commands that act.
- **`site/reference/settings.md`** (and `_settings` data): `terminal.shell`, `terminal.shellArgs`. **`site/reference/files-and-data.md`**, **`site/reference/privacy-and-security.md`:** the run directory and pipes on Windows.
- **`docs/ARCHITECTURE.md`:** Platforms (a Terminals row: PTY / ConPTY with a job object; the shell default and `PATH` import per system; `internal/conpty` and `internal/winpipe` named next to `proctree` and `osfile`), "Background session host socket" and "Command-line socket" (the Windows transport and caller rule), "Where Flint stores data", and the Windows stage summary.
- **`docs/DEVELOPMENT.md`:** testing terminals and pipes on Windows (the helper-mode pattern), the per-system shell helper for tests.

### Not yet (stage b)

Deliberately left out, so that this stage is finished, tested and documented:

- **Agents, workflows, extension programs, New Claude Terminal and reopening a terminal's agent** on Windows: stage (c), behind the warning, and stage (d), sandboxed.
- **Debugging JavaScript tests whose run goes through a project script** on Windows: such a run is a `cmd.exe /d /s /c "…"` command line (`runconfig.Command.CmdLine`) that js-debug cannot pass (it re-quotes the program and arguments for Node), so the debugger refuses with "their run goes through cmd.exe…" (`jsDebugStepError`, `debug_adapters.go`). Tests run directly under `node` still debug; running them (not debugging) works either way.
- **Agent state in Windows terminal tabs** (the working/waiting badge): Claude Code's hooks write to `/dev/tty`; a Windows hook (writing to `CONOUT$`) comes with stage (c).
- **Quoting for the terminal's shell** in `agent.InteractiveCommand` (stage c), "Copy as curl" and the frontend's command descriptions: they stay POSIX text.
- **Run configurations in a terminal** on Windows: `internal/runner` keeps pipes; moving it onto `internal/conpty` is a small follow-up now that the package exists.
- **A tab's folder following `cd`** on Windows: through shell integration sequences (OSC 7, OSC 9;9) rather than reading another process's memory.
- **Commands that act from terminals outside Flint** on Windows (Windows Terminal, consoles, `ssh` into Windows): refused until there is a sound way to tell a terminal from a background process there.
- **A better foreground guess** than the shell's newest child (PowerShell background jobs show as running commands).
- **Re-reading the registry `PATH` for each new terminal**, as Windows Terminal does; this stage reads it once at startup.
- **Git Bash, WSL and Cygwin detection**: they are one setting away (`terminal.shell`), not detected. **A setting for the run-line shell** on Windows (`cmd.exe` is fixed, as npm's default).
- **A newer ConPTY** shipped with Flint (`conpty.dll` and `OpenConsole.exe` from the Windows Terminal project): the system's is used.
- ~~**Console windows of children started with plain `exec.Command`**~~: done with `proctree.NoWindow`, see [After stage (c)](#after-stage-c-the-small-gaps).
- **An installer that puts `flint.com` on `PATH`**, a signed build, and release artifacts: as in stage (a).
- **Windows remote machines, the headless build and `flint-host` on Windows**: as in stage (a).

### Implementation notes (stage b)

Where the code differs from the design above, or decided what it left open (the code wins; this list is why):

- **Names.** The transport functions are `hostmode.Listen(addr)`, `hostmode.DialAddr(ctx, addr)` (`Dial(ctx, configDir, cfg)` already exists), `hostmode.CheckPeer`, `hostmode.PeerPID` and `hostmode.RemoveSocket`; `SockAddr(dir, "host"|"cli")` is the address. `acceptLoop` takes no uid: it calls `checkPeer`. `terminal.ProgramNameOn(goos, args)` lets the classifier name programs by Windows rules in tests on any system, and `clisock.Facts.Windows` carries the one flag (instead of `NoSessions`) for both the naming and the session rule.
- **Windows' ancestors that have ended.** Windows does not re-parent orphans, so the walk may meet a parent pid with no process. On Windows `Classify` treats that as the top of the tree (detached with the Windows reason), not as unknown; the result for an acting command is the same refusal, with a sentence that says what to do.
- **The run directory's owner.** What an elevated process creates is owned by the Administrators group, not by the user, so `checkDescriptor` accepts the user, `BUILTIN\Administrators` and SYSTEM as owner of the run directory and its files, and still requires every access entry to be an allow entry for the user or SYSTEM (the directory's list protected).
- **Readiness and `CREATE_NO_WINDOW`.** `--ready-fd` accepts handle values up to 2^24. `DETACHED_PROCESS` and `CREATE_NO_WINDOW` together mean the first (the second is ignored), which is harmless: the host is a GUI program.
- **Settings.** `settings.Terminal` is `TerminalSettings` with `Font` inlined, `ShellArgs` is `[]string{}` by default (so the JSON stays `[]`), the frontend has the same shape (`lib/terminalShell.ts` for the checks) and the settings page has the two fields.
- **Tests that could not be run here.** `internal/conpty`, `internal/winpipe` and the Windows files of `terminal`, `hostmode` and `proctree` were cross-compiled and vetted for amd64 and arm64 and their logic tested through the pure functions on Linux; the tests that run on `windows-latest` are the ones listed under Tests. `internal/agenthost/client` and `internal/cli` stay `skip` (their tests run `sh` scripts in terminals and assert Unix paths), `internal/runner` and `cmd/flint-host` stay `skip` as planned; every other package of the design's list is `test`.

## Stage (c): agents, workflows and extension programs without a sandbox

Status: implemented. Stages (a) and (b) refuse every agent, workflow and extension program on Windows at one function, `sandbox.CheckUnconfined`, because Flint has no Windows sandbox. This stage lets them run **unconfined**, but only where the user said so for that kind of process, explicitly, in Settings, confirmed in a native dialog, with a plain account of what is not protected. Nothing changes on macOS and Linux. A real Windows sandbox stays stage (d); this stage leaves it a seam and no caller to touch.

It also fixes what an agent on Windows needs that stages (a) and (b) did not: finding Claude Code and Codex through `PATHEXT` and npm's `.cmd` shims without letting `cmd.exe` reinterpret their arguments, environment names compared case-insensitively, Windows path comparisons for trust and containment (including a real bug: several "is this path inside that folder" checks treat `..\x` as inside on Windows), Windows-safe worktree folders, and a shorter terminal close.

### What the user sees

- **Settings ▸ Windows** (a page shown only on Windows) has one group, "Run without a sandbox", with three switches, all **off** by default:
  - **Agents** (`windows.allowUnconfined.agents`): agent chats, agent tasks, Delegate, reviewers and defined agents, custom ACP agents, headless agents (commit messages, inline edits, PR review) and the agent and review steps of workflows.
  - **Workflow script steps** (`windows.allowUnconfined.scriptSteps`): script steps that macOS and Linux run in the sandbox (`workflows.sandbox` on, the default).
  - **Extension programs** (`windows.allowUnconfined.extensions`): the processes of extensions that have a program (themes, grammars, snippets and other declarative extensions load either way).
  Under each switch, in plain words, what is not protected. For agents: "Flint has no sandbox on Windows. An agent you start runs with all your rights: it can read and change any file you can (your other projects, your SSH keys and browser profiles), run any program, and reach any address on the network. Settings that ask for a sandbox (Agent tasks ▸ Sandbox, Confine chats in workspace folders, Only listed hosts) are not enforced on this computer. An agent can also change Flint's settings and turn on the other switches here (script steps, extension programs) without asking you." Script steps and extension programs get the same sentences for what they are ("a script step runs a run configuration on code an agent wrote, with all your rights"; "an extension's program runs with all your rights, whatever sandbox its manifest asks for"), each ending with what it can change: "A step can also change Flint's settings and turn on the other switches here (agents, extension programs) without asking you" and "An extension's program can also change Flint's settings and turn on the other switches here (agents, script steps) without asking you". The page's introduction says the same for all three. Below the switches, each confinement setting the user has on that a switch overrides is listed by name ("`agentTasks.sandbox` is “on”: not enforced on Windows").
- **Turning a switch on** opens a native dialog (which the web view cannot answer) with the same text and the buttons **Run without a sandbox** / Cancel. Only the answer turns it on. It is asked each time the switch goes from off to on, never on every start. A switch turned on by editing `settings.json` (by hand, or by anything else that can write the file) does nothing until it is confirmed: Settings shows it as "On in settings.json, not confirmed" with a **Confirm…** button that opens the same dialog. Turning it off, in Settings or in the file, takes effect at once and forgets the confirmation.
- **Until a switch is on (and confirmed)**, the feature says why and how, where the start failed (the chat's start error, the workflow run's start error, the extension's card, the commit-message button's error, `flint workflow run`'s output):
  - "Agents do not run on Windows unless you allow it: Flint has no sandbox for Windows, so an agent would run with all your rights. To run agents anyway, turn on Settings ▸ Windows ▸ Run without a sandbox ▸ Agents."
  - "This workflow has script steps, which Flint runs in a sandbox, and Flint has no sandbox for Windows. To run them anyway, turn on Settings ▸ Windows ▸ Run without a sandbox ▸ Workflow script steps (or switch the sandbox off in Settings ▸ Workflows)."
  - "Extension programs do not run on Windows unless you allow it: … turn on Settings ▸ Windows ▸ Run without a sandbox ▸ Extension programs."
- **Once a switch is on**, the warning stays where the process is: a chat's header shows **Not sandboxed (Windows)** where a confined chat shows its sandbox, with the overridden settings in its details; a workflow step's log starts with "Not sandboxed: Flint has no sandbox for Windows, and you allowed script steps to run without one (Settings ▸ Windows)"; an extension's card says "Not sandboxed: Flint has no sandbox for Windows; you allowed extension programs to run without one". Settings ▸ Agents ▸ Agent tasks and Settings ▸ Workflows say "No sandbox on Windows" next to their sandbox settings, as they already say "not available" on a Linux without Landlock.
- **Script steps without the sandbox still need the per-checkout OK.** Workflows already ask once per checkout, in a native dialog, before script steps run without a sandbox (`workflows.sandbox` off, [unsandboxed.go](../../internal/features/workflows/unsandboxed.go)). On Windows with the switch on, script steps are exactly that case, so the same question is asked, showing the commands, and schedules and agents' `start_workflow` are refused until the user answered it once.
- **Agent engines.** Claude Code (the native `claude.exe` in `%USERPROFILE%\.local\bin`, or npm's `claude.cmd`), Codex (npm's `codex.cmd`) and custom ACP agents are found on `PATH` with `PATHEXT`, or at their configured path, and start with their arguments intact. A `.cmd` or `.bat` that is not npm's shim runs through `cmd.exe` only when every argument can be carried safely; otherwise the start fails with "… cannot be passed to <path> through cmd.exe: set the agent's path to its .exe (Settings ▸ Agents)". Agents use their own configuration and login as when the user runs them in a terminal (`%USERPROFILE%\.claude`, `CLAUDE_CONFIG_DIR`, `%USERPROFILE%\.codex`, `CODEX_HOME`).
- **Agent tasks** work: each task's worktree is created as on the other systems (`<repo>.worktrees\<branch>` or under `agentTasks.worktreeDir`), and its agent runs unconfined there.
- **Still refused on Windows:** Flint typing an agent into a terminal tab: **New Claude Terminal**, **reopening the agent a terminal ran**, and **resolving a merge conflict in a terminal** ("Flint does not type agent commands into Windows terminals yet: start the agent in a chat, or type the command yourself"). Agent chats cover the same work; typing into PowerShell or `cmd.exe` safely is its own piece of work ([Not yet](#not-yet-stage-c)).
- **Closing a terminal tab** on Windows waits at most **1 second** for the tab's programs before ending them, instead of 5 ([below](#terminal-close-on-windows)).

### How it is built

#### The switches: a setting, a confirmation and one decision

**The setting.** A new top-level object in `settings.json`, read and validated on every system (one file can be shared between machines) and honoured only on Windows:

```json
"windows": { "allowUnconfined": { "agents": false, "scriptSteps": false, "extensions": false } }
```

`settings.Windows{AllowUnconfined struct{Agents, ScriptSteps, Extensions bool}}` in `internal/settings/windows.go`. Missing keys are false. An unknown key inside `allowUnconfined` (a newer Flint's kind) is a settings problem and reads as false; a non-boolean value is a problem and reads as false. The default object is all false, so an empty configuration refuses.

**The confirmation** is not in `settings.json`, which the web view saves (it renders untrusted content: the reason `confirmAgentCommand` exists) and which other programs can edit. It is a small file only Go writes, `<config dir>/unconfined.json` (`0600`, written atomically like other config files):

```json
{ "confirmed": ["agents"] }
```

A new package, `internal/unconfined`, owns both halves and the decision; it imports `settings` and `sandbox` (for the kinds), nothing of the app:

```go
// Allowed reports which kinds may run unconfined: the setting is on and
// its confirmation is recorded. A missing or unreadable file confirms nothing.
func Load(configDir string, s settings.Settings) Allowed
func (a Allowed) Has(k sandbox.Kind) bool

// Confirm records k after the user said yes in the native dialog;
// Revoke forgets it. Only the app calls them.
func Confirm(configDir string, k sandbox.Kind) error
func Revoke(configDir string, k sandbox.Kind) error
```

What a switch overrides is listed by `overridden(kind, s settings.Settings) []string` in package main, which can read the feature modules' sections (`workflows`, `extensions`) without `internal/unconfined` importing them: the confinement settings of that kind that are on and not enforced while it runs unconfined, as the user reads them ("`agentTasks.sandbox` is “on”"). Settings, the dialog and the chat show it.

- **The app** loads `Allowed` at startup and on every settings apply (save or reload) and hands it to the sandbox package (below). On an apply where a kind's setting is false, it calls `Revoke` for it, so turning a switch off in the file also forgets the confirmation.
- **One binding sets a switch:** `SettingsAPI.AllowUnconfined(kind string, on bool) error`. With `on`, it asks the native question (`a.askUser`, one dialog at a time), and only on yes saves the setting through `updateSettings` and calls `Confirm`; with `!on` it saves false and calls `Revoke`. It refuses an unknown kind, and in the server build, whose `askNative` answers yes by itself, it refuses to turn a switch on ("only in the desktop app"). `SettingsAPI.UnconfinedView()` returns, per kind, the setting, whether it is confirmed, whether it applies here (Windows), and `overridden`, for the page.
- **The background host** runs agent sessions in its own process (`hostmode`, `as.NewManager`). It computes `unconfined.Load(configDir, settings.json)` itself at start and in `OnSettingsChanged`, as it does for the terminal shell (`hostShell`); it never writes the file and never asks.
- **No other way in.** No CLI command, MCP tool, agent definition, workflow file, project file (`.flint/…`) or extension contribution reads or writes these keys. Turning a switch on is a human decision, like trusting a folder ([PRINCIPLES.md](../PRINCIPLES.md), "A human decision is never taken by an agent"); the command line deliberately has no equivalent.

#### `sandbox.Kind`, `sandbox.Unconfined` and the policy

The stage-(a) seam becomes per kind. In `internal/extensions/sandbox` (which still imports no Flint package):

```go
type Kind string

const (
	KindAgents      Kind = "agents"
	KindScriptSteps Kind = "scriptSteps"
	KindExtensions  Kind = "extensions"
)

// SetUnconfinedPolicy installs what the user allowed (unconfined.Allowed.Has).
// Until it is called, nothing is allowed.
func SetUnconfinedPolicy(allowed func(Kind) bool)

// Unconfined says how a process of kind k runs on this system where macOS
// and Linux would confine it (or refuse it):
//   - macOS, Linux: (false, nil): as before; the settings decide confinement.
//   - Windows: (true, nil) when the user allowed k; else (false, *NotAllowedError).
func Unconfined(k Kind) (bool, error)

// CheckUnconfined(k) is Unconfined's error: nil on macOS and Linux.
func CheckUnconfined(k Kind) error

// NotAllowedError is the refusal; its message names Windows and the switch.
type NotAllowedError struct{ Kind Kind }
```

`unconfined_other.go` (`!windows`) returns `(false, nil)` and never consults the policy, so no setting can change macOS or Linux. `unconfined_windows.go` reads the policy under a lock (a nil policy refuses). `ErrNoWindowsSandbox` is replaced by `NotAllowedError` (`errors.Is` against a sentinel per kind stays possible for callers' tests). In stage (d), `unconfined_windows.go` returns `(false, nil)` when `Probe()` reports a working Windows sandbox, so confinement takes over again without touching a caller.

#### Precedence

One rule, the same for the three kinds: **on Windows, a kind's switch is the only thing that lets that kind run where another system would confine it, and while it is on, the confinement settings of that kind are not enforced on this computer** (they are listed by `overridden` in the dialog, Settings and the warning). Off, the default, every such start is refused with the how-to: fail closed.

Why the switch wins over an explicit "on", rather than "on" refusing as it does on a Linux without Landlock: on Windows nothing can be confined, so a refusal-until-off rule would make a user switch the shared settings off to work at all, and `settings.json` is often the same file on their macOS or Linux machines, where "off" would then weaken a real sandbox. The Windows switch is machine-specific (it needs a confirmation recorded on this machine) and is the user's answer to "and where there is none"; the system-agnostic settings keep their meaning where a sandbox exists.

| Process on Windows | Switch | Settings | Result |
|---|---|---|---|
| Any agent (chat, task, Delegate, reviewer, defined or ACP agent, headless, workflow agent or review step) | off | any | Refused before a process exists, with the how-to |
| Agent | on | `agentTasks.sandbox` off, auto or unset; `sandboxWorkspaceChats` off | Runs unconfined; chat marked **Not sandboxed (Windows)** |
| Agent | on | `agentTasks.sandbox` "on" (or unknown), `sandboxWorkspaceChats` "on", `sandboxNetwork` "allowlist" | Runs unconfined; marked, and the overridden settings are named in the chat's details |
| Workflow script step | (not needed) | `workflows.sandbox` "off" | As on every system: unconfined after the per-checkout OK |
| Workflow script step | off | `workflows.sandbox` "on", unset or unknown | The run is refused at start, as a whole, with the how-to (only workflows that have a script step) |
| Workflow script step | on | `workflows.sandbox` "on", unset or unknown | Runs unconfined after the per-checkout OK; the step's log says so; sandbox network, sockets, terminals and writable folders are not enforced |
| Extension program | off | any | Not started; the card says why and how; declarative contributions load |
| Extension program | on | any manifest `run.sandbox`; `extensions.requireSandbox` on or off | Started unconfined; the card says so and names `requireSandbox` when it is on |

A workflow with agent steps needs the agents switch, and one with script steps (and the sandbox on) the script-steps switch too; `checkRun` checks both before a run exists, so a run never fails halfway for this reason. An agent step's chat is an agent like any other.

#### Callers

`CheckUnconfined()` gains its kind at each existing call site; no new call site except the script-step path:

- **Agents** (`KindAgents`): `agentsession.Manager.open`, `acp.Client` start, `agent.Headless`, and the workflow engine's `checkRun` when the workflow has an agent or review step (every workflow has at least its first agent, `firstAgent`).
- **Agent confinement on Windows.** `sandboxMode(value, installDefault, goos, s)` (the one reader of `agentTasks.sandbox`) gets a first case: on `windows` it returns `(false, "Flint has no sandbox for Windows")` for every value, so `tasksConfined` is false there, no worktree is marked sandboxed, `sandboxedWorktree` and `runTrusted` behave as with the sandbox off, and Settings ▸ Agent tasks shows the reason. The readers of `sandboxWorkspaceChats` (`agentSandbox`, `inConfinedWorkspace`, `plantedRepository`) go through one method, `a.workspaceChatsConfined()`, which is false on Windows for the same reason. `agentSandbox` then returns no sandbox, and `confined` records `SessionInfo.Unconfined` (a new string field: "Windows: no sandbox", with `overridden` in `UnconfinedNotes []string`) for every chat that `sandbox.Unconfined(KindAgents)` reported as unconfined. On macOS and Linux that field is never set.
- **Script steps** (`KindScriptSteps`): `feature.SandboxSupport` (what `Host.ScriptSandbox()` returns) gains `Unconfined bool` and `UnconfinedRefusal string`, filled from `sandbox.Unconfined(KindScriptSteps)`. In `internal/features/workflows`, `sandboxState()` returns a new state, `SandboxUnconfined`, when the setting is on, the sandbox is unavailable and `Unconfined` is true. `scriptOptions` gives no sandbox for it, `unsandboxedScripts` counts it like `SandboxOff` (so the per-checkout OK applies), `checkRun` refuses a workflow with a script step when the state is `SandboxUnavailable` and `UnconfinedRefusal` is set, and the step log gets its first line. The feature does not branch on the system: on macOS and Linux `Unconfined` is always false and `UnconfinedRefusal` empty, so `SandboxUnavailable` keeps failing the step closed as today. In the app, `featureHost.RunConfiguration` calls `sandbox.Unconfined(KindScriptSteps)` again before `stepSandbox` (a setting may have changed since the run started): a refusal fails the step, `true` runs it without a sandbox.
- **Extensions** (`KindExtensions`): the extension host's `ext.start`. With the switch on, `describeSandbox` reports `SandboxUnavailable` with the Windows summary above, and the `requireSandbox` refusal is skipped only when `sandbox.Unconfined(KindExtensions)` returned true (never on macOS or Linux).
- **Typed agents** (New Claude Terminal, `TerminalAPI.Resume`, `agent.InteractiveCommand`): they keep `CheckUnconfined(KindAgents)` and also call `shellenv.CheckTypedAgent()`, a new function that is nil on macOS and Linux and on Windows returns the refusal above (`typed_windows.go` / `typed_other.go`). So these stay refused on Windows even with the agents switch on, and are lifted in a later version by replacing that one file.

#### Agent engines on Windows: `internal/execpath`

Three packages find and start agent CLIs today, each with its own `PATH` walk and `isExecutable` (`claude.resolveBinary`, `codex`'s and `acp`'s `resolve` and `lookPath`), and `agent.Available` and `agent.Headless` call `exec.LookPath` and `exec.Command` directly. On Windows that fails twice: Go reports no execute bits on Windows, so `isExecutable` is always false and no agent is found; and when a `.cmd` is found, `CreateProcess` runs it through `cmd.exe` with a command line quoted by the C runtime's rules, which `cmd.exe` does not follow, so a prompt or JSON argument with `"`, `&` or `%` would be reinterpreted ("BatBadBut"). Flint puts prompts (`claude -p <prompt>`), system-prompt text and inline JSON (`--mcp-config`) on the command line, so this is not theoretical.

A new portable package replaces the copies:

```go
package execpath

// Find returns the absolute path of program name: a name with a separator is
// checked as it is; a bare name is searched in PATH's absolute directories,
// then in fallback (absolute directories the caller adds). On Windows a name
// without an extension tries PATHEXT's extensions in order (".COM;.EXE;.BAT;.CMD"
// when PATHEXT is empty), and a file is a program by its extension: .exe, .com,
// .cmd or .bat (never .ps1, .js or others). Elsewhere: a regular file with an
// execute bit, as today.
func Find(name string, fallback []string) (string, error)

// Launch is how to start a program so that it receives args unchanged.
type Launch struct {
	Path    string   // what CreateProcess / execve runs
	Args    []string // argv after Path
	CmdLine string   // Windows only: the exact command line (cmd.exe)
}

// Resolve says how to run path with args:
//   - a native program (any file on Unix; .exe or .com on Windows): as it is;
//   - on Windows, an npm shim (.cmd written by npm's cmd-shim): node and the
//     shim's script, without cmd.exe;
//   - any other .cmd or .bat: <system dir>\cmd.exe with the exact command line
//     cmd.exe /d /s /c ""<path>" <args>", each argument quoted by
//     shellenv.Quote(KindCmd, …) — an argument cmd.exe cannot carry (", %, !,
//     CR, LF, NUL) is an error that names the program.
// A command line longer than Windows allows (32,767 UTF-16 units; 8,191 through
// cmd.exe) is an error, never cut.
func Resolve(path string, args []string) (Launch, error)

// Command is exec.CommandContext for l, with SysProcAttr.CmdLine set on Windows.
func (l Launch) Command(ctx context.Context) *exec.Cmd

// SameEnvKey compares environment names: case-insensitively on Windows.
func SameEnvKey(a, b string) bool
```

- **npm shims.** npm (and `npm install -g @anthropic-ai/claude-code`, `@openai/codex`) writes `claude.cmd` with a fixed template whose last line runs `"%_prog%"  "%dp0%\node_modules\<package>\<script>" %*` (older versions: `"%~dp0\node.exe"  "%~dp0\node_modules\…" %*`). `Resolve` reads the file (at most 8 KiB, `osfile.OpenRegular`), matches that line with a strict pattern for both forms, and accepts the script only when its path is relative, clean, without `..`, `%` or `:`, starts with `node_modules\`, and names a regular file under the shim's folder (`osfile.OpenRegular`; a link or junction, as `npm link` makes, is not accepted). The interpreter is `<shim folder>\node.exe` when that is a regular file (what the template checks first), else `Find("node")`, which must be a `.exe`. The result runs `node.exe <script> <args>` with Go's quoting, which Node parses exactly. Any other `.cmd` (pnpm's, Yarn's, Bun's, a user's own) takes the `cmd.exe` path with its refusals. The parse is a pure function over the file's text with a table test.
- **Native programs** on Windows (`claude.exe` is a compiled binary, `codex.exe` a Rust one, `node.exe`) parse their command line with the Microsoft C runtime's rules, which Go's `syscall.EscapeArg` follows, so their arguments arrive intact without any new quoting.
- **Fallback directories**, decided by a pure function with the system as parameter: on macOS and Linux today's (`~/.local/bin`, `~/.claude/local`, `/opt/homebrew/bin`, `/usr/local/bin` for Claude Code); on Windows `%USERPROFILE%\.local\bin` (Claude Code's native installer) and `%APPDATA%\npm` (npm's default global prefix) for Claude Code and Codex. ACP agents: `PATH` only, as today.
- **Callers.** `claude.resolveBinary` and `claude.spawn`, `codex`'s `resolve` and `process.go`, `acp`'s `resolve` and `client.go`, `agent.Available`, `agent.Headless` call `Find` and `Resolve`. The configured path (`agents.claude.path`, a custom agent's `command`) goes through the same `Resolve`. On macOS and Linux `Resolve` returns `Launch{Path: path, Args: args}`, so their behaviour is unchanged.
- **Environments.** The drivers' `buildEnv` drop inherited variables (an enclosing Claude Code session's, an inherited MCP token) by name; on Windows names are case-insensitive, so they compare with `SameEnvKey`, and an inherited `flint_mcp_token` cannot survive next to Flint's. The extension host's `envKeep` (what an extension process inherits) gets a Windows list in a pure function, `envKeep(goos)`: `Path`, `PATHEXT`, `SystemRoot`, `windir`, `SystemDrive`, `ComSpec`, `USERPROFILE`, `APPDATA`, `LOCALAPPDATA`, `ProgramData`, `ProgramFiles`, `ProgramFiles(x86)`, `TEMP`, `TMP`, `USERNAME`, `PROCESSOR_ARCHITECTURE`, `NUMBER_OF_PROCESSORS`, `OS`, the proxy variables and `TZ`, `LANG`; without `SystemRoot` many Windows programs (Go's and Node's networking among them) fail.
- **Process trees.** The private `process_unix.go` / `process_other.go` pairs of `internal/acp`, `internal/agentsession/claude` and `internal/agentsession/codex` (and `internal/remote`'s, for consistency) move onto `internal/proctree` (`Isolate`, `Terminate`, `Kill`), as stage (a) planned: on Windows that runs `taskkill.exe` by absolute path instead of whatever `taskkill` `PATH` finds, and starts agent CLIs with `CREATE_NO_WINDOW`, so no console window flashes. On macOS and Linux `proctree`'s Unix file is the same process-group code, and those packages' tests cover the move.
- **Configuration and login.** Unconfined agents read and refresh their own configuration and login files as when the user runs them in a terminal; Flint makes no private copy (that is the sandbox's machinery, `as.EngineHome`, used only for confined chats, so not on Windows until stage d). What Flint computes from these paths is made correct for Windows: `claude.SandboxHome` and `codex`'s equivalent build `%USERPROFILE%\.claude`, `.claude.json` and `%USERPROFILE%\.codex` with `filepath`, and accept `CLAUDE_CONFIG_DIR` / `CODEX_HOME` only when absolute with a drive or UNC prefix (a rooted `\Users\me\.claude` is not, and the default is used, as for a relative value today); `engineRoots` compares with `pathcmp`. Table tests with Windows rows; the private-folder and login-link code itself waits for stage (d).

#### Paths: `internal/pathcmp`, and the `..\` bug

Stage (a) noted that trust and containment compare paths case-sensitively. On Windows `C:\Src\App` and `c:\src\app` are one folder, `\` and `/` are both separators, and `filepath.Rel` returns `..\x`, not `../x`. A small pure package decides these comparisons:

```go
package pathcmp

// Same reports whether a and b are the same absolute path, lexically after
// cleaning. Within reports whether p is root or inside it. Escapes reports
// whether rel (from filepath.Rel) leaves its base: "..", "..<sep>…", or absolute.
func Same(a, b string) bool
func Within(root, p string) bool
func Escapes(rel string) bool
```

- **On Windows:** `/` reads as `\`; `\\?\C:\…` reads as `C:\…` and `\\?\UNC\server\share\…` as `\\server\share\…`; any other device path (`\\.\…`, `\\?\Volume…`) and any relative or drive-relative path (`C:foo`, `\foo`) is within nothing and the same as nothing but itself; the volume (`C:` or `\\server\share`) and every component compare with `strings.EqualFold`; `.` and `..` are cleaned lexically and never climb above the volume. **On macOS and Linux:** bytes compare, after `filepath.Clean`, exactly as today (case-insensitive macOS volumes are not this stage's business, and changing them would change behaviour there).
- **The functions are for allow checks** ("is this inside a trusted folder", "is this a task's worktree"): a path spelled in a way the lexical rules do not fold (an 8.3 short name `PROGRA~1`, trailing dots or spaces that Windows strips) compares as different, which refuses. The callers that matter already pass paths through `cleanFolder` (`filepath.EvalSymlinks`, which on Windows also returns the on-disk case and long names). A deny-list (stage d's sandbox policy) must not rely on lexical comparison alone; it normalises through the system first ([Stage d seams](#seams-for-stage-d)).
- **Testable anywhere:** the exported functions call `same(goos, a, b)`, `within(goos, root, p)` and `escapes(goos, rel)`, with table tests that run the `windows`, `linux` and `darwin` rows on every system.
- **Callers moved in this stage**, the comparisons agents and workflows rely on:
  - trust: `App.isTrusted` (`trust.go`);
  - agent tasks: `inFolder` (`agents_sandbox.go`: `taskContaining`, `sandboxedWorktree`, `markedSandboxed`, `gitGuard`), `agenttask.Store.ByWorktree`, `insideRoot` (`api_orchestrate.go`), the workflows feature's `within` and `under` (`list.go`, `agenttools.go`);
  - git: `git.sameDir` and `relInside` (`git.go`); `parseWorktrees` converts `git worktree list`'s paths with `filepath.FromSlash` (Git for Windows prints `C:/src/app.worktrees/x`), so a stored worktree and git's list compare equal;
  - extensions: the host's `within` (`install.go`, `workspace.go`) and the manifest's `within`.
- **The `..\` bug.** Several checks written as `rel != ".." && !strings.HasPrefix(rel, "../")` accept `..\outside` on Windows as inside: `workspace.Within` (file-tree rename and delete, `requireInside`), `api_workspace.within`, `api_prompts.go`, `api_extension_tools.go`, `git.relInside`, `testrun`'s `within` and `runconfig`'s `escapes` (a run configuration's `cwd`). These are stage-(a) code that the preview already runs, so this stage fixes all of them with `pathcmp.Escapes` or `Within`, each with a Windows row in its own test, and the implementation greps for the pattern (`"../"` next to `filepath.Rel` or `filepath.Clean`) so none is left. Checks on slash paths (`path.Clean`: the manifest's webview and command paths, `git` conflict paths) are correct and stay.

#### Worktree folders on Windows

`agenttask.WorktreePath` already turns a branch's `/` into `-`. On Windows a folder may not be a reserved device name (`CON`, `PRN`, `AUX`, `NUL`, `COM0`–`COM9`, `LPT0`–`LPT9`, with or without an extension, any case) and may not end in `.` or space; `git worktree add` would fail or, for device names, open the device. A pure function, `safeFolder(goos, name)`, appends `-task` to such a name on Windows (and does nothing elsewhere); `WorktreePath` uses it, so an empty `branchPrefix` with a task called "Nul" gets `nul-task`. `agentTasks.worktreeDir` accepts `~/` as today and on Windows also `~\` and drive or UNC paths (`checkWorktreeDir` uses `filepath.IsAbs`, which is correct there; the `~\` form is added). Paths longer than Windows' classic 260-character limit are left to Git for Windows (`core.longpaths`) and documented, not handled.

#### Terminal close on Windows

Closing a tab calls `ClosePseudoConsole`; Windows then gives console programs that handle `CTRL_CLOSE_EVENT` about 5 seconds before it ends them itself, and Flint waits `terminal.DefaultKillGrace` (5 s) before it ends the job. Waiting as long as Windows protects nothing extra and makes a tab with a busy program take 5 s to close (and the window's quit, which closes every tab, too). Shells leave at once on the event (`pwsh`, `cmd.exe`; Git Bash writes its history), so on Windows the grace is **1 second**:

- `DefaultKillGrace` becomes `defaultKillGrace(goos)`, a pure function: 5 s on macOS and Linux (unchanged), 1 s on Windows. `NewManager` uses it; `SetKillGrace` stays for tests. It stays a constant, not a setting, as it is on Unix (see [Not yet](#not-yet-stage-c)).
- The stage-(b) Windows test that a tab whose program ignores the close is ended "after the grace and not before" runs with the default grace again (stage (b)'s fix `8267fdd` shortened it in `TestCloseAll` because 5 s was too slow).

#### Settings and stored files

- **New setting:** `windows.allowUnconfined.agents`, `.scriptSteps`, `.extensions` (booleans, default false, honoured only on Windows), documented in `site/reference/settings.md` and the `_settings` reference data.
- **New file:** `<config dir>/unconfined.json` (on Windows `%AppData%\flint\unconfined.json`), the confirmed kinds; written only by the app after the native dialog, removed entries on revocation; never written on macOS or Linux (the binding works there, for tests and shared files, but the page is not shown). Listed in `docs/ARCHITECTURE.md` ("Where Flint stores data") and `site/reference/files-and-data.md`.
- **Changed:** `SessionInfo.Unconfined` and `UnconfinedNotes` (bindings regenerated); `feature.SandboxSupport.Unconfined` and `UnconfinedRefusal`; workflows' listing state `"unconfined"`.

#### UI

- **Settings ▸ Windows**, a page listed only when `UnconfinedView` says it applies (decided in Go from `runtime.GOOS`, not the user agent). Pure logic in `frontend/src/lib/windowsUnconfined.ts` (each switch's state: off, on, on but not confirmed; the texts; the overridden list), tested with `node:test`; the component calls `AllowUnconfined` and reloads the view. The switch is not a plain checkbox bound to the settings draft: it calls the binding, and the settings draft never carries the key, so Save cannot turn it on.
- **Chat header:** the place that shows a confined chat's sandbox shows **Not sandboxed (Windows)** with `UnconfinedNotes` in its popover.
- **Workflow step card** and **extension card:** the lines described above, through their existing sandbox texts.
- **Refusals** appear where they appear today (start errors), with the how-to text; a link to Settings ▸ Windows where the UI already renders settings links in errors.

#### CI and the package list

Moved to `test` in `.github/windows-packages.txt`, each with its tests running on `windows-latest`:

- **The substance of this stage** (if one of these cannot pass, stage (c) is not done): `internal/execpath`, `internal/pathcmp`, `internal/unconfined` (new), `internal/agenttask`, `internal/agentsession/claude` (its fake `claude` is the re-executed test binary, a `.exe`), `internal/agentsession/codex` (its fake `codex app-server` and the `mcp add --help` probe are helper modes of the test binary), `internal/extensions/host` (the test extension is a Go program built to `testext.exe`), and the two packages that start the CLIs headless, `internal/agent` (its fake agent is the test binary too) and `internal/acp`. Tests that are about Unix (shell quoting of typed agents, process-group kills with `syscall.Kill`, `sh` and `sandbox` fixtures) are in `_unix_test.go` files.
- **Left on `skip` with a precise reason, and why that does not leave the drivers untested:** `internal/agentsession` (the Manager and the profile engine; its tests assert Unix paths such as `/w` and path globs that are not Windows-shaped; its code is exercised on Windows through the drivers above), `internal/agentsession/acpdriver` (drives `sh`-script fake agents) and `internal/features/workflows` (`newCLIFixture` is `darwin || linux`). They are the first candidates for a later widening; stage (c) does not depend on them because the properties that are about Windows (finding and starting the CLI, argument passing, the environment, the switches) are in the packages above.
- **Stay skipped:** `internal/extensions/sandbox` and `internal/agentsession/confinetest` (stage d: confinement), `internal/agenthooks` (`- hooks write to /dev/tty; a Windows hook is not in this stage`), the root package.
- As in stage (b), a test that is about Unix moves unchanged into a `_unix_test.go` file, and a whole package is tested or skipped, never a single test. The cross-compile check on Linux is unchanged (`go vet` for both Windows architectures covers the new `_windows.go` files and tests).

### Security

- **Fail closed by default, explicit and machine-local to open.** All three switches are off in an empty configuration and with a missing or unreadable confirmation file. A switch counts only when the setting is on **and** this machine's `unconfined.json` records the user's yes to a native dialog that the web view cannot answer and that says what is not protected; the server build cannot confirm. A copied or synced `settings.json`, an edit by another program, or injected web-view code saving settings cannot turn a switch on; turning it off from anywhere works at once. **What keeps the web view from forging the record:** none of its bindings writes `unconfined.json`: the file operations it can ask for (the editor's save `WorkspaceAPI.WriteFile`, the file tree's create, rename and move to trash, the merge editor's save) go through `unconfined.Guard`, which refuses the file itself, any folder that holds it (renaming or trashing the config folder or a parent), a destination name that is the file, a symbolic or hard link to it, a path whose existing folders resolve to it, Windows spellings that fold onto it (case, trailing dots or spaces, `::$DATA` and other streams, `\\?\` forms) and device-namespace paths. `settings.json` stays writable from the editor on purpose (“Open settings.json”), so the web view can write a switch as on there, which by itself runs nothing. The record is plain JSON, not signed: any program running as the user (including an agent, script step or extension program already allowed to run unconfined) can write it, as it can write `settings.json`; binding it to a secret would not change that, because such a program can read the secret too. Agent definitions, workflow files, project files, extensions, MCP tools and the `flint` command line have no way to set it.
- **What an allowed kind can do** is said plainly before it is allowed and stays visible after: an unconfined agent, script step or extension program has the user's full rights (files, programs, network, credentials). Once any kind is allowed, an agent, a script step or an extension program of that kind can also edit `settings.json` and `unconfined.json`, as it can edit anything of the user's, and so turn on the other kinds without the dialog; the switch is the user's acceptance of exactly that, and each kind's text says so ("it can read and change any file you can" and "can also change Flint's settings and turn on the other switches here"), as does the page's introduction.
- **No silent downgrade.** A setting that asks for confinement is never quietly ignored: with the switch off the start is refused; with it on, the chat, step or card says "Not sandboxed (Windows)" and names the settings that are not enforced. macOS and Linux cannot reach any of this: `unconfined_other.go` returns `(false, nil)` without reading the policy, and `sandboxMode`'s Windows case is keyed on the system.
- **Script steps keep the per-checkout native question** they have without a sandbox on every system, so a schedule or an agent's `start_workflow` cannot run unconfined scripts in a checkout the user never approved.
- **No argument reinterpretation by `cmd.exe`.** npm shims are unwrapped to `node.exe` and a script inside the shim's own `node_modules` (relative, clean, a regular file, no links), so prompts and JSON never pass through `cmd.exe`; any other batch file gets stage (b)'s `cmd` quoting with its refusals (`"`, `%`, `!`, line breaks, NUL), and too-long command lines fail instead of being cut. `.ps1` and other script types are never run as agents. `cmd.exe` and `taskkill.exe` run from the system directory, never from `PATH`.
- **No program from the project's folder through `cmd.exe`.** `cmd.exe` looks for a bare program name in the current directory before `PATH`, and an agent starts in the project, so a pnpm or Yarn `claude.cmd` (or any `.cmd` that is not unwrapped) calling `node` would run a `node.exe` or `node.bat` an untrusted repository contains. Every launch through `cmd.exe` (`execpath.Launch.Command`, the one place agents, headless runs, ACP agents and Codex's `mcp add --help` probe are started) sets `NoDefaultCurrentDirectoryInExePath=1` in its environment, replacing any value the caller had, so `cmd.exe` and the batch file it runs search `PATH` only.
- **Path checks are correct on Windows.** Trust, task worktrees and workspace file operations compare case-insensitively with both separators, and the `..\` escape is caught everywhere it was missed; a spelling the lexical rules cannot fold refuses rather than admits.
- **Restricted Mode, the auto-approve rules, `protectedDirs` (already case-insensitive), the human-decision dialogs and the read-only policies of reviewers and headless agents** are unchanged and apply on Windows as on the other systems; they never depended on the sandbox.
- **Typed agents stay refused**, so Flint never composes a PowerShell or `cmd.exe` line with an agent's arguments in this stage.

### Tests

- **Precedence (`internal/unconfined`, all systems):** a table over kind × setting × confirmation × system (`windows`, `linux`, `darwin`), through a pure `decide(goos, setting, confirmed bool) (unconfined bool, err error)`: Windows with the setting off, or on without confirmation, is a `NotAllowedError` whose text names Windows and the switch's place in Settings; on and confirmed is `(true, nil)`; macOS and Linux are `(false, nil)` for every input. `overridden` table (package main): `agentTasks.sandbox` on/auto/off, `sandboxWorkspaceChats`, `sandboxNetwork` allowlist, `workflows.sandbox` and its network options, `extensions.requireSandbox`. `Load` with a missing, garbled, extra-kind and valid `unconfined.json`. On Windows: `sandbox.Unconfined` follows `SetUnconfinedPolicy`, and refuses before it is called.
- **The web view cannot write the record (`internal/unconfined`, all systems; package main):** `touches` table over Windows spellings (case, `/`, trailing dots and spaces, streams, `\\?\`, `..`, the config folder and its parents; `settings.json`, `unconfined.json.bak` and other folders not refused) and Linux rows; device-namespace paths refused; on disk, a link to the config folder, a link and a hard link to the file. `WriteFile`, `CreateFile`, `CreateFolder`, `RenamePath` (from it, onto it, of its folder), `TrashPaths` and `SaveMergeResult` are refused with the config folder's parent open as a project, and `settings.json` is still saved.
- **Settings:** `windows.allowUnconfined` validation (booleans, missing keys false, unknown kind a problem and false), default all false, round trip.
- **The one-time confirmation (package main, Linux, with `a.ask` as a fake):** `AllowUnconfined("agents", true)` asks once; "no" changes neither file; "yes" writes the setting and the record; a second call while on does not ask; `false` writes false and removes the record without asking; on again asks again; a `settings.json` with the key true and no record is not allowed (and the view says "not confirmed"); a settings reload with the key false revokes; an unknown kind is refused; `Save` with the key true in its draft does not confirm anything and does not change the setting, and a stale draft neither turns a switch back on nor off; a revoke that fails is returned when turning off and shown on the page. `internal/unconfined`: a failed delete writes the file without the kind, a failed atomic replace rewrites it in place, and when everything fails the error names the file.
- **Wiring (package main and feature packages, Linux, with the policy faked through the existing `checkUnconfined` variables and `featuretest`):** agents refused → `Manager.Start` returns the `NotAllowedError` and no driver started; allowed → the chat starts and `SessionInfo.Unconfined` is set, with notes for `agentTasks.sandbox: "on"`. Workflows: a workflow with a script step and the script refusal set is refused by `checkRun` and creates no run; with `Unconfined` the state is `SandboxUnconfined`, `scriptOptions` has no sandbox, the per-checkout question is asked, the log's first line is there; a workflow without script steps is not affected by the script switch. Extensions: refused → no process and the how-to in the card; allowed with `requireSandbox` → started, card says so; a declarative extension loads either way. Typed agents: with the agents switch allowed and `CheckTypedAgent` failing, `ClaudeCommand` returns the refusal and writes no hooks file, `Resume` returns the zero value, `InteractiveCommand` fails.
- **`sandboxMode`:** the existing table, unchanged for `darwin` and `linux`, plus `windows` rows: every value gives `(false, "Flint has no sandbox for Windows")`.
- **`internal/execpath` (tables on all systems with the system as parameter, files in a temporary folder):** `Find` with `PATHEXT` order, an empty `PATHEXT`, a `.ps1` ignored, a name with an extension, a relative `PATH` entry ignored, the fallback directories per system; Unix `isExecutable` unchanged. npm shim parsing: the current and the older template give `node` and the script; a script path with `..`, `%`, `:`, an absolute path, outside `node_modules`, a missing file, a directory or a link is not unwrapped and takes the `cmd.exe` path; a non-npm `.cmd` gets `cmd.exe /d /s /c ""C:\x\a.cmd" plain "with space""`; arguments with `"`, `%`, `!`, CR, LF or NUL are refused with the program's name; the 32,767 and 8,191 limits. **On Windows** (real processes): a synthesized npm-shaped shim in a temporary folder pointing at a small JS file runs under the runner's `node.exe` and prints its arguments, including `"`, `&`, `%PATH%` and a JSON object, unchanged; a plain `.cmd` echoes plain arguments through `cmd.exe`; a `.cmd` that calls a bare `node`, started in a folder with a decoy `node.bat`, runs the one on `PATH`; `SameEnvKey`. On all systems, every launch through `cmd.exe` (a plain `.cmd`, a `.bat`, a pnpm shim, an npm shim whose unwrap fails) has exactly one `NoDefaultCurrentDirectoryInExePath=1` in its environment, with Flint's environment, the caller's or an empty one.
- **Claude, Codex, ACP drivers:** `resolveBinary` and `resolve` tables through `execpath` (Windows rows: `claude.cmd` in `%APPDATA%\npm`, `claude.exe` in `%USERPROFILE%\.local\bin`); `buildEnv` drops a lower-case `flint_mcp_token` on Windows; on Windows CI the drivers' existing fake-agent tests run with the test binary as the agent.
- **`internal/pathcmp` (all systems):** `windows` rows: case (`C:\Src` within `c:\src`), mixed separators, `\\?\C:\` and `\\?\UNC\` forms, UNC shares (`\\srv\share\a` within `\\SRV\Share`), different drives, `C:\a` not within `C:\ab`, `C:\` as root, `..` that would climb above the volume, drive-relative and rooted paths within nothing, device paths; `linux` and `darwin` rows show case and `\` are significant there. `Escapes` with `..\x`, `../x`, `..`, `x\..\..`, absolute. Each fixed caller (`workspace.Within`, `api_workspace.within`, `git.relInside`, `testrun`, `runconfig`'s `cwd`, `api_prompts`, `api_extension_tools`) gets a Windows-shaped row in its own test through the `goos` parameter or on the Windows job.
- **Worktrees:** `safeFolder` table (`con`, `NUL.txt`, `com1`, `lpt9`, `name.`, `name `, `console` unchanged; no change on `linux`); `WorktreePath` with Windows paths; `parseWorktrees` with `C:/src/app.worktrees/x` gives `C:\src\app.worktrees\x` on Windows; `taskContaining` finds a task whose stored worktree differs from the chat folder in case and separators; on Windows CI, `agenttask` and a real `git worktree add` into a temporary repository (Git for Windows is on the runner).
- **Terminal close:** `defaultKillGrace` table; on Windows the existing close tests with the default grace finish within about a second.
- **macOS and Linux unchanged:** the full suites with `-race` on the macOS and Linux jobs, plus explicit assertions above (`Unconfined` is `(false, nil)` whatever the policy; `sandboxMode` rows; `Resolve` returns path and args unchanged; `pathcmp` byte comparison; `safeFolder` and `defaultKillGrace` unchanged).
- **Not tested in CI:** the app's window on Windows. The pull request lists a manual smoke test on Windows 11 with its result: Settings ▸ Windows shown, an agent chat refused with the how-to, the agents switch turned on (dialog, Cancel then Run without a sandbox), a Claude Code chat (npm and native) and a Codex chat that edit a file, an agent task with its worktree, a workflow with an agent step and a script step (refused, then allowed, with the per-checkout question), a program extension refused then started, New Claude Terminal still refused, a terminal tab with `ping -t` closing within about a second.

### Documentation

- **`docs/design/windows.md`:** this section; the implementation sets its Status, updates the stage table, closes the stage-(a) "Not yet" items it covers (agents unconfined; case-insensitive comparisons for the callers above) and records what it decided in "Implementation notes (stage c)".
- **`site/installation.md`, "Windows (preview)":** agents, workflows and extension programs run without a sandbox once you turn them on in Settings ▸ Windows (what that means, the dialog, the per-checkout question for script steps); Claude Code and Codex installation on Windows (native installer or npm, Git for Windows, which Claude Code needs); what is still missing (a sandbox, Flint typing agents into terminal tabs, the working/waiting badge in tabs, run configurations in a terminal, Move to Trash, Reveal, file watching); a tab closes within about a second.
- **`docs/FEATURES.md`:** the Windows entry (agents, workflows and extension programs behind the switches; the precedence in one paragraph; typed agents still refused), the terminal entry (1 s on Windows), the agent engines (`PATHEXT`, npm shims), the settings list.
- **`site/why-flint.md`** ("You work on Windows.") and **`site/reference/faq.md`:** Windows is a preview you build from source: the editor, Git, run and debug, terminals, agents and workflows work; there is no sandbox on Windows yet, so agents and workflows run only after you allow it, with all your rights.
- **`site/reference/settings.md`** (and `_settings` data): `windows.allowUnconfined.*`. **`site/reference/files-and-data.md`**, **`site/reference/privacy-and-security.md`:** `unconfined.json`, and what running unconfined means.
- **`docs/ARCHITECTURE.md`:** Platforms (the Windows column: agents unconfined behind the switches; `internal/execpath` and `internal/pathcmp` named next to `proctree` and `osfile`; the rule that path comparisons go through `pathcmp`), the security model's sandbox paragraph, "Where Flint stores data", and the stage summary.
- **`docs/design/agent-sandbox.md`**, **`script-sandbox.md`**, **`extensions.md`** (Sandbox): one sentence each pointing to the Windows precedence here.

### Not yet (stage c)

Deliberately left out, so that this stage is finished, tested and documented:

- **A Windows sandbox** (AppContainer or a restricted token with a job object, private engine folders, the network allowlist on Windows): stage (d), through the seams below.
- **Flint typing agents into terminal tabs** on Windows (New Claude Terminal, reopening a terminal's agent, merge conflicts in a terminal): needs quoting for the terminal's shell kind (PowerShell's call operator and quotes, `cmd`) and a hook that reports the agent's state without `/dev/tty`; one file, `shellenv`'s `typed_windows.go`, lifts it.
- **The working/waiting badge** for agent CLIs in Windows terminal tabs (a Claude Code hook writing to `CONOUT$` or a pipe).
- **Per-folder or per-agent switches** (allow agents unconfined only in some folders, or only Claude Code): one switch per kind keeps the decision understandable; finer grain can come with stage (d) policies.
- **A setting for the terminal close grace**: it stays a per-system constant as on Unix.
- **pnpm, Yarn and Bun shims, PowerShell (`.ps1`) shims** unwrapped like npm's: they take the `cmd.exe` path with its refusals; setting the agent's path to the real program works today.
- **`pathcmp` for every remaining comparison** (preview, prompts loading, HTTP files, search and replace, MCP text tools, projects, profiling, VS Code import, remote workspaces, PR agents): the ones not moved compare case-sensitively, which refuses rather than admits; they move as they are touched. macOS's case-insensitive volumes are not handled either.
- **Long paths** beyond 260 characters for worktrees (left to Git for Windows' `core.longpaths`), and 8.3 short names in paths that are not passed through `EvalSymlinks`.
- **Run configurations in a terminal, release builds and an installer**: as in stages (a) and (b). (Move to Trash, Reveal and file watching are done, see [After stage (c)](#after-stage-c-the-small-gaps).)

### Seams for stage (d)

- **`sandbox.Unconfined` (`unconfined_windows.go`)** returns `(false, nil)` once a `sandbox_windows.go` `Probe` reports a working sandbox, so agents, script steps and extensions are confined again by the existing settings and code paths (`agentSandbox`, `stepSandbox`, the extension host), and the switches only matter where the sandbox is missing. No caller changes.
- **`sandboxMode`'s Windows case** becomes a row of `sandboxAuto` (what "auto" means on Windows) instead of "always off".
- **`as.EngineHome`** (private engine folders, linked login files) gets its Windows implementation with the sandbox: junctions or copies instead of symbolic links, which need a privilege on Windows.
- **Deny-lists** in the sandbox policy (`policy.go`'s `within`, `containsPath`) must compare paths after asking the system for their final form (`GetFinalPathNameByHandle`), not only lexically with `pathcmp`, so that a short name or a stripped trailing dot cannot walk past one; and the policy's `strings.Split(PATH, ":")` becomes `filepath.SplitList`.
- **A job object per confined tree** in `proctree`, created suspended as `internal/conpty` does for terminals.

### Implementation notes (stage c)

Where the code differs from the design above, or decided what it left open (the code wins; this list is why):

- **One switch per kind, decided in two packages.** `sandbox.Kind`, `Unconfined`, `CheckUnconfined(kind)`, `NotAllowedError` and `SetUnconfinedPolicy` are in `internal/extensions/sandbox` (`unconfined.go`; `decideUnconfined(goos, kind, allowed)` is the pure rule the table test runs for every system); `internal/unconfined` owns `Load`, `Confirm`, `Revoke` and, as the one call sites need, `Install` (load and install the policy) and `InstallFromFile` (for the background host, which reads `settings.json` itself and never writes). Callers keep their `checkUnconfined` variables for tests; each is now a closure over its kind.
- **Precedence, as built.** On Windows a kind's switch is the only way that kind runs where another system would confine it; with it on, the confinement settings of that kind are not enforced and are listed (`overridden` in `unconfined.go`, package main): `agentTasks.sandbox` “on” or unknown, `sandboxWorkspaceChats` “on”, `sandboxNetwork` “allowlist”; `workflows.sandbox` “on” (and its network level); `extensions.requireSandbox`. `sandboxMode` answers `(false, "Flint has no sandbox for Windows")` for every value on Windows and `workspaceChatsConfined(goos, …)` is false there, so no worktree is marked sandboxed and nothing waits for a sandbox that cannot exist. Off, every start is refused with the how-to (`NotAllowedError`).
- **The confirmation.** `SettingsAPI.AllowUnconfined(kind, on)` asks the native question (`a.askUser`), records the answer in `unconfined.json` first and saves the setting second (a save applies settings, which load the record). It refuses in the server build (`serverBuild`, whose `askNative` answers yes by itself). `settingsApplied` calls `applyUnconfined`, which revokes the record of every switch whose setting is false and installs the policy; at startup too. A revoke never leaves a stale record silently: when the file cannot be deleted (Windows refuses while another process holds it open without `FILE_SHARE_DELETE`) it is written with the kind left out, atomically or else in place; if that fails too, turning the switch off returns the error and Settings ▸ Windows shows it (`UnconfinedView.error`) until an apply succeeds. `SettingsAPI.Save` keeps the `windows` section on disk whatever the draft holds, and the frontend leaves it out of what it sends (`withoutWindows`), so a stale draft cannot turn a switch back on through an unrelated save. `UnconfinedView()` feeds Settings ▸ Windows: setting, confirmation, the warning text and the overridden list per kind, and `applies` (Go decides from `runtime.GOOS`).
- **The frontend carries `windows` through a save** (`coerceWindows` in `lib/windowsUnconfined.ts`): `AppSettings` is rebuilt field by field, so without it every Save would have sent no `windows` and revoked the switches. What it carries is the value it read; a Save with `true` where the record is missing does nothing (tested), and a stale one is refused by the revision check like any other.
- **Script steps.** `feature.SandboxSupport` has `Unconfined` and `UnconfinedRefusal`, `feature.RunOptions` has `Unconfined`; `workflows.SandboxUnconfined` is a fourth listing state. `checkRun` refuses a workflow with a script step as a whole when the state is `SandboxUnavailable` with a refusal. `takeScript` drops the sandbox and sets `Unconfined` when there is none to give; `featureHost.RunConfiguration` asks `sandbox.Unconfined` again when the step starts and puts the "Not sandboxed" line first in the log. The per-checkout question applies as for `workflows.sandbox` off (`unsandboxedScripts` counts both states).
- **Extensions.** `unconfinedExt()` in the host: `requireSandbox` is skipped only when it is true; the card's summary is `UnconfinedSummary` and, with `requireSandbox` on, a detail line says it is not enforced. `envKeep(goos)` has the Windows list.
- **Typed agents.** `shellenv.CheckTypedAgent` (`typed_windows.go`, refusal `ErrNoTypedAgents`; nil elsewhere) is called with the agents check by `TerminalAPI.ClaudeCommand` and `Resume` (their `checkUnconfined` closure) and by `agent.InteractiveCommand`.
- **`internal/execpath`.** `Find` and `FindPath` take PATH from the caller where the agent has its own environment (Codex, ACP); `EnvValue` and `SameEnvKey` compare names case-insensitively on Windows. `Resolve` unwraps an npm shim to `node.exe` and its script only when the script is relative, clean, under `node_modules`, every folder on the way is a real folder (not a link or junction) and the file is a regular file; any other `.cmd`/`.bat` runs through `<system dir>\cmd.exe /d /s /c` with `shellenv.Quote(KindCmd, …)`, and the program path is refused when `cmd.exe` cannot carry it. The drivers' `process_other.go` files are now thin calls to `internal/proctree` (their Unix files stay as they were: the same process-group code). `agent.Available` and `Headless` also look in the installers' folders (`%USERPROFILE%\.local\bin`, `%APPDATA%\npm`; on macOS and Linux the places the Claude driver already looked).
- **`internal/pathcmp`.** On macOS and Linux `Within` does not require absolute paths (a byte comparison after cleaning, as `inFolder` was). Moved: `isTrusted`, `inFolder`, `engineRoots`, `insideRoot`, `ByWorktree`, `git.sameDir` and `parseWorktrees` (`parseWorktreesOS(goos, …)`), the workflows' `within`, the extension host's and manifest's `within`; the `..\` check is `pathcmp.Escapes` in `workspace.Within`, `api_workspace.within`, `api_prompts`, `api_extension_tools`, `git.relInside`, `testrun`, and `runconfig`.
- **Worktrees and the terminal.** `agenttask.safeFolder(goos, name)` and `worktreePath(goos, …)`; `~\` is accepted for `agentTasks.worktreeDir` on Windows. `terminal.defaultKillGrace(goos)` replaces `DefaultKillGrace`; the Windows `TestCloseAll` runs with the default.
- **Tests that could not be run here, and packages left on `skip`.** Everything above was cross-compiled and vetted for amd64 and arm64 and its logic tested through pure functions with the system as a parameter on Linux; the Windows job has not run it, and its first run may move a package back to `skip` with the reason it shows. Moved to `test`: `internal/execpath`, `internal/pathcmp`, `internal/unconfined`, `internal/agenttask`, `internal/agent`, `internal/acp`, `internal/agentsession/claude`, `internal/agentsession/codex` and `internal/extensions/host`. **Left on `skip`, with the reason in `.github/windows-packages.txt`:** `internal/agentsession`, `internal/agentsession/acpdriver` and `internal/features/workflows` (path fixtures, `sh`-script fakes, `darwin || linux` fixtures); `internal/extensions/sandbox` and `confinetest` stay `d`, `agenthooks` stays `-`. Two real Windows bugs the move found and this stage fixes: an extension's program was never accepted on Windows (`manifest.Program` required a Unix executable bit; now an `.exe` or `.com`, and a command without an extension finds its `.exe`), and `agent.CheckPath` let a backslash-relative path (`bin\claude.exe`) through as if it were a bare name.

## After stage (c): the small gaps

Written on Linux. The Windows halves were cross-compiled and vetted, and their tests and a server build of Flint were run under Wine 9, with the real `git.exe` (MinGit) and `rg.exe`. **Wine is not Windows**: what it showed is that the calls are right in form and the paths agree from end to end, not how Explorer, the Recycle Bin or a virus scanner behave. The package tests marked `test` run on `windows-latest` in CI.

- **File watching** (`internal/watcher/watcher_windows.go`): one `ReadDirectoryChangesW` subscription per root with the whole tree under it, overlapped, with a 64 KiB buffer (the most a network share accepts). When more changes than fit arrive at once the system drops the list; Flint then reports `Lost` and the UI rescans, as on Linux after an inotify overflow. The rules for what is ignored are the same table, compared without case.
- **Recycle Bin** (`internal/workspace/trash_windows.go`): `SHFileOperationW` with undo, without its own dialogs, and with `FOF_WANTNUKEWARNING`, so that a file the bin cannot take is not silently deleted. Files on network drives, which have no Recycle Bin, are refused. `IFileOperation` would do the same through COM; one call without COM is enough here.
- **File Explorer and the colour scheme** (`internal/desktop/desktop_windows.go`): `explorer.exe /select,"path"` by its absolute path, its command line written by Flint because Explorer does not parse arguments as other programs do (and its exit code means nothing); `AppsUseLightTheme` from the registry.
- **Console windows**: `proctree.NoWindow(cmd)` sets `CREATE_NO_WINDOW` and does nothing elsewhere. **Every child Flint starts goes through `proctree.Isolate` or `proctree.NoWindow`.**
- **Paths in the interface** (`frontend/src/lib/paths.ts`): Go hands out native paths (`C:\src\a.go`), Git, the search and quick-open hand out paths relative to a root with `/`. The frontend used to join, split and compare them as Unix text, so on Windows Go to File opened `C:\ws/src/main.go`, which Go refused, changed files had no colour, and tabs were named by their whole path. All arithmetic on absolute paths now goes through `lib/paths`; the path itself says which rules apply (a drive or `\\server`), so nothing changes on macOS and Linux. `requireDir` opens a folder under the spelling it has on disk (`c:\WS` is `C:\ws`), so that the maps the UI keeps by path match what Git and the watcher report.
- **File URIs** (`internal/lsp`): `file:///C:/ws/a.go`, decoded from `file:///c%3A/…` too, and `file://server/share/…`. Language servers and ACP agents got `file://C:\…` before.
- **Names of new files**: on Windows a name with `\`, `:` or another character Windows reserves, a device name, or a trailing dot or space is refused. `..\..\x` used to pass as one name and leave the workspace, and `a.txt:x` opened a hidden stream.
- **No hooks in a restricted folder**: `core.hooksPath=/dev/null` makes Git for Windows look in `\dev\null` of the current drive, which any user of the computer may create. On Windows it is now a folder that does not exist inside the system's own (`noHooks`, `internal/git`). For the same reason the fixed Unix locations of `git`, `rg` and `go` are not tried there.
- **Wording**: File Explorer, Recycle Bin, Windows Credential Manager, "your PATH" (there is no login shell), and `winget` commands in the tool check.

## What separates the preview from supported

"Supported" means what it means for macOS and Linux: a release a person downloads and installs, that Flint's own tests cover, and whose missing parts are not surprises. Sorted by who can close each gap; the lists under [Not yet](#not-yet), [stage (b)](#not-yet-stage-b) and [stage (c)](#not-yet-stage-c) hold the reasons.

### What code can fix

Work that can be written anywhere; CI's Windows job checks it.

1. **A sandbox** (stage d). Until then agents, script steps and extension programs run with all of the user's rights. This is the one gap that decides whether "supported" can be said of agents at all. Its parts can be written on Linux; proving that it holds needs a Windows machine.
2. **Run configurations, tests and debug launches on a pseudo-console** (`internal/runner` keeps pipes; `internal/conpty` exists).
3. **Agents typed into a terminal** (New Claude Terminal, reopening a tab's agent, merge conflicts): quoting for PowerShell and `cmd`, and with it "Copy as curl" for these shells.
4. **The working/waiting badge** of agent CLIs in tabs (a hook without `/dev/tty`), a tab's folder following `cd` (OSC 7 and 9;9), a better guess of the foreground program, the registry's `PATH` read again for each new terminal.
5. **Commands that act from a terminal outside Flint**: needs a sound way to tell a terminal from a background program. If there is none, the refusal stays and is a documented difference.
6. **JavaScript debugging of tests that run through a project script.**
7. **The comparisons not yet on `internal/pathcmp`** (they refuse, never admit), and paths longer than 260 characters outside Git.
8. **The skipped packages** of `.github/windows-packages.txt`, the root package first, and a `-race` run. Most need a helper program in place of an `sh` script, or fixtures without Unix paths.
9. **Detection of Git Bash and WSL** as shells to choose from (a setting reaches them today).
10. **The updater's Windows half** (replacing a running `flint.exe` and `flint.com`): only after signing is decided, because what it must verify depends on that.

### What needs a Windows machine

Nobody has yet run Flint on Windows by hand for this document. Each of these can turn up work for the list above.

1. **The manual smoke tests** of stages [(b)](#tests-1) and [(c)](#tests-2), on Windows 10 1809 or later and on Windows 11.
2. **The window itself**: WebView2, the title bar, dialogs, notifications, high-DPI screens and screens with different scales, dark and light, IME input. CI builds `flint.exe` but never opens it, and Wine ran only the server build.
3. **The Recycle Bin and Explorer with real shell extensions**: which question Windows asks for a file too large for the bin, a file open in another program, OneDrive folders (`osfile` refuses their placeholders for now).
4. **File watching** on a large checkout during a build, on a network share, and in a WSL folder (`\\wsl$`), and whether a watched folder can still be renamed or deleted by other programs.
5. **Real agents**: Claude Code and Codex with their own logins, and how a virus scanner takes to a program that starts many others.
6. **Speed and memory** with `cmd/bench`, which has no Windows numbers.
7. **arm64**: it is only cross-compiled. GitHub has arm64 Windows runners; using one is a change to CI, but someone must look at the result once.

### What the owner must buy or decide

1. **A code signing certificate.** Without one SmartScreen warns every user. The choices are Azure Trusted Signing (a monthly fee, with limits on who can enrol), an OV certificate (a yearly fee, the key on a token or in a cloud HSM) or an EV certificate (dearer). The SignPath Foundation is reported to sign open-source projects free of charge, on conditions (builds from source in CI, each release approved by hand, a published signing policy); the certificate then names the foundation, not Flint. Which of them the project qualifies for, and today's prices, have to be checked with the seller. It also decides where the signing key lives and who may use it.
2. **The installer**: NSIS (its files exist in `build/windows/installer`), MSI or MSIX; for one user or all; whether it puts `flint.com` on `PATH`; whether it installs WebView2 where it is missing.
3. **A release job** for Windows artifacts, with their checksums and Flint's own release signature, and from which version Windows is part of a release. Nothing is published for Windows until then.
4. **Whether Flint updates itself on Windows**, or leaves that to the installer or to `winget`; and whether to publish to `winget` or Scoop, which need public, stable download addresses.
5. **Whether Windows can be called supported without a sandbox**, with agents behind the three switches, or only after stage (d).
6. **Which systems are promised**: Windows 10 has been out of Microsoft's free support since October 2025; amd64 alone or arm64 too.
