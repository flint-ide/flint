# Headless: Flint without a window, for servers, CI and containers

Status: version 1 built. Since the cut-over to the native window ([native-ui.md](native-ui.md)) there is no Wails and no server build: the build is `CGO_ENABLED=0 go build -tags headless` (`server` next to it is still accepted and changes nothing), every file of the window is `!headless`, and `TestHeadlessLinksNoGUI` checks that no Gio or `nativeui` package is linked. [How it is built](#how-it-is-built) and [tests](#tests) say what changed; the rest of the text is from version 1, when the window was Wails' and a server build existed. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

## Problem

The `flint` command line ([site/reference/cli.md](../../site/reference/cli.md)) only talks to a running desktop Flint. The command-line socket is started by the desktop build (`cli_server.go`, `//go:build !server`), and every build links Wails v3 with GTK 4 and WebKitGTK. So on a Linux server, in CI, in a container or over SSH, nobody can list, run, wait for or steer workflows, agent tasks or projects without installing GTK and WebKit and having a display.

Headless mode is a second build of the same binary that runs Flint's core with no window, and a `flint daemon <folder>…` command that opens folders and starts the command-line socket. The existing commands then work unchanged. Questions the window would ask are put to a human on the daemon's own terminal, or refused when nobody is there. Nothing is ever answered yes on the user's behalf.

## What the user sees

```sh
# on a server, in tmux: the terminal where the daemon runs is where Flint asks
flint daemon --trust ~/src/api ~/src/web
# in another pane or SSH session: the usual commands
flint workflow run bug-fix --folder ~/src/api --task "Export fails on empty input"
flint run wait 3f2a9c0d && flint run approve 3f2a9c0d   # the question appears in the daemon's pane
```

```sh
# in CI: no terminal, so nobody can approve anything; commands that act need --allow-detached
flint daemon --trust --allow-detached "$PWD" &
flint workflow run checks --task "Run the checks" --json
flint run wait "$RUN" --timeout 30m      # exit 3 when the run waits at a gate: nobody can pass it here
```

- **`flint daemon [--trust] [--allow-detached] [--no-console] <folder>…`** starts Flint's core for 1 to 16 folders: the first is the primary folder and the others are attached, as with Open Folder and Add Folder to Workspace. It runs in the foreground until Ctrl-C, SIGTERM or SIGHUP, then shuts down like quitting the app (`App.shutdown`: running turns are interrupted and recorded, runs resume at the next start like after a restart). On start it prints its version, each folder with "trusted" or "Restricted Mode (start with --trust to run workflows and agent tasks here)", the log file's path, whether questions are asked on this terminal, and `ready: flint help lists the commands`.
- **`--trust`** trusts every folder named, recorded in `state.json`'s `trustedFolders` exactly as the window's Trust button records it (`WorkspaceAPI.TrustFolder`), so the desktop app sees the same trust and it lasts. Without it a folder stays in Restricted Mode, or keeps the trust it already had. Trust is never given implicitly.
- **`--allow-detached`** lets commands that act come from processes that have no terminal: CI steps, cron jobs, `nohup` (see [Who is calling](#who-is-calling)). Off by default.
- **`--no-console`** asks nothing on this terminal even when it is one: every question is refused, as without a terminal.
- **The console.** When the daemon's standard input and output are a terminal (and `--no-console` is not set), that terminal is the console: Flint puts there every question the desktop app would show in a native dialog. With no console, every question is answered no (or Cancel) and the refusal is logged and printed on stderr, with the question's title.
- **The commands** are the same as with the desktop app: `workflow`, `run`, `project`, `task`, `help`, with the same output, `--json` and exit statuses. Only the "not running" sentence changes in the headless binary: `flint: Flint is not running: start it first (flint daemon <folder>)`.
- **The headless binary has no window.** `flint <folder>` and `flint` alone print `flint: this is Flint's headless build: run flint daemon <folder>… (flint help lists the commands)` and exit 2; `flint daemon --help` prints the usage.
- **One Flint per configuration directory.** A daemon refuses to start when a Flint (the desktop app or another daemon) already holds the command line's lock for the same `FLINT_CONFIG_DIR`: `flint: Flint already runs for this configuration directory: use its command line, or set FLINT_CONFIG_DIR`, exit 1.

## Questions on the console

Every question passes through two functions, `askNative(title, message, ok)` and `chooseNative(title, message, buttons)`. The desktop build implements them with native dialogs (`confirm.go`) and the server build with auto-yes (`confirm_server.go`). The headless build has its own implementation (`confirm_headless.go`): the console when there is one, otherwise no. So all of these work the same way and need no change of their own: human decisions (`run approve`, `run continue`: `cli.Command.Human` → `Env.Confirm` → `confirmDecision`), an agent outside Flint asking to run a command (`confirmAgentCLI`), Flint's MCP tools that act ("Allow this agent action?"), orchestration grants, a pull request, removing an agent task, a clone, delegating an untrusted project's item, "Run scripts without a sandbox?" (`Host.Choose`), and the background host's choices. The server build's auto-yes is not used: `confirm_server.go` is excluded from the headless build, and a test fixes that headless `askNative` without a console is false.

A question on the console looks like this, between fixed lines that Flint draws:

```
──── Flint asks ─────────────────────────────────────────────
Approve this step?
  "Export fails on empty input" · bug-fix · step review
  Asked from the command line (pid 4121, flint).
Type yes to Approve, or press Enter to cancel:
```

- **To say yes, type the word `yes`.** Anything else, including an empty line, is Cancel, the default. A choice lists its buttons numbered from 1. Typing a button's number picks it; anything else is Cancel.
- **One question at a time.** Questions wait their turn. A question that waits behind another and whose asker gives up (its context ends) is never shown. A question already on screen stays until it is answered, like a native dialog: its asker ignores a late answer. Enter dismisses it.
- **Nothing answers in advance.** Pending input is flushed (`TCFLSH`, `TCIFLUSH`) just before a question is printed, and lines typed while no question is shown are thrown away. A `yes` typed early, or pasted, answers nothing.
- **Text is cleaned.** Titles, messages and buttons go through `cli.Clean` (control and bidi characters removed, as for command output), and a message is cut at 4,000 bytes with "…" and indented by two spaces, so none of its lines starts where Flint's own lines do. After the answer Flint draws a closing rule. A run title or a tool call written by an agent cannot move the cursor, clear the screen or fake the frame.
- **Only as private as the terminal.** Agents never get the console's descriptor or a controlling terminal, and the core drops `TMUX`, `TMUX_PANE`, `STY` and the like ([Process layout](#process-layout)). But any process of the same user that can reach the `tmux` or `screen` server (or a terminal's remote control) can type into the console, and so answer a question. The console keeps agents from typing into it only when that is not possible: a plain terminal, or agents that run sandboxed or as another user.
- **Only in the foreground.** The supervisor gives the core the terminal only when its own process group owns it (`TIOCGPGRP` on fd 0 equals `getpgrp()`). Started in the background (`flint daemon <folder> &`) it runs without a console and says so, so a question never takes the shell's next line as its answer.
- **Ctrl-D or a closed terminal ends the console.** From then on every question is refused, as with no console. The daemon keeps running only while its foreground process lives (see [Process layout](#process-layout)), so closing the terminal stops it: use `tmux`, `screen` or a service manager to keep it running.

**Agents' permission requests.** In the desktop app, a request the approval policy does not answer (`agentsession.Policy`, `state.json`'s `agentPolicy`, the same in both builds) is shown in the chat, and the user answers it there (`AgentChatAPI.Respond`). Headless has no chat view, so such a request would wait forever and the step would hang. Instead, the manager's event callback (`newAgentManager`) also calls `a.headlessEvent(e)`, which does nothing outside the headless build. In the headless build, for a `KindPermission` event that is still open (one the manager has not already answered by policy, grant or gate: `route` in `internal/agentsession/manager.go`), it asks on the console in a goroutine of its own: "Allow <agent> to <tool call title>?", with the chat, the folder, the tool call's kind, its locations and command (redacted, cleaned, bounded) and the request's options as buttons. The answer goes through `agents.Respond`. With no console, or on Cancel, it answers with the request's `reject_once` option, or `reject_always` when that is the only reject option, or cancels the turn (`agents.Cancel`) when there is no reject option at all. The refusal is logged and printed: "refused an agent's permission request (no one to ask): <title>". So an unattended daemon refuses what the policy does not allow, and a step that needed it fails with the agent's own explanation instead of hanging. To let agents do more unattended, configure the agent CLI's own allow-list (Claude Code's `permissions.allow`, Codex's approval mode), which Flint does not override.

**A question answered elsewhere ends on the console.** The manager keeps the open question ([unattended-runs.md](unattended-runs.md)); `answerPermission` asks with a context that also ends when the question goes (`Manager.WaitQuestion`): answered in a page's chat, by `flint chat deny`, or by `flint chat allow`. A question that waits behind another is then never shown, one on screen ends, and nothing is answered from the console. `flint chat allow` is a human decision, so on the daemon it is asked on the console too; the first answer withdraws the other (`cli.Question.Done`). A review step needs no console at all: Flint answers a reviewer's requests itself.

## Who is calling

The command line's caller check (`clisock.Classify`, `internal/cli/clisock/classify.go`) runs unchanged. The process that holds the socket is "Flint" in the walk: `clisock.ThisProcess()` is the core process ([Process layout](#process-layout)). So:

- A human in a terminal (an SSH session, a `tmux` pane) is let through as today.
- Anything the daemon started for an agent (a step's chat, an agent task's chat, a script step, the agent CLI's own shell commands) reaches Flint through a child that is not a terminal tab's shell, so it is an agent's caller with `InFlint`. Every command that acts is refused to it, human decisions with `cli.UserOnlyText`. The headless build has no terminal tabs, so there is no shell to let through.
- An agent CLI the user runs outside the daemon is classified as today: refused, or (`cli.AgentAsks` commands) asked on the console, refused with no console.
- **Detached and unknown callers** get the read-only commands and no command that acts, as today. With **`--allow-detached`** the headless build wraps the classifier (`cliClassifier`, which returns the classifier it is given outside the headless build): a caller that is `Detached`, and only that kind, is treated as a human from the command line, and `What` and `Program` get "no terminal; allowed by --allow-detached", so a question names it (the question names the program). It never changes an agent's or an unknown caller's classification. It never makes a human decision pass on its own: `run approve` still needs `yes` on the console, and with no console (CI) it is refused. The price is written in the flag's help: a background job an agent left behind (parent re-parented to init) looks the same as a CI step, so use the flag only where no agent of yours runs outside Flint (a CI job, a container).
- **`--allow-desktop`** lets Flint's desktop app on another computer drive the daemon through `flint --remote-stdio` over the user's own ssh. The bridge is accepted only from an ssh server's process tree (`ViaSSH`), never from an agent or an unknown caller, and gets only the listed commands ([remote-workspaces.md](remote-workspaces.md)). Without the flag the bridge is refused.

`--allow-detached` is a flag and not a setting: it describes how this daemon is attached, and a setting would also apply to the desktop app.

## Process layout

`flint daemon` is two processes of the same binary, so that agents never share the terminal the human answers on:

1. **The supervisor** is the process the user started. It checks the arguments and the lock, then starts the core: `os.Executable()` with `--daemon-core daemon <args>…` and `SysProcAttr{Setsid: true}` (the background host's pattern, `hostmode`'s `sys_unix.go`). It passes the core a lifeline pipe as fd 3 and, when there is a console, the terminal as fd 4 (`ExtraFiles`). Standard input is `/dev/null`, and standard output and error are inherited. It forwards SIGINT, SIGTERM and SIGHUP to the core as SIGTERM (a second signal kills it), waits, and exits with the core's status.
2. **The core** (`--daemon-core`, an internal flag like `--agent-host`) runs in a session of its own with no controlling terminal. It reads and writes the console only through fd 4. It shuts down when signalled or when the lifeline reaches EOF (the supervisor died).

Every process the core starts (agent CLIs, step scripts, run configurations, the background host) inherits neither fd 4 (Go opens files close-on-exec, and only the core gets `ExtraFiles`) nor a controlling terminal. So an agent cannot read the console, cannot inject input (`TIOCSTI` needs the terminal to be the caller's controlling terminal, or `CAP_SYS_ADMIN`), and cannot open `/dev/tty`. Desktop Flint started from the Dock or a launcher gives its agents no terminal either, so the agent drivers need none.

The core also drops the variables that name a terminal multiplexer or terminal and its pane before it starts anything (`scrubMultiplexerEnv`: `TMUX`, `TMUX_PANE`, `STY`, `WINDOW`, Zellij's, WezTerm's and kitty's), so an agent is not handed the way to the console's pane (`tmux send-keys -t "$TMUX_PANE" yes Enter`).

What remains, and is documented plainly: **the console is only as private as the terminal it runs in.**

- A process of the same user can open the terminal's device (`/dev/pts/N`) by path. It can print text around a question or read keystrokes away from it. On a plain terminal it cannot type into it (no `TIOCSTI` without the controlling terminal or `CAP_SYS_ADMIN`).
- But a terminal multiplexer or a terminal with remote control accepts input from any process of the same user that reaches its server: `tmux send-keys`, `screen -X stuff`, `zellij action write-chars`, `wezterm cli send-text`, `kitty @ send-text`, or an X11 tool like `xdotool` for a graphical terminal. Dropping the variables only hides the pane; the socket is in a well-known place (`/tmp/tmux-<uid>/default`). So when the daemon runs in `tmux` or `screen`, an agent that runs as the same user and is not sandboxed can answer the console's questions, approve its own permission request or a gate included. Flint cannot prevent that from inside the daemon. Where agents are not trusted with that, run the daemon without a console (a service, `--no-console`) or run agents as another user or in a sandbox that cannot reach the multiplexer's socket.

Flint's own frame and the cleaning make a spoofed question visibly different only up to a point, and this is documented, like the limits of the caller walk.

## How it is built

**The build.** Since the cut-over: `CGO_ENABLED=0 go build -tags headless`. The window's files (Gio, `nativeui`, cgo on macOS and Linux) are `!headless`, so the result is a static binary for `linux/amd64` and `linux/arm64` alike; `TestHeadlessLinksNoGUI` (`go list -deps -tags headless .`) and the smoke test check that no `gioui.org` or `flint/nativeui` package is linked. `headless_guard.go` is `//go:build headless && (cgo || windows)` (`headless_needs_CGO_ENABLED_0_and_tags_headless`), and `server_guard.go` stops `-tags server` without `headless` (the server build was removed). The rest of this section is version 1's.

Version 1: `CGO_ENABLED=0 go build -tags server,headless`. Wails v3's own `server` tag compiles `pkg/application` without its GTK and WebKit files (they are `!server`). Its remaining cgo files (`internal/assetserver/webview`, `internal/operatingsystem`, `pkg/events` on Linux, which pull in `gtk4` and `webkitgtk-6.0` through pkg-config) build only with cgo. So `CGO_ENABLED=0` plus `server` gives a static binary with no GTK, no WebKit and no cgo, for `linux/amd64` and `linux/arm64` alike. This was verified by building `-tags server` with `CGO_ENABLED=0` for both architectures. Since the UI host change ([ui-host.md](ui-host.md)) Wails is not linked at all: `feature.Instance.Services` and `App` no longer hold Wails types, and the files that import Wails (the Wails host's) are `!headless`. `TestHeadlessLinksNoWails` checks `go list -deps`; before that change the `application` package was linked but inert, because the headless build never calls `application.New` (a source test still checks that `main_headless.go` and `daemon_headless.go` don't).

- **`headless_guard.go`** (`//go:build headless && (cgo || !server)`) refers to an undefined identifier `headless_needs_CGO_ENABLED_0_and_tags_server_headless`. A headless build with cgo (which would link WebKit again) or without the `server` tag (which would compile the desktop's `!server` files, Wails included, and fail later with Wails' less helpful guard) stops at once with that name.
- **Flint's own build lines.** In the headless build the `server` tag only selects Flint's own files (it was set for Wails before Wails left this build). Flint's development-server files are excluded with `&& !headless`, and the files the headless build needs from the desktop side get `|| headless`. These are one-line changes, and no file is moved or renamed:

Version 1's table (every `server` file in it but `api_alerts_server.go`, now `api_alerts_headless.go` with `headless`, was deleted in the cut-over, and the others lost their `server` lines):

| File | Before | Headless build | New line |
|---|---|---|---|
| `main.go` | none | excluded (window, embedded frontend) | `!headless` |
| `cli_server.go`, `cli_test.go` | `!server` | included (the socket) | `!server \|\| headless` |
| `cli_server_off.go` | `server` | excluded | `server && !headless` |
| `confirm_server.go` (auto-yes) | `server` | excluded | `server && !headless` |
| `single_instance_server.go` (dev warning) | `server` | excluded | `server && !headless` |
| `github_dev_server.go`, `api_import_server.go` (dev fakes) | `server` | excluded | `server && !headless` |
| `github_dev_other.go` | `!server` | included | `!server \|\| headless` |
| `api_alerts_server.go` (no notifications) | `server` | included, as is | unchanged |
| `confirm.go`, `api_alerts.go`, `single_instance.go`, `window_darwin.go` | `!server` | excluded, as is | unchanged |

  Desktop and server builds compile exactly the files they compile today. CI builds all three.
- **`main_headless.go`** (`headless`): `main` calls `sandbox.Main()` (script steps' sandbox launcher is Flint itself), `clisock.Main()` (the commands, as a client), `hostmode.Main(…)` (the background host, when spawned), then dispatches `daemon` and `--daemon-core`, or prints the hint. It sets `clisock.NotRunning` to the daemon's sentence before `clisock.Main()`; the constant becomes a variable for that.
- **`daemon_headless.go`** (`headless`): the supervisor and the core.
  - The core probes the lock (`hostmode.AcquireLock` on `clisock.PathsFor(configDir).Lock`, released at once) before `NewApp`, so a running Flint is reported before any state is read.
  - It sets up logging with `diag.SetupWith(diag.Options{Stderr: !console})`. This is a small addition beside `diag.Setup`, which stays as it is: with a console the log goes to the file only, so it does not run through the questions.
  - It builds `NewApp()`, sets `a.alerts` with `newAlertsAPI` (the server stub: no notifications), and calls `a.startup(ctx)`. That starts the features and then the socket, as the Wails lifecycle service does. A daemon whose socket did not start (`a.cliServer.Load() == nil`) shuts down and exits 1 with "the command line could not start: see <log>".
  - Then `shellenv.Load()`, `WorkspaceAPI.TrustFolder` for `--trust`, and `WorkspaceAPI.OpenFolder` / `AddRoot` for the folders: the window's own functions, so validation, watchers, `features.RootsChanged` and the recent-folders list behave as when the window opens them.
  - Then it prints `ready`.
  - On a signal or lifeline EOF it cancels the context, then calls `a.shutdown()`: the order of Wails' `shutdownServices` (the context first, then the services in reverse, the lifecycle service last). A test fixes the order.
- **`confirm_headless.go`** (`headless`): `askNative` and `chooseNative` on the console (`a.ctx` ends a question on quit), false and "" without one.
- **`headless_off.go`** (`!headless`) and the headless side in `daemon_headless.go` provide the three seams the shared code calls:
  - `const headlessBuild` makes `openURL` return "not available in the headless build: no browser" instead of a silent nil when there is no UI host (`uihost.go`, one line).
  - `a.cliClassifier(a.classifyCaller)` is used by `startCLI` (`cli_server.go`, one line): it wraps the classifier, which the server build does not compile, so the seam takes it as an argument.
  - `a.headlessEvent(e)` is called by `newAgentManager` (`api_agent_session.go`, one line).

  Everything else that touches the window goes through `App.ui` ([ui-host.md](ui-host.md)), which is nil here: `emit`, title, background, quit, clipboard and menu do nothing, and the file pickers (reachable only from bindings, which the headless build doesn't serve) return an error. The two dialog functions per build stay the seam for questions: `confirm.go` asks the UI host, `confirm_server.go` answers yes, `confirm_headless.go` asks on the console.
- **`internal/console`** (new, pure, tested on every system): `New(in io.Reader, out io.Writer, flush func() error)`, `Ask(ctx, title, message, ok) bool`, `Choose(ctx, title, message, buttons) string`, `Printf` (status lines, serialized with questions), `Closed()`. It contains the rules above (one at a time, flush, early lines dropped, `yes`, numbers, cleaning, bounds, EOF), and `Open(fd)` for a real terminal: `tty_linux.go` with `unix.IoctlGetTermios` / `TCFLSH`, `tty_other.go` saying honestly that there is no console on other systems. No new module: `golang.org/x/sys` is already a direct dependency.
- **`internal/daemon`** (new, pure): `Parse(args, cwd) (Options, error)` for `daemon`'s flags and folders (absolute, existing directories, 1 to 16, no duplicates; nesting is left to `workspace.CheckNewRoot` at open), and the usage text. A malformed command line exits 2 with the usage.

**No new settings and no new stored files.** Trust uses `state.json`'s `trustedFolders`, the socket, token and lock live in the run directory as today, and logs go to the usual rotating log. The daemon reads `settings.json` like the app (edit it by hand on a server; it is validated at load, with defaults for anything missing).

**Make, Task, CI, release.**
- `make headless` and `task headless`: `CGO_ENABLED=0 go build -tags headless -trimpath -ldflags "-s -w -X main.version=$(VERSION)" -o build/bin/flint-headless .`. This needs no window system's headers.
- CI gets a job "Headless (Linux)" on `ubuntu-latest` **without** installing GTK, WebKit or Node: `go vet` and a build with the headless tags for amd64 and arm64, the whole package `main` and the daemon's packages built for headless (`make test-headless`: `CGO_ENABLED=0 go test -tags headless . ./internal/console/ ./internal/daemon/ ./internal/cli/...`, no `-race`, which needs cgo), and `scripts/headless-smoke.sh`. The macOS and Linux jobs keep their builds and run the new packages' tests through `go test ./...`.
- The release gets a job `headless` on `ubuntu-latest` that cross-compiles both architectures (pure Go, no runner per architecture) into `Flint-headless-vX.Y.Z-linux-amd64.tar.gz` and `…-linux-arm64.tar.gz`. Each holds `flint-headless-vX.Y.Z-linux-<arch>/bin/flint` and `LICENSE`, and is uploaded as `release-headless`. `publish` adds it to `needs`, and its existing `Flint-*` checksum and provenance globs cover the new archives.

## Security

- **No new listener.** The daemon listens only on the command line's socket, with all its rules (0700 run directory, 0600 socket and token, peer uid, token, bounds). Unlike the server build it serves no HTTP and no bindings: Wails, and so its server-mode HTTP code, is not linked. The smoke test checks that the daemon holds no TCP socket.
- **A human decision needs a human at the console.** Approving a gate and continuing past a failed step are refused to every agent before any question (unchanged), and for anyone else they need `yes` typed on the daemon's terminal. With no console (CI, a service, `--no-console`, after Ctrl-D) they are always refused. Nothing in the headless build returns yes without reading it from the console: no flag, setting or environment variable answers for the user, and the server build's auto-yes is excluded from the build.
- **Agents get no handle on the console.** The core runs in its own session, the terminal is only on the core's fd 4, agents get no controlling terminal, and the multiplexer variables are dropped ([Process layout](#process-layout)). Input typed before a question is flushed, and text is cleaned and framed. This does not stop a same-user process that reaches the terminal's multiplexer (`tmux`, `screen`) or a terminal's remote control from typing into the console: there the console is only as private as the multiplexer.
- **Default deny for callers without a terminal**, unchanged. `--allow-detached` relaxes only that, only for the daemon it is given to, never for agents or unknown callers, and never for human decisions.
- **Trust is explicit.** Folders are in Restricted Mode unless already trusted or named with `--trust`. Trust is recorded where the Trust button records it, and Restricted Mode means what it means in the app: no workflows or agent tasks from the folder, project-level agent settings ignored.
- **One core per configuration directory.** The lock is probed before any state is read, and a socket that cannot start stops the daemon instead of leaving a second writer of `state.json`. (The desktop app started *after* a daemon on the same configuration directory is not refused: its socket fails and is logged, as today. See [Not yet](#not-yet).)
- **Logs.** The same redacted rotating log as the app. Stderr gets the log only when there is no console, and console output never includes secrets the question did not already show (questions are the dialogs' texts, already redacted where the dialogs are).
- **Desktop and server builds unchanged.** They compile the same files. The three seams are no-ops outside the headless build (`headless_off.go`). `openURL` keeps returning nil without a UI host outside the headless build.

## Tests

- **`internal/console`** (table-driven, with `io.Pipe` and a fake flush): `yes` / `YES` / `y` / empty / other text; numbers in and out of range for a choice; flush called before every question; a line typed while nothing is asked is dropped; two concurrent questions are shown one after the other; a waiting question whose context ends is never printed; one on screen whose context ends returns false and ignores the late line; EOF refuses every later question without printing it; control and bidi characters removed from title, message and buttons; a long message cut at 4,000 bytes.
- **`internal/daemon`**: flags in any order, `--` before a folder named like a flag, relative folders resolved against cwd, missing / file / duplicate folders, no folder, 17 folders, unknown flag, `--help`.
- **Package `main`, headless tag** (`*_headless_test.go`, run in the headless CI job):
  - `askNative` / `chooseNative` with no console return false / "", and with a console fed `yes` return true.
  - `cliClassifier` with `--allow-detached` turns only `Detached` into a human caller, leaves agent and unknown callers alone, and is the plain classifier without the flag; a human decision from an allowed detached caller with no console is refused through `cli.DispatchWith`.
  - `headlessEvent` with the fake agent driver the session tests use: an open permission request with no console is answered with its `reject_once` option (`reject_always` when it is the only one), one with no reject option cancels the turn, and on the console a button's number answers with that option. One already answered by the policy is never emitted by the manager (`route`; covered by agentsession's tests), so `headlessEvent` never sees it.
  - `openURL` returns the headless error.
  - `TestHeadlessLinksNoGUI`: `go list -deps -tags headless .` names no `gioui.org` or `flint/nativeui` package (version 1: `TestHeadlessLinksNoWails`, no `github.com/wailsapp`, and a source test that `main_headless.go` and `daemon_headless.go` never mention `application.`).
- **Build matrix**: CI builds the desktop and headless variants (version 1 also the server build); the guards are checked by the smoke test. `CGO_ENABLED=1 go build -tags headless` fails with the guard's identifier.
- **`scripts/headless-smoke.sh`** (runs in the headless CI job and the release; temporary `FLINT_CONFIG_DIR` and folders, no network):
  - Build: the build succeeds with `CGO_ENABLED=0`; `go list -deps -tags headless .` names no `gioui.org` or `flint/nativeui` package and no package with cgo files; the binary is static (`file`); `go list` selects `headless_guard.go` with cgo on, and `server_guard.go` for `-tags server` alone.
  - Arguments: `flint` alone and `flint <folder>` print the hint and exit 2; `flint daemon` with no folder exits 2; a command with no daemon prints the daemon's not-running sentence.
  - A running daemon (`--trust`, standard input not a terminal):
    - `state.json` lists the folder as trusted.
    - `flint workflow list` and `flint help` succeed.
    - `flint workflow run …` from the script (no terminal) is refused with the detached sentence (or as an agent's, when the script itself runs under an agent CLI).
    - A second daemon on the same configuration directory exits 1 with the "already runs" sentence.
    - The daemon holds no TCP socket.
    - SIGTERM stops it with status 0 and removes `cli.sock` and `cli.token`.
  - A daemon with `--allow-detached`: `flint run approve <id>` is refused (not approved), never passed.

## Documentation

- `site/installation.md`: a "Headless (servers, CI, containers)" section with the archive, `make headless`, and what it needs: the agent CLIs logged in, git, and no GTK.
- A new page, `site/how-to/run-flint-headless.md`, listed in `site/_nav.md` and linked from `site/reference/cli.md` ("Flint must be running" gets "or `flint daemon`"). It covers `flint daemon` and its flags, the console and its limits, CI with `--allow-detached` (and why gates cannot pass there), keeping the daemon running (`tmux`, a systemd user unit example), trust, and agents' permissions when unattended.
- `docs/ARCHITECTURE.md`: a "Headless build" paragraph under Platforms (tags, cgo, what is linked); in Security, after "Command-line socket", the console, the process layout and `--allow-detached`; the server-mode section notes that the headless build excludes its auto-yes; the project layout lists `internal/console` and `internal/daemon`.
- `docs/FEATURES.md`: an entry under the command line.
- `docs/DEVELOPMENT.md`: `make headless` next to `make server`.

## Driving the daemon from the desktop app

`flint daemon --allow-desktop <folder>…` lets Flint's desktop app on another computer drive this daemon over the user's own ssh ([remote-workspaces.md](remote-workspaces.md)): the bridge `flint --remote-stdio` that ssh starts relays to the command-line socket, the daemon accepts it only from an ssh server's tree, keeps chat transcripts in memory, keeps a permission question open for the desktop to answer when it has no console, and asks human decisions in the desktop's native dialog. Without the flag the daemon behaves as before, apart from the new `chat list`, `chat show`, `chat send`, `chat stop` and `task stop` commands, which a person at the terminal gets too. Use the flag only where agents on the machine run sandboxed or are trusted with the user's ssh access.

## Not yet

- **macOS and Windows headless.** On macOS the file watcher (`fsnotify/fsevents`) needs cgo, so `CGO_ENABLED=0` does not build. On Windows the socket cannot identify its peer, so there is no command line at all.
- **Answering from another terminal** (`flint console`, attaching to a running daemon). It needs a design that keeps "an agent cannot answer": the attaching process would be classified only by the caller walk, which is a second line, not a guarantee.
- **Withdrawing a question** whose asker went away. It stays until Enter, like a dialog stays on screen.
- **Command-line control of what the window controls**: the agent approval policy, trusting and untrusting folders while the daemon runs, adding or removing folders while it runs.
- **Refusing to start the desktop app** while a daemon runs on the same configuration directory.
- **Packaging**: a systemd unit or a container image, and notifications (a webhook) when a run waits at a gate.
- **A headless profile of the features.** Window-only features (update checks, extensions' panels) still start: they are harmless but useless there.
- **Window-only tools**: language servers, debugging, HTTP files, databases, terminals and remote machines have no command-line path. They stay in the app.
