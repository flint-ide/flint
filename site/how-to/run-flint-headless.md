# Run Flint headless

On a Linux server, in CI, in a container or over SSH there is no window to open. Flint's headless build runs Flint's core without one: `flint daemon` opens your folders, and the usual [`flint` commands](../reference/cli.md) (`workflow`, `run`, `project`, `task`) talk to it as they talk to the app.

```sh
# in tmux on a server: this pane is where Flint asks you
flint daemon --trust ~/src/api ~/src/web

# in another pane or SSH session
flint workflow run bug-fix --folder ~/src/api --task "Export fails on empty input"
flint run wait 3f2a9c0d && flint run approve 3f2a9c0d   # the question appears in the daemon's pane
```

## Install

The headless build is a single static binary for Linux (x86_64 and arm64). It needs no GTK, no WebKit and no display. Download `Flint-headless-vX.Y.Z-linux-amd64.tar.gz` (or `-arm64`) from the [releases page](https://github.com/flint-ide/flint/releases) and unpack it; see [Installation](../installation.md#headless-servers-ci-containers). Or build it from source with Go alone: `make headless` writes `build/bin/flint-headless`.

Flint still runs the tools you installed: `git`, and the agent CLIs (`claude`, `codex`) signed in as the user the daemon runs as.

## Start the daemon

```sh
flint daemon [--trust] [--allow-detached] [--allow-desktop] [--no-console] <folder>…
```

- **Folders.** One to 16. The first is the primary folder, the others are added to the workspace, as with **Open Folder** and **Add Folder to Workspace**.
- **`--trust`** trusts the folders, recorded like the **Trust** button, so the desktop app sees the same trust afterwards. Without it a folder stays in [Restricted Mode](../guides/restricted-mode.md) (no workflows or agent tasks there), unless you trusted it before. Flint never trusts a folder by itself.
- **`--allow-detached`** lets commands that change something come from processes without a terminal: a CI step, a cron job. See [CI](#ci).
- **`--allow-desktop`** lets Flint's desktop app on another computer drive this daemon over ssh: its runs, agent tasks and chats, with gates approved in that window. See [Work on a remote machine](work-on-a-remote-machine.md). Use it only where agents on this machine run sandboxed or are trusted with your SSH access.
- **`--no-console`** asks nothing on the daemon's terminal: every question is refused.

The daemon prints its version, each folder with "trusted" or "Restricted Mode", where its log is, whether it asks on this terminal, and `ready`. It runs until Ctrl-C, `SIGTERM` or `SIGHUP`, then stops like quitting the app: running agent turns are interrupted and recorded, and runs resume at the next start.

Only one Flint runs per configuration directory. A second daemon, or a daemon while the desktop app runs as the same user, says `flint: Flint already runs for this configuration directory` and exits. Set `FLINT_CONFIG_DIR` to run another one apart.

The headless binary has no window: `flint <folder>` and `flint` alone say so and exit with status 2. A command with no daemon running says `flint: Flint is not running: start it first (flint daemon <folder>)`.

## Questions on the daemon's terminal

Wherever the app would show a dialog (approving a step, continuing past a failed step, creating a pull request, removing an agent task, an agent's action that needs your yes), the daemon asks on the terminal it runs in:

```text
──── Flint asks ─────────────────────────────────────────────
Approve this step?
  "Export fails on empty input" · bug-fix · step review
  Asked from the command line (pid 4121, flint).
Type yes to Approve, or press Enter to cancel:
```

- **Type the word `yes`** to approve. Anything else, an empty line included, is Cancel. A question with choices lists them numbered: type the number, or press Enter to cancel.
- **One question at a time.** The others wait their turn. A command that gave up (you pressed Ctrl-C on it) has its waiting question dropped; a question already shown stays until you answer it, and the late answer is ignored.
- **Nothing answers in advance.** What you typed before a question appeared is thrown away, so a stray or pasted `yes` approves nothing.
- **Agents get no handle on the terminal.** Flint's core runs in a session of its own and reads the terminal through a channel its agents and scripts never get, and it removes `TMUX`, `TMUX_PANE`, `STY` and similar variables from what they inherit. An agent that printed text into your terminal could clutter it, which is why Flint draws its own frame and indents what it quotes.
- **But in `tmux` or `screen` the console is only as private as the multiplexer.** Any process running as your user that can reach the `tmux` or `screen` server can type into its panes (`tmux send-keys`, `screen -X stuff`), and so can answer Flint's questions, approve a gate or an agent's own permission request included. The same holds for a terminal with remote control switched on (kitty, WezTerm) and for graphical terminals under X11. If agents run as your user without a sandbox, treat the console in a multiplexer as reachable by them: run the daemon without a console (`--no-console`, a service), or run agents in a sandbox or as another user.
- **Only in the foreground.** Started in the background (`flint daemon <folder> &`), the daemon does not take the terminal: it runs without a console, says so, and refuses every question, so it never reads your shell's next line as an answer.
- **Ctrl-D** ends the questions: from then on every question is refused, as with no terminal. Closing the terminal stops the daemon; use `tmux`, `screen` or a service manager to keep it running.

With no terminal (a service, CI, `--no-console`), every question is answered no and the refusal is written to the log, which then goes to standard error.

## Agents' permission requests

In the app, when an agent asks before running a tool and your [approval policy](../guides/ai-agents.md) does not answer, the chat shows the request. The daemon has no chat, so it asks on its terminal instead ("Allow claude to Run make test?", with the folder, the files and the command, then the agent's options numbered). With no one to ask it refuses the request, so the step fails with the agent's own explanation instead of waiting forever.

To let agents do more unattended, allow it in the agent CLI's own configuration (Claude Code's `permissions.allow`, Codex's approval mode); Flint does not override it.

You can also answer from another terminal: `flint chat questions` lists what agents wait on, `flint chat deny <chat> <request>` refuses one, and `flint chat allow <chat> <request>` allows it once after you confirm on the daemon's console. A question answered one way disappears from the console. A workflow's `review` step needs none of this: Flint answers a reviewer's tool calls itself (reads and Flint's own read-only git tools allowed, every command and everything else refused), see [Let reviews run by themselves](../guides/workflows.md#let-reviews-run-by-themselves).

## CI

```sh
flint daemon --trust --allow-detached "$PWD" &
flint workflow run checks --task "Run the checks" --json
flint run wait "$RUN" --timeout 30m   # exits 3 when the run waits at a gate
```

A CI step has no terminal, so by default Flint refuses its commands that change something, as it refuses a background job. `--allow-detached` lets such callers through, for this daemon only. It never applies to agents: a command an agent sends is refused as in the app. And it never approves for you: `flint run approve` still needs `yes` on the daemon's terminal, so in CI, with no terminal, it is always refused and a run that reaches a gate waits there (`flint run wait` exits 3).

An agent's background job (its parent gone) looks like a CI step to Flint. Use `--allow-detached` only where no agent of yours runs outside Flint: a CI job, a container.

## Keep it running

In `tmux` or `screen`, the pane keeps the daemon and its questions. As a systemd user service (no terminal, so every question is refused):

```ini
# ~/.config/systemd/user/flint.service
[Unit]
Description=Flint (headless)

[Service]
ExecStart=%h/.local/bin/flint daemon --trust %h/src/api
Restart=on-failure

[Install]
WantedBy=default.target
```

`systemctl --user enable --now flint` starts it; `journalctl --user -u flint` shows its log.

## What it does not do

- Only Linux. macOS and Windows have the app.
- No window-only tools: language servers, the debugger, HTTP files, databases, terminals and remote machines stay in the app.
- Settings are read from `settings.json` at start (edit it by hand; see [Settings file](../reference/settings.md)). The approval policy, trust and the folders can't be changed while the daemon runs: restart it.
- No desktop notifications: watch runs with `flint run wait`, or set [`workflows.waitingCommand`](../reference/settings.md#the-waiting-command) to a program of yours that sends a text to your phone when a run starts waiting for you. It only tells you: you still approve at this computer with `flint run approve`.
