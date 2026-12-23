<img src="build/logo.svg" alt="Flint logo: a flint stone striking an amber spark" width="96" height="96">

# Flint

[![CI](https://github.com/flint-ide/flint/actions/workflows/ci.yml/badge.svg)](https://github.com/flint-ide/flint/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Flint is a fast, minimal workspace for AI-native work on macOS and Linux (a preview for Windows), with a headless build for servers and CI. Coding agents (Claude Code, Codex) do the work: in a built-in chat, in parallel agent tasks, and in workflows whose steps (plan, implement, test, review) are written down and end in a gate that only you can pass. A project board holds the work you plan to hand to them. A full editor, Git, run and debug, databases and an HTTP client sit around it, so you can understand, review and correct what the agents did without leaving the window. It is a single Go process with the system web view (WKWebView on macOS, WebKitGTK on Linux; Wails v3), not Electron, so it starts quickly and stays light on CPU and memory.

**Stack:** Go + [Wails v3](https://v3.wails.io) (system WebView, no Electron) · React 19 + TypeScript · CodeMirror 6 · xterm.js (WebGL)

![A tour of Flint: go to a file, search the code, review a change in the Commit panel, and hand a failing Kubernetes deploy to the agent](site/images/tour.gif)

## Fast and light

Opening the Go standard library source (12,000 files) with a fresh profile on an Apple M4 Pro:

| Editor | First window | Memory after 30 s idle |
|---|---|---|
| **Flint** | **0.29 s** | **120 MB** |
| Visual Studio Code 1.115 | 0.48 s | 592 MB |
| Zed 1.27 | 0.32 s | 134 MB |

Memory is the physical footprint of all of the editor's processes, including the WebKit processes that render Flint's window. How it was measured, and how to repeat it on your machine with `go run ./cmd/bench`, is in [docs/BENCHMARK.md](docs/BENCHMARK.md).

## Why another IDE?

Coding agents now write much of the code. The work that is left is deciding what they should do, keeping them on a process, reviewing what they changed, running and debugging it, and handing back what broke. Today's editors were built for the person typing, with AI added on the side, so that work is spread over a terminal, an editor, a git client, a database client and a browser tab. Flint is built the other way round: agents doing the work under your control comes first, and the editor is how you check and correct it.

- **Workflows with gates:** a workflow is one Markdown file of steps that agents, scripts and you take in order: plan, implement, test, review, approve. A failed check sends the work back to the step that can fix it. An agent can start and steer a run, but it can never approve a gate, in the app or from the command line.
- **A board for the work:** a project holds work items as plain files next to your code. **Delegate** starts an agent task, or a workflow run, in each repository an item names, and the item's status follows the work.
- **Parallel agents you can review:** each agent task has its own branch and worktree, with IntelliJ-style Git and pull request review for the result.
- **Bring your own agent:** Claude Code, Codex or any ACP agent, with your own subscriptions; Flint has no model or AI plan of its own.
- **Agents see what the IDE sees:** language server problems, the selection, test results, through Flint's own read-only MCP server. Every failure (a test, a build, a crashing pod, a query, a merge conflict) is one step from the agent, with the context gathered and redacted for you to review.
- **Everything to check it in one window, and light:** editor, search, databases, HTTP and debugging, in about 120 MB, with Docker, Kubernetes and AWS as extensions.

The full comparison with VS Code, Cursor, Zed, JetBrains and terminal agents, and when Flint is *not* the right choice yet, is in [Why Flint](site/why-flint.md).

## Features

The full reference, with every detail and all keyboard shortcuts, is in [docs/FEATURES.md](docs/FEATURES.md).

**AI agents**
- Workflows: a Markdown file of steps (agent, script, independent review, your approval) that a run takes in order, with failures sent back to the step that fixes them; checks and reviews that run at the same time (`parallel:`), files a step must produce (`artifacts:`) and steps that run only when needed (`if: changed …`); usage-limit holds with a fallback agent, schedules, a sandbox for script steps (private temp folder, loopback-only network, own terminals), and a run view that shows every step; see the [guide](site/guides/workflows.md)
- Project board: work items as files in a project folder, for one or more repositories; Delegate starts agent tasks or workflow runs, an item's status follows the work, and agents can propose items for you to review; items can be imported from GitHub Issues, refreshed, and reported back to the issue
- Agents can coordinate: with your yes to each call, an agent starts and steers workflow runs. It can never approve a gate or continue past a failed step
- The `flint` command does what the panels do (`flint workflow run`, `flint run wait`, `flint task new`, `flint project add`), for scripts, with exit statuses; on a server, in CI or over SSH, the headless build's `flint daemon <folder>` serves it with no window, GTK or WebKit ([Run Flint headless](site/how-to/run-flint-headless.md))
- Native Claude Code and Codex chat drivers, no npm: streamed responses, tool calls with mini diffs, plan, changed files, pasted screenshots, token usage and cost
- Any other agent with an Agent Client Protocol mode (Gemini CLI, OpenCode, …), added in Settings with no code
- *Fix with agent* on any LSP problem, a failed run, SQL statement or HTTP request, or a debugger stopped on a panic, with secrets redacted; `⌘L` to send a selection or terminal output to the chat
- Generated commit messages and agent-assisted merge conflict resolution
- Agents see what Flint sees through its own MCP server: language server problems, open files and the selection, the last test results
- Agent tasks: one click gives an agent its own branch and worktree, so several work in parallel; a panel shows their state and diff, first the files a person should look at, with Merge and Create PR, whose description says what was checked; optionally their agents run in the operating system's sandbox
- Defined agents (planner, reviewer, …) with a permission profile that only narrows yours: tool set, edit scope, turn limit and daily budget

**Editor and navigation**
- One tab area for files, terminals, agent chats, SQL consoles and diffs, with IntelliJ-style back/forward history
- File tree with in-place rename, Move to Trash and a full context menu; several folders in one window
- `⌘P` go to file and workspace-wide search and replace, powered by ripgrep, with no up-front indexing
- Language servers for Go, TypeScript/JavaScript, Python and Rust (gopls, vtsls / typescript-language-server, basedpyright / pyright, rust-analyzer) out of the box; other languages come as extensions from the catalog (Flint suggests the right one when you open a file it doesn't know), and any other server can be set in Settings: completion, hover and parameter info, go to declaration, implementations and symbols, find usages, Peek (read and edit a definition or usages under the current line), call hierarchy, rename, quick fixes and refactorings, semantic highlighting, inlay hints and code lenses, formatting (also on save), live diagnostics
- Files edited by agents reload in place as they change
- Go back to any of your messages in an agent chat: the files as they were, with diffs first, the conversation, or both
- Local history: earlier versions of every file, with who or what changed it, to restore whole, line by line, or after a deletion
- `⌘I` *Edit with Agent* on the selection, optional ghost-text completions and next-edit predictions from a local model (Ollama or any OpenAI-compatible server), and a Vim mode

**Git and GitHub**
- IntelliJ-style Commit panel, side-by-side diffs, gutter markers, blame that also names the agent chat behind a commit, file history, stash, branches and worktrees
- Pull request review with your GitHub account (Sign in with GitHub, or the GitHub CLI's token in one click; GitHub Enterprise too): PR list with CI and review state, inline comment threads in the diff, replies, resolve, and submitting reviews

**Run, debug, test and profile**
- Run configurations in `.flint/run.json` (command, go, npm, make, python), with auto-detection
- Gutter ▶ for Go and JS tests, a test tree with rerun of failed tests
- Debugger for Go (Delve), Python (debugpy, scripts and pytest) and JavaScript/TypeScript (js-debug), through Flint's own DAP client
- Test coverage in the editor and in diffs (Go, jest, vitest, pytest): see which changed lines no test runs, and ask the agent for the tests
- Whether the tests an agent wrote notice its change: Flint runs them in a copy with the change and without it
- Go CPU and memory profiling with a flame graph
- Dev containers: a project's terminals, runs, tests and language servers in the container its `devcontainer.json` describes, after Flint showed what it runs on your computer

**Databases**
- PostgreSQL, MySQL/MariaDB, SQLite and ClickHouse with passwords in the system keyring (macOS Keychain, Secret Service on Linux), schema browsing and SQL autocompletion
- Query history per connection, visual EXPLAIN / EXPLAIN ANALYZE with warnings, and editing Postgres results by primary key

**HTTP client**
- IntelliJ-compatible `.http` / `.rest` files with variables, environments and `Copy as curl`

**Terminals**
- Real PTYs with your login shell, WebGL rendering, clickable `path:line`, and terminals that come back after a restart

**Infrastructure** (extensions from [flint-ide/extensions](https://github.com/flint-ide/extensions), installed from **Settings ▸ Extensions**)
- Docker / Compose: projects, services and containers with logs, shell and lifecycle actions
- Kubernetes: context and namespace picker that never changes your global context; apps grouped by Flux, Argo CD, Helm or labels, with rollout state, pod problems, events, and *Diagnose with AI*
- AWS profiles: SSO and session credential status and expiry, one-click refresh, terminals per profile

**Everything else**
- Markdown preview (rendered in Go, no raw HTML) and image preview
- TODO / FIXME list across the workspace
- Settings tab with theme (Dark, Light, System), fonts and a fully editable keymap; a command palette for every action
- Import your settings, shortcuts and color theme from VS Code, Cursor or VSCodium
- Restricted Mode for folders you have not trusted yet
- Local diagnostics log and a Report an Issue command; no telemetry
- A notice when a new release is out (one anonymous request to GitHub a day, can be turned off). On supported macOS installs the signed update is downloaded in the background and installed only when you choose it

## Install

### Download

Download the latest `.dmg` (or `.zip`) from [GitHub Releases](https://github.com/flint-ide/flint/releases) and drag Flint to Applications. Release builds are universal (Apple silicon and Intel) and come with SHA-256 checksums and [build provenance](site/installation.md#verify-the-checksum).

Release builds are ad-hoc signed unless they are notarized. On first launch macOS may refuse to open the app: try to open it once, then go to **System Settings ▸ Privacy & Security**, click **Open Anyway** next to the message about Flint, and confirm. You only need to do this once.

### Build from source

See [Requirements](#requirements), then:

```bash
git clone https://github.com/flint-ide/flint.git
cd flint
cd frontend && npm ci --ignore-scripts && cd ..
make install    # macOS: builds build/bin/flint.app, copies it to /Applications, installs `flint` in ~/.local/bin
```

On Linux, download `Flint-vX.Y.Z-linux-amd64.tar.gz` (or `-arm64`) from the releases page and unpack it into `~/.local`, or build it with `wails3 task package:linux` ([Building on Linux](docs/DEVELOPMENT.md#building-on-linux), [Installation](site/installation.md#linux)).

On Windows (preview), `go install github.com/wailsapp/wails/v3/cmd/wails3` in the checkout (the version of `go.mod`), then `wails3 task package:windows` builds `build\bin\flint.exe`, unsigned; CI uploads one from every run. Terminals work; agents and workflows run without a sandbox, after you allow it ([design](docs/design/windows.md), [Installation](site/installation.md#windows-preview)).

### Headless (servers, CI, containers)

`Flint-headless-vX.Y.Z-linux-amd64.tar.gz` (or `-arm64`) is one static binary with no window, GTK or WebKit: run `flint daemon <folder>` and use the `flint` command against it. Build it with Go alone: `make headless`. See [Installation](site/installation.md#headless-servers-ci-containers) and [Run Flint headless](site/how-to/run-flint-headless.md).

## Requirements

To run Flint:

- macOS 12 or later, or
- Linux on x86_64 or arm64 with GTK 4 and WebKitGTK 6.0 (Ubuntu 24.04+, Debian 13+, Fedora 39+), and a Secret Service (GNOME Keyring or KWallet) for stored passwords, or
- Windows 10 (1809+) or 11 on x86_64 or arm64, as a preview built from source: no sandbox for agents, no installer ([Installation](site/installation.md#windows-preview)), or
- for the headless build: Linux on x86_64 or arm64, nothing else (no GTK, WebKit or display)

To build Flint:

- Go 1.27.5+
- Node 22+
- macOS: Xcode Command Line Tools; Linux: `libgtk-4-dev`, `libwebkitgtk-6.0-dev`, `libx11-dev` and a C compiler (see [Building on Linux](docs/DEVELOPMENT.md#building-on-linux)); Windows: nothing more (no C compiler; see [Building on Windows](docs/DEVELOPMENT.md#building-on-windows))
- `wails3` v3.0.0 on macOS and Linux: `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.0.0`; on Windows (preview) the version in `go.mod` (v3.1.0): `go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0`

Optional tools, used by the features that need them:

- `ripgrep` (`brew install ripgrep`): fast search and `⌘P` (a slower Go fallback is used without it)
- `docker`, `kubectl`, `aws` (and `saml2aws` if you use it): the Docker, Kubernetes and AWS Profiles extensions
- `docker` and `devcontainer` (`npm install -g @devcontainers/cli`): dev containers
- `dlv` (Go), `debugpy` (Python), js-debug (Node), language servers, `claude` / `codex`: debugging, LSP and agents

Flint uses the tools already installed on your machine and launches them with your login shell's `PATH`, so authentication and configuration work the same as in your terminal.

## Quick start

```bash
make dev        # run with live reload (Go rebuilds on change, the page reloads)
make build      # build build/bin/flint.app
make install    # copy to /Applications and add the `flint` command to ~/.local/bin
flint .         # open the current directory
```

Useful first shortcuts: `⇧⌘P` command palette, `⌘P` go to file, `⇧⌘F` search, `⌘K` commit, `⌘J` terminal, `⌘,` settings (on Linux, Ctrl instead of ⌘: `Ctrl+Shift+P`, `Ctrl+P`…). See [docs/FEATURES.md](docs/FEATURES.md#keyboard-shortcuts) for the full list.

Development details (tests, bindings, server mode, releases) are in [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md).

## Reporting bugs

Use **Help ▸ Report an Issue…** in Flint. It opens a prefilled GitHub issue in your browser with the versions of Flint, macOS, Go and Wails, the versions of installed tools, and the last 150 lines of Flint's log, all with secrets and your home path redacted. It also copies the full report to the clipboard. Review the issue before you submit it; nothing is sent automatically.

You can also open an issue directly on [GitHub](https://github.com/flint-ide/flint/issues). **Help ▸ Copy Diagnostics** copies the same redacted report, and **Help ▸ Show Logs in Finder** shows the log file (`~/Library/Logs/Flint/flint.log`).

Report security vulnerabilities privately, as described in [SECURITY.md](SECURITY.md).

## Documentation

**User guide:** https://flint-ide.github.io/flint/ — getting started, use cases, how-to recipes, feature guides and reference (built from `site/` with `make docs`).

- [docs/PRINCIPLES.md](docs/PRINCIPLES.md): the five architectural principles every change is held to
- [docs/FEATURES.md](docs/FEATURES.md): full feature reference and keyboard shortcuts
- [docs/ARCHITECTURE.md](docs/ARCHITECTURE.md): process model, Go/UI communication, security model, where data is stored, project layout
- [docs/DEVELOPMENT.md](docs/DEVELOPMENT.md): building, testing, bindings, releases
- [CONTRIBUTING.md](CONTRIBUTING.md): how to propose changes
- [SECURITY.md](SECURITY.md): reporting vulnerabilities
- [CODE_OF_CONDUCT.md](CODE_OF_CONDUCT.md)

## License

MIT. Copyright (c) 2026 Aleksander Dudek. See [LICENSE](LICENSE).
