# Remote workspaces, stage (a): drive a remote Flint daemon from the desktop app

Status: stage (a) implemented. This document is the contract; where the code and this text disagree, fix one of them in the same pull request. Differences found while implementing are marked as such below (**as built**).

Remote development comes in three stages, and each one can ship on its own:

- **(a) this document.** From the desktop app, a folder on another machine is opened as a *remote workspace*. Its workflow runs, agent tasks and agent chats run there, in the remote machine's headless Flint daemon, and the desktop app shows and steers them.
- **(b)** A remote file tree, editor, search and git for the same remote workspace: built, in [remote-workspaces-files.md](remote-workspaces-files.md).
- **(c)** Remote language servers and debugging: designed in [remote-workspaces-code.md](remote-workspaces-code.md).

Stage (a) builds the channel, the addressing and the trust rules that (b) and (c) add methods to. [What (b) and (c) add](#what-b-and-c-add) says how they fit without rework.

## Problem

Today a machine in **Settings ▸ Machines** can only run terminals ([agent-runtime.md, Phase 4](agent-runtime.md#phase-4-remote-terminals-and-agents-over-ssh)): `internal/remote`'s `Hub` runs the user's own `ssh … <command> --agent-host --stdio` and speaks the background host's protocol. Files, git, language servers and search stay local, and remote agent chats are not offered. On a server, the headless daemon ([headless.md](headless.md)) runs workflows and agent tasks, but only its command line on that server can see or steer them. Gates must be approved on the daemon's own terminal, and an unattended daemon refuses every open permission question of an agent.

So whoever works on a remote machine (a powerful build box, a cloud VM next to the data, a server with the only checkout) gets no panels for the agent work that runs there. To approve a gate or answer an agent, they need an SSH session in a `tmux` pane.

## What the user sees

1. On the remote machine the user starts the headless daemon once, the way [run-flint-headless.md](../../site/how-to/run-flint-headless.md) describes, and adds one new flag:

   ```sh
   flint daemon --trust --allow-desktop ~/src/api ~/src/web
   ```

   `--allow-desktop` lets Flint's desktop app on another computer drive this daemon over ssh. Without the flag a desktop app that connects is refused, and the refusal says how to start the daemon.
2. In the desktop app, the machine is already in **Settings ▸ Machines** (target, port and command as for remote terminals). The new command **Open Remote Workspace…** (command palette, and a button on the machine's row in Settings ▸ Machines) asks which machine to use, then shows the native first-use dialog with the exact ssh command line, as for terminals. Then it lists the daemon's folders, each one with "trusted" or "Restricted Mode on <machine>", and the chosen folder opens as a tab, **`<machine> ▸ <folder name>`**, with the machine badge.
3. The tab has three sections:
   - **Runs.** The folder's workflow runs, newest first. Selecting a run shows its steps and their states, what the run waits for, and the output of a script step. The buttons are **Approve…** at a gate, **Retry** for a failed step, **Send back…** (a step and a note), and **Stop**. **Run Workflow…** starts a run from one of the folder's workflows, with a task description and an optional agent.
   - **Agent tasks.** The folder's repository's agent tasks with their state and branch. The buttons are **New Agent Task…** (a description and an optional agent), **Stop** (ends the task's running chats and keeps its worktree), and **Open chat**.
   - **Chats.** The chats that run in the folder or in one of its tasks' worktrees, plus the open permission questions. Opening a chat shows its transcript with the same chat view as a local chat. It updates live. A composer sends messages, and **Stop** ends the chat. An open permission question shows the tool call with two buttons: **Allow once…** and **Deny**.
4. **Approve…** and **Allow once…** are human decisions. The remote daemon asks the desktop app for them, and the desktop app shows its native dialog, which the web view cannot answer. The dialog reads "On <machine>: Approve this step?" and shows the remote's own question text. Every other action is one click or one form, as the same action is for local work.
5. The remote side decides. A folder in Restricted Mode on the remote stays restricted: the desktop cannot trust it, and a run there is refused with the remote's message. Permission requests that the remote's approval policy already answered never reach the desktop. The desktop answers only the questions that are still open, and only "once", never "always".
6. **A dropped connection shows.** A banner in the tab, and the machine's status item, read "connecting…", "reconnecting in 4 s…" or "connection failed: <ssh's message>", with **Retry**. While the connection is down, buttons that act are disabled. Nothing is queued to run later. After a reconnect the tab reads everything again and open chats continue from the last event they showed.
7. **An incompatible remote is explained.** The desktop app shows one sentence and an install hint for each of these cases: no Flint on the machine; a Flint that is too old to know `--remote-stdio`, or that is the host-only build; a daemon whose remote protocol is not this app's; no daemon running; a daemon started without `--allow-desktop`.

A restored remote workspace tab does not connect by itself at start. It shows "Not connected" and a **Connect** button, so no ssh runs and no first-use dialog appears before the user asks.

## Decisions

- **The transport is a stdio bridge that ssh starts, not a forwarded socket.** The desktop app runs a second ssh process for the machine, with the same argument builder, the same fixed options and the same first-use dialog as the terminals' connection:

  ```
  ssh -T -e none -o BatchMode=yes -o ConnectTimeout=10 -o ServerAliveInterval=15 -o ServerAliveCountMax=3 [-p <port>] -- <target> <command> --remote-stdio
  ```

  On the remote, `flint --remote-stdio` reads the token of the daemon's command line, connects to the daemon's socket (`cli.sock`) and relays bytes both ways ([The bridge](#the-bridge)).
  - **Why not `ssh -L local.sock:remote/cli.sock`.** A forwarded socket is a local listener that any local process of the user can connect to, a sandboxed agent included. It also needs the remote socket's path and token on the desktop, and the server can refuse it (`AllowStreamLocalForwarding no`).
  - **What the bridge gives.** It opens no listener and no port on either machine. The token never leaves the remote. It works wherever ssh may run a command, which is what remote terminals already need.
- **Why a second ssh process.** The terminals' ssh speaks the background host's protocol to `hostmode`. The daemon is another process, with another protocol and another lifetime, and a remote workspace must not have to start a remote host. Putting both protocols on one stdio would need a framing layer of Flint's own. Two ssh processes share the user's configuration: with `ControlMaster` in `~/.ssh/config` they share one TCP connection, and Flint does not need to know.
- **One channel per machine for every stage.** The desktop end is `remote.DaemonLink`, one per machine, owned by the `Hub` beside the terminals' `Conn`. Stages (b) and (c) add methods to the same protocol on the same link ([What (b) and (c) add](#what-b-and-c-add)).
- **The protocol is the command line.** A remote workspace session sends whole `flint` command lines (`remote.cli`) through the same `cli.DispatchWith`, the same registry and the same checks as a person in a terminal, and reads their `--json` output. The command line is not reimplemented. Every action a remote panel takes is one the `flint` command can take too (principle 4). The commands this stage needs and that are missing are added to the command line for everyone ([New commands](#new-commands)).
- **Events, not polling.** The daemon pushes a small `remote.changed` notification: which lists changed, and each chat's newest event number. The desktop reads again only what changed.
- **The remote decides trust and policy.** Folder trust, the agent approval policy, "always allow" grants and the remote's own questions (script consent, sandbox choices: `askNative` and `chooseNative`) stay on the remote. No message of this protocol changes them. Only `cli.Command.Human` decisions that a desktop session sent itself are asked in the desktop's native dialog.
- **Opt-in on the remote.** `--allow-desktop` is a flag of `flint daemon` and not a setting, for the same reason as `--allow-detached`: it says how this daemon may be reached. The desktop app's own command-line socket never accepts a remote session.
- **No new settings and no new stored files.** Machines are the `machines` setting. Limits are security constants. The open tab is part of the window's session snapshot, like any tab. Nothing is written on the remote.

## The bridge

`flint --remote-stdio` is handled in `clisock.Main` (`internal/cli/clisock/bridge.go`), before anything of the app starts, in every build:

1. It finds its run directory the way the `flint` client does: `clisock.PathsFor` of its configuration directory, which is the default or the remote login's `FLINT_CONFIG_DIR`. Nothing about paths comes from the desktop.
2. It reads `cli.token` (0600, the same user) and connects to `cli.sock`. If either fails, it prints `flint: no Flint daemon runs on this machine for <config dir>: start one with flint daemon --allow-desktop --trust <folder>` on stderr and exits with status 3 (`remoteproto.ExitNoDaemon`).
3. It writes one JSON-RPC notification line to the socket: `{"jsonrpc":"2.0","method":"remote.open","params":{"token":"…"}}`. It sends nothing else of its own.
4. From then on it copies standard input to the socket and the socket to standard output, unchanged, until either side closes. It parses nothing and buffers nothing beyond `io.Copy`'s buffer.

The bridge is small on purpose: every check is in the daemon, which sees the bridge as the socket's peer.

## Protocol (remote protocol 1)

`internal/remoteproto` (new, pure, no imports from package main) holds the version, the method names, the types, the limits and the validation that both sides use. Messages are JSON-RPC 2.0, one per line, through `internal/jsonrpc`. Within protocol 1 changes are additive only (new methods, new optional fields); anything else bumps `remoteproto.Protocol`.

| Direction | Message | Content |
|---|---|---|
| bridge → daemon | notification `remote.open` | `{token}`: the first line on the connection, from the bridge |
| desktop → daemon | request `remote.hello` | `{protocol, version}` → `{protocol, version, folders: [{path, trusted}], console, commands}` |
| desktop → daemon | request `remote.cli` | `{folder, args, files}` → `{stdout, stderr, exit}` (a `cli.Response`) |
| daemon → desktop | request `ui.confirm` | `{title, message, ok}` → `{yes}` |
| daemon → desktop | notification `remote.changed` | `{runs, tasks, chats, questions, chatSeqs: {<chat id>: seq}}` |
| daemon → desktop | notification `remote.refused` | `{reason}`; the daemon closes the connection right after |

**The handshake.**
- The daemon reads the first line of every connection (bounded by `cli.MaxMessage`, within the existing 10 s `requestWait`). A `cli.run` request is served as today. A `remote.open` notification makes the connection a remote session. Anything else closes the connection.
- A remote session then waits up to 10 s for `remote.hello` and accepts nothing before it.
- The desktop sends nothing before the hello reply.
- A `protocol` different from `remoteproto.Protocol` is refused, on both sides, with a sentence that names both versions and says which side to update. The install hint goes with it ([Version and install](#version-and-install)).
- `commands` lists the command paths the daemon serves to remote sessions. The desktop checks that every command it needs is listed. A missing command shows as "Flint on <machine> is too old for <action>: update it". It is not an error at connect, so a newer desktop works with an older daemon of the same protocol for what both know.

**`remote.cli`.**
- `folder` must be one of the daemon's folders, exactly as given in hello.
- The daemon sets the request's `Cwd` to that folder and dispatches `args` and `files` with `cli.DispatchWith`. The request goes through the same checks as a request on the socket: `cli.MaxArgs`, `cli.MaxText`, `cli.MaxFiles`.
- Only the command paths in `remoteproto.Commands` are served. Any other path is refused with "not available to a remote workspace", before parsing. The list:
  - `workflow list`, `workflow show`, `workflow run`
  - `run list`, `run show`, `run log`, `run retry`, `run send-back`, `run approve`, `run stop`
  - `task list`, `task show`, `task new`, `task stop`
  - `chat list`, `chat show`, `chat send`, `chat stop`, `chat questions`, `chat allow`, `chat deny`

  `help` and every other command are refused.
- The desktop always passes `--json` for reads. It decodes the output into its own narrow types ([Desktop side](#desktop-side)).

**Limits** (constants in `remoteproto`; they protect each side from the other):
- One message is at most 1 MiB either way (`cli.MaxMessage`).
- At most 4 requests are in flight per session. `remote.cli` commands that wait count in `cli.MaxWaiting` like any others.
- At most 4 remote sessions per daemon, counted in the socket's 16 connections.
- `ui.confirm` waits at most 5 minutes, then it is a no. A `ui.confirm` title is cut at 200 bytes, its message at 4,000 bytes and `ok` at 40 bytes.
- `remote.changed` is sent at most every 200 ms per session, merged. `chatSeqs` holds at most 64 entries; with more, the notification sets `chats: true` and the desktop reads the list.

## Who is calling: the daemon side

A remote session is a caller of the command line, so the command line's rules apply to it, with one new caller kind.

- **Peer and token.** The peer uid check happens before a byte is read, as today. `remote.open`'s token is compared in constant time with `cli.token`, as `cli.run`'s is. A wrong token closes the connection with no reply.
- **The flag.** `clisock.Options.Remote` is nil in the desktop app and in a daemon without `--allow-desktop`. Then the session gets `remote.refused` with one of two reasons, and is closed:
  - "this Flint is the desktop app: remote workspaces drive the headless daemon (flint daemon --allow-desktop <folder>)"
  - "this daemon does not accept the desktop app: restart it with --allow-desktop"
- **Who the bridge is.** At `remote.open` the daemon classifies the bridge's pid with `clisock.Classify`, unchanged, and with the new `clisock.ViaSSH(pid, tree, facts)`. The session is accepted only when:
  - the bridge is not an agent's caller and not unknown. A bridge started by sshd has no terminal (`-T`), so it is expected to be `Detached`;
  - and its walk up reaches an ssh server process: a process named `sshd` or `sshd-session` of another uid (the server's, root's), with every process between it and the bridge of this user (or an unprivileged `sshd: user@notty` child of the server) and none of them an agent CLI or Flint. **As built:** a daemon that runs as root refuses every bridge ("run the daemon as an unprivileged user"): the server's uid is then the user's own, and any root process can rename itself `sshd` (`exec -a sshd`), so the check could not tell an agent from a root login. OpenSSH's post-authentication child runs as the user and is named `sshd: user@notty`, so it may sit between.

  Otherwise the session gets `remote.refused` with the classifier's reason:
  - an agent (on the remote) that runs `flint --remote-stdio` itself, under the daemon or under an agent CLI;
  - a bridge whose ancestry cannot be read (`hidepid`);
  - a bridge not started by sshd (a local shell, cron);
  - a bridge whose process cannot be pinned (below).
- **The pid is pinned (as built).** The kernel reports the bridge's pid at connect time, and the walk reads the process table by pid, so a bridge that ended could have its pid taken by another process. At `remote.open` the daemon pins the process (`clisock.PinPeer`): on Linux a pidfd, from the socket itself (`SO_PEERPIDFD`, Linux 6.5) or else from `pidfd_open` right after accept; on macOS the process's start time. A walk counts only when the pinned process is still alive after it. Once the bridge has ended, every later command's caller is unknown and refused. Where the process cannot be pinned (an older kernel without pidfds, another system) the session is refused. With `pidfd_open` a short window remains between accept and the pin.
- **The caller.** An accepted session is `cli.Caller{Remote: true, PID, Program: "flint", What: "Flint's desktop app on another computer, over ssh"}`. `Caller.Remote` is a new field. `DispatchWith` treats a remote caller like a human in a terminal for commands that act. It never takes the agent path (`AgentAsks`). It sends a human decision to `env.Confirm`, and for a remote session that is `ui.confirm` on this session. The caller is classified again before each command that acts, as on the socket. The bridge is one long-lived process, so this costs one walk.
- **Attribution.**
  - Commands that record who acted (`req.by` in `workflow run` and its peers) record "from Flint's desktop app over ssh".
  - The daemon logs every remote command: path, ids, exit status, never a task text or a note, through `internal/redact`. It also logs every session: opened, refused and why, closed.
  - The question the desktop shows for a human decision carries the remote's "Asked from …" line, as on the console.
- **Questions only for a human decision in flight.** The daemon sends `ui.confirm` only from inside a `remote.cli` call of the same session. The desktop accepts a `ui.confirm` only as part of an interactive call it has in flight on that connection (`remoteproto.Interactive`: `run approve` and `chat allow`, the two human decisions), and only one question per such call: the question is tied to the oldest interactive call that has not asked yet, from its send to its reply. A `ui.confirm` during a read or any other call, a second one in the same call, and one with no call in flight are answered no without asking. The question ends with its call: one still waiting for its turn when the call returns is never shown, and that is checked again right before the dialog opens. A confused or hostile remote cannot pop up dialogs unasked, and it cannot borrow a read it provoked (`remote.changed` makes the desktop read) to ask.

## Remote daemon changes

All of these are in the headless build only, unless a line says otherwise.

- **`internal/daemon`**:
  - `Options.AllowDesktop` (`--allow-desktop`), its usage text and its tests.
  - The ready banner adds the line `desktop: Flint's desktop app may drive this daemon over ssh (flint --remote-stdio)`.
- **`internal/remotesession`** (new, pure, tested on every system) serves one remote session over a `jsonrpc.Conn`, given:
  - the hello facts (folders, trust, console, version);
  - a `Dispatch(ctx, cli.Request, cli.Env) cli.Response`;
  - a `Changes` feed.

  It does the handshake, the folder check, the command allowlist, the per-session limits, the `ui.confirm` round trip with its timeout, and the merging of `remote.changed`. `clisock` hands it the connection after `remote.open`. `clisock` keeps the socket, the peer, the token and the classification.
- **What changed.** `App.emit` (`wails_app.go`) gains one observer call: `a.remoteChanges.Observe(name, data)`, which does nothing when no session is open. It maps a fixed list of the core's events to topics, and passes nothing else:
  - workflows' `EventChanged` to `runs`;
  - `eventTasksChanged` to `tasks`;
  - `eventChatQuestions` to `questions`;
  - `eventChatOpened` to `chats`;
  - `eventAgentEvent` to that chat's seq.

  No event payload crosses the wire: the desktop reads again through the commands, which already redact what they must.
- **Chat transcripts in the daemon.**
  - Headless has no window, so nothing keeps a chat's events today. With `--allow-desktop` the manager's event callback (beside `headlessEvent`) adds every chat event to a per-chat ring: the last 2,000 events or 4 MiB, at most 64 chats, the oldest finished chat dropped first.
  - The ring is the background host's (`internal/agenthost/ring.go`), moved without changes into `internal/seqring`, and `agenthost` imports it from there.
  - Transcripts start when the daemon starts. A chat from before a restart shows "earlier messages are not available on <machine>".
- **Open permission questions with no console.** Today, with no console, `headlessEvent` refuses an open question at once. With `--allow-desktop` and at least one desktop session open, the question stays open and is shown in the desktop.
  - When no session is open, the question is refused as today.
  - Questions still open 60 s after the last session closed are refused the same way, with "refused an agent's permission request (no one to ask)". The 60 s (`desktopGrace`) covers a reconnect.
  - With a console the question is asked there as today, and the desktop can answer it too. The first answer wins (`Manager.WaitQuestion`, `cli.Question.Done`).

## New commands

These are added to the command line, so a person in a terminal on the server gets them too. They close part of headless.md's "Not yet: reading or answering a chat". All of them are `Kind: cli.Acts` with `Agents: cli.AgentRefused`, like `chat questions`. A chat's transcript and the list of chats are not an agent's to read: orchestration has its own tools and grants for that.

- **`chat list [--folder <path>] [--all] [--json]`.** The live chats and those with a transcript: id, agent, folder, state (`agenttask.Live`), task id, last seq and whether the chat is open (live). **As built:** like every command with a folder it lists the chats in the folder (`--folder`, else the working directory) or in one of its tasks' worktrees; `--all` lists every chat.
- **`chat show <chat> [--after <seq>] [--json]`.** The chat's events after `seq` from the ring, at most 128 KiB (counted compact; the printed, escaped reply stays well under the 1 MiB wire limit), with `reset` (events between `seq` and the oldest kept were dropped, or `seq` is ahead) and `more`. The events are those the local chat view gets (`as.Event`). The text form prints the assistant text and the tool titles.
- **`chat send <chat> --text <text> | --text-file <path>`.** Sends a message through the same function as `AgentChatAPI.Prompt` (usage gate, `tasks.Prompted`, the draft guard of orchestration). It sends text only, no attachments. It is refused while the chat waits for approval or is busy, with the reason.
- **`chat stop <chat>`.** `AgentChatAPI.Stop`.
- **`task stop <id>`.** Stops the task's running chats and keeps the worktree and the task. This is the panel's Stop.
- `chat allow` already asks "once" only. The desktop's **Allow once…** uses it, and **Deny** uses `chat deny`.

`run list` gets `--folder` if its `--json` output does not already name each run's folder.

## Desktop side

- **`internal/remote`**
  - `DaemonArgv(m)` (`args.go`): `<command> --remote-stdio` after `--`, validated like `HostArgv`.
  - `DaemonLink` (`daemon_link.go`) has one ssh process, `remote.hello`, `Call(ctx, folder, args, files)`, the `ui.confirm` handler and `remote.changed` delivery. Its states are those of `Conn` (`idle`, `connecting`, `connected`, `reconnecting`, `failed`, `closed`).
  - It reuses `startSSH`, `tail`, `backoff` (1, 2, 4 … 60 s with jitter), `Clock` and `ConnectError`. The supervision loop is shared with `Conn` when it can be moved out without changing `Conn`'s tests; otherwise it is duplicated, and both copies refer to each other.
  - It reconnects while a remote workspace tab of the machine is open: the desktop closes the link when the last tab of the machine closes. While it reconnects the state stays `reconnecting` (with the last error and the time to the next try); **Retry** cuts the wait short. A refusal, a protocol mismatch or a missing or too old Flint is not retried: the state becomes `failed` and Retry (Open) tries again. It never queues an action: a call while the link is down returns `ErrNotConnected`.
  - It maps exits to sentences: ssh's status 255 shows ssh's stderr; `ExitNoDaemon` (3) shows "no daemon"; status 2 or 127 before hello shows "too old, the host-only build, or not installed"; `remote.refused` shows its reason; a protocol mismatch names both versions.
- **`Hub`** owns the `DaemonLink`s next to the `Conn`s, with the same first-use dialog under a new kind `ConfirmWorkspace`: "Flint will run this command on your computer to reach Flint's daemon on that machine: … Runs, agent tasks and chats there will show in this window. Continue only if you added this machine yourself." A machine removed or changed in settings closes its link.
- **`api_remote_workspace.go`**: `RemoteWorkspaceAPI`. It has narrow bindings, and each one builds its command line in Go from validated arguments. There is no binding that takes a command line or arbitrary words:
  - `Open(machine) (RemoteWorkspaceInfo, error)`: connect, then return the folders, trust, the remote version and the connection status.
  - `Disconnect(machine)`, `Status(machine)`.
  - `Workflows(machine, folder)`, `Runs(machine, folder)`, `Run(machine, folder, run)`, `RunLog(machine, folder, run, step)`.
  - `StartRun(machine, folder, workflow, task, agent)`, `Retry`, `SendBack(machine, folder, run, step, note)`, `Approve(machine, folder, run)`, `StopRun`.
  - `Tasks(machine, folder)`, `NewTask(machine, folder, description, agent)`, `StopTask(machine, folder, task)`.
  - `Chats(machine, folder)`, `ChatEvents(machine, folder, chat, after)`, `SendMessage(machine, folder, chat, text)`, `StopChat`, `Questions(machine, folder)`, `Allow(machine, folder, chat, request)`, `Deny(…)`.

  How each argument is checked:
  - `machine` against the machine id pattern and the settings;
  - `folder` against the hello folders;
  - run, task, chat and request ids against the command line's id patterns;
  - workflow and step names against `prompts.ValidName`;
  - agent names against the agent-name pattern;
  - text lengths against the commands' limits.

  Text goes in `files` (`--task-file`, `--text-file`, `--note-file` equivalents carried as text), never as a word that could look like a flag.
- **What comes back is checked.** `remoteproto` decodes each command's `--json` into narrow types: unknown fields are ignored, the reply is bounded, ids must match their patterns, and states must be from the known lists. Every string is cleaned (`cli.Clean`: control characters other than tab and newline, and bidi controls, are removed) and bounded. A reply that does not decode is an error "Flint on <machine> answered something this Flint does not understand: update one of them", logged without the reply. A command's non-zero exit shows its stderr, cleaned, as the action's error.
- **Events.** `DaemonLink` turns `remote.changed` into the frontend event `remote:changed` `{machine, runs, tasks, chats, questions, chatSeqs}`, merged and at most one every 200 ms (`ChangedEvery`) per link, whatever the remote sends: the first at once, the rest of a burst once at its end. Link states into `machine:workspace` (`remote.WorkspaceStatus`: state, error, stderr redacted, retry, remote version).
- **The native question.** A `ui.confirm` is shown by `askNative` with the title "On <machine name>: <title>" (**as built**), the message "Flint on <machine name> asks:\n\n<message>" and the remote's `ok` as the button. Cancel is the default. It takes its turn with every other confirmation of the app (`askUserCtx`, `App.confirmMu`), so it never overlaps a local permission dialog or another machine's question. When the link drops, the remote cancels the question (`$/cancelRequest`) or its call ends, the question answers no. A native dialog on screen cannot be taken back: it stays until the user closes it, its late answer is ignored, and the link shows no other question until it has closed. So a remote that asks, cancels and asks again only waits behind the first dialog; it never stacks dialogs or leaves goroutines behind.
- **Logs.** The desktop logs every remote action (machine, command path, ids, exit) and every link state change, through `internal/redact`. It never logs texts, notes, transcripts or replies.

## Frontend

- `frontend/src/lib/remoteWorkspace.ts` (pure, `node:test`) holds the tab's state machine:
  - connection banner and disabled actions per link state;
  - which reads a `remote:changed` triggers, and their coalescing (**as built**, `readCoalescer`): a tab has one read set in flight at a time; the sets asked for meanwhile are merged and read once after it, so a burst of events costs at most two read sets per tab;
  - merging a chat's events after a seq, and a reset;
  - the folder picker's rows (trust, Restricted Mode text);
  - the error sentences for each `ConnectError` kind.
- `frontend/src/features/remoteworkspace/` contributes:
  - the tab kind `remote-workspace` with `{machine, folder}`, saved in the snapshot and restored as "Not connected";
  - the command **Open Remote Workspace…**;
  - the machine picker and the folder picker;
  - the button on **Settings ▸ Machines**;
  - the status item text.

  Its Go side is in package main beside `api_machines.go`, because it uses the App's `Hub`, as remote terminals do.
- **The tab.**
  - Runs, Tasks and Chats are lists with detail panes. Text from the remote is rendered as React text nodes.
  - A chat transcript uses the local chat's reducer (`lib/agentReducer.ts`) and its message components. The tab keeps at most 2,000 entries or about 4 MiB of a transcript, what the daemon keeps itself; past that the oldest entries go and the chat says "older messages are not shown". One read follows `more` at most 16 times. Assistant Markdown goes through the same Go renderer as a local chat's, without raw HTML. Paths in the transcript are shown and never opened locally: they name files on the remote, and opening them is stage (b).
  - A permission question in a remote chat offers only **Allow once…** and **Deny**, whatever options the agent sent.
  - Nothing from the remote is rendered as HTML, used as a URL without the usual `openURL` checks, or run locally.
  - Attachments are not offered in a remote composer.

## Security

- **No new listener and no port.**
  - The daemon's only socket is still `cli.sock`, with its rules: 0700 run directory, 0600 socket and token, peer uid, token, connection and message bounds.
  - The desktop listens on nothing new.
  - The bridge opens no socket of its own.
  - The smoke test keeps checking that the daemon holds no TCP socket.
- **No secret on a command line.**
  - The ssh command line is fixed options, `--`, the validated target, the validated command and `--remote-stdio`.
  - The token is read by the bridge on the remote from its 0600 file, and never crosses ssh.
  - Task texts, notes and messages travel inside the JSON-RPC stream as `files`, never as arguments of any process.
- **Only the user's own connection is accepted.**
  - ssh has authenticated the remote user.
  - The socket accepts only that uid.
  - The bridge must show the token, which only that user can read.
  - The bridge must come from an ssh server and not from an agent's or Flint's tree (`ViaSSH`).
  - The daemon must have been started with `--allow-desktop`.
- **The limit of `ViaSSH`, stated plainly.** A process of the same user on the remote that can ssh into the same machine (an unsandboxed agent with the user's keys and `ssh localhost`) can start a bridge that passes. It could then approve a gate, if it can also answer the `ui.confirm` round trip it started. It can, because it holds the session. The flag's help says: use `--allow-desktop` only where agents on the remote run sandboxed (no access to the user's ssh keys or the network) or where you trust them with that. This is the same kind of limit as `--allow-detached` and the console in `tmux` ([headless.md, Process layout](headless.md#process-layout)).
- **Human decisions stay human.** Approving a gate and allowing a permission request need a yes in the desktop's native dialog, which the web view cannot answer. That dialog is asked only for a command this session sent. Continuing past a failed step is not offered in this stage.
- **The remote stays authoritative.**
  - The protocol has no message that trusts a folder, changes the approval policy, grants "always", answers a native question of the remote's own (script consent, sandbox), or opens a folder.
  - Restricted Mode on the remote refuses runs and tasks with the remote's message.
  - A local decision (a local trust, the local policy) is never sent and never consulted.
- **The protocol is versioned and validated on both sides.**
  - Strict hello: exact protocol, folders known, commands listed.
  - The daemon side applies the allowlist and the command line's own validation. **As built**, the allowlist is per command, not only its first two words: each command has the shape the desktop sends (`remoteproto.Allowed`, `AllowedFiles`): the same positional words, each an id, a name or a step of its pattern, and only the options and files the desktop gives it. So a remote session cannot pass `--folder`, `--all` (`chat list`, `task list`), `--repos` (`workflow run`), `--base` (`task new`) or a text as a word. A command on a run, task or chat (`remoteproto.Owner`) runs only when the id is one of the session folder's: the daemon reads its own `run list` (a run whose directory is in the folder), `task list` or `chat list` in that folder first (`remotesession.OwnsByList`). `run list` and `chat questions` still list beyond the folder; the desktop filters what it shows.
  - The desktop side has narrow typed decoders, patterns, cleaning and bounds.
- **Bindings stay narrow.** `RemoteWorkspaceAPI` has one method per action, with Go-side validation. No binding takes a command line, a path on the remote other than one of the daemon's folders, or a machine command.
- **Nothing remote is executed or rendered as HTML locally.** Replies are data. Transcripts are rendered without raw HTML. Remote paths are never opened locally. `ui.confirm` text is cleaned and bounded, and is shown in a dialog whose title names the machine.
- **Redaction.** Everything either side logs passes through `internal/redact`: ssh's stderr tail (as today), errors, and the command paths and ids. Texts, transcripts and replies are not logged.
- **Unchanged for everyone else.**
  - Without `--allow-desktop` the daemon behaves exactly as today, except for the new chat commands.
  - The desktop app's socket refuses remote sessions.
  - Remote terminals are untouched.

## Version and install

- `remoteproto.Protocol` is 1. Both sides compare it in `remote.hello`. `flint --version`'s line does not change, so older desktops' Check keeps parsing it.
- Remote workspaces need the **headless build** of a version that has `--remote-stdio`. That build also serves `--agent-host --stdio`, so one binary on the machine serves terminals and workspaces. The host-only `flint-host` binary does not have the daemon. Run with `--remote-stdio` it exits 2, and the desktop says "this machine has Flint's host-only build: remote workspaces need the headless build".
- `remote.Install` gets a second set of steps, for the headless archive (`Flint-headless-vX.Y.Z-linux-<arch>.tar.gz`, which releases already publish). It covers: download from the releases page, check the SHA-256, unpack into `~/.local/bin`, and start `flint daemon --allow-desktop --trust <folder>` in `tmux` or as a systemd user service ([run-flint-headless.md](../../site/how-to/run-flint-headless.md)). Settings ▸ Machines and the error banner show these steps. Flint installs nothing by itself.

## What (b) and (c) add

Stage (a) fixes the pieces that the later stages reuse, so they add and do not change:

- **Addressing.** A remote workspace is `{machine, folder}` everywhere: the tab, the bindings and the protocol's `folder` field. Stage (b) gives the window's workspace the same address, so a window can have a remote root.
- **The channel.** `DaemonLink` and remote protocol 1 take new methods (`fs.*`, `git.*`, `search.*` in (b); `lsp.*`, `dap.*` in (c)), each one served by the daemon over the functions its own features already have. The command allowlist becomes a method allowlist per stage. Older daemons say which methods they have in hello (`commands`, and later `methods`), so the desktop knows what it can offer.
- **The trust rule.** The remote's trust gates everything the daemon runs, a language server included in (c), exactly as in (a).
- **Change notifications.** `remote.changed` takes new topics (`files` with paths in (b)).

## Tests

- **`internal/remoteproto`** (table-driven):
  - hello: same protocol accepted; a lower or a higher protocol refused on each side, with both versions named; a missing command reported for the action, not at connect.
  - Decoding the `--json` of every listed command, using fixtures taken from the commands' real output in their tests: unknown fields are ignored; a bad id, an unknown state or an oversized string is refused; control and bidi characters are removed.
  - The command allowlist: `help`, `project …` and `run continue` are refused, and so are options, files and words the desktop never sends, and an id of another folder.
- **`internal/cli/clisock`**:
  - The first line: `cli.run` is served as before; `remote.open` with the right token reaches `Options.Remote`; a wrong token closes the connection; with `Options.Remote` nil the client reads `remote.refused` with the desktop-app or the flag sentence; another first method closes the connection.
  - `ViaSSH` with a fake `Tree`: sshd (other uid) to shell to bridge is accepted; `sshd-session` is accepted; an agent CLI between them is refused; Flint (the daemon) between them is refused; no sshd (a cron job, init) is refused; an unreadable ancestor is refused.
  - The bridge: with a fake socket server in a temporary run directory, the open line comes first with the token from the file, then bytes are relayed unchanged both ways; with no socket it exits 3 with the sentence.
- **`internal/cli`**: `DispatchWith` with a `Remote` caller lets acting commands run, sends a `Human` one to `env.Confirm` and runs it only after yes with an unchanged `Key`, and never takes the `AgentAsks` path.
- **`internal/remotesession`** over `net.Pipe`:
  - nothing before hello; hello timeout; a folder not in hello is refused; at most 4 requests in flight;
  - `ui.confirm` only inside a call, answered no after 5 minutes (injected clock), and no when the session closes;
  - `remote.changed` merged within 200 ms, with the `chatSeqs` overflow.
- **`internal/remote`** (fake `ssh` on `PATH` and an injected clock, as `conn_test.go` and `helpers_test.go` do):
  - `DaemonArgv` golden: `--` placement, no user flags, a refused machine.
  - `DaemonLink` connects and says hello.
  - The fake remote answers with protocol 2: a mismatch error with an install hint.
  - Exit 2 before hello: too old or host-only. Exit 3: no daemon. Exit 255 with stderr: ssh's message, redacted. `remote.refused`: its reason.
  - Reconnect: the fake ssh is killed, the state goes to `reconnecting` with backoff 1, 2, 4 s, then to `connected`, and a call while down returns `ErrNotConnected`. Nothing is queued.
  - A `ui.confirm` with no call in flight, or during a read, is answered no without asking. A question cancelled while its dialog is on screen keeps the next one waiting until it closes (never two dialogs); a question queued behind a dialog whose call ended meanwhile is never shown.
  - A flood of `remote.changed` makes a bounded number of `remote:changed` events.
  - Closing the link leaves no ssh process.
- **End to end** (package main, headless tag, `make test-headless`):
  - **Set-up.** A test daemon core is started with `--allow-desktop`: a trusted temporary repository with a workflow `gate` (one script step `true`, then an approval step), the fake agent driver the session tests use, and its socket in a temporary `FLINT_CONFIG_DIR`. The fake `ssh` on `PATH` runs the test binary as the bridge (the helper-process pattern). For the test, `ViaSSH`'s tree is a fake that puts an sshd above the bridge.
  - **A run listed and approved.** `RemoteWorkspaceAPI.StartRun` starts it. `remote:changed` arrives. `Runs` lists the run waiting at the gate. `Approve` asks the test's `askNative` once, with "<machine>: Approve this step?" and the remote's question. Yes, and the run passes the gate and finishes. The daemon's log has the attribution "from Flint's desktop app over ssh".
  - **Refusals when the remote denies.**
    - The confirmation answered no gives "not approved in Flint" and the run still waits.
    - A Restricted folder: `StartRun` fails with the remote's Restricted Mode message, and no run exists.
    - A daemon without `--allow-desktop`: `Open` fails with the flag sentence.
    - A bridge classified as under an agent: refused with the classifier's reason.
    - A permission request the remote's policy already answers never shows in `Questions`. An open one answered with **Deny** is refused on the remote.
  - **Chats.**
    - `NewTask` starts a fake chat. `ChatEvents` returns its events, and after more events only the new ones.
    - `SendMessage` reaches the fake driver.
    - `Allow` answers "once" after the dialog's yes.
    - `StopTask` stops the chat and keeps the worktree.
  - **Reconnection.**
    - The fake ssh is killed mid-session. The status goes `reconnecting`, then `connected`.
    - `Runs` lists the same run, and `ChatEvents` continues from the last seq without duplicates (`reset` false).
    - After a daemon restart `reset` is true, with the "earlier messages" note.
    - With no console, an open question survives a reconnect inside `desktopGrace` and is refused after it.
- **Headless daemon**: `daemon.Parse` accepts `--allow-desktop` and shows it in the usage. `headlessEvent` with no console and no session refuses at once (unchanged), and with a session keeps the question. The new chat and task commands are tested as the other `cli_chat.go` commands are, as a person in a terminal and refused to agents.
- **Frontend** (`node:test`): `lib/remoteWorkspace.ts`'s banner per state, which reads each `remote:changed` triggers, merging events and resets, actions disabled while down, and the error sentences.
- **Smoke** (`scripts/headless-smoke.sh`): a daemon with `--allow-desktop` still holds no TCP socket; `flint --remote-stdio` with no daemon exits 3; with a daemon, a `remote.open` line from the script, which runs with no sshd above it, is answered with `remote.refused`.

## Documentation

- This document. [agent-runtime.md](agent-runtime.md) Phase 4's "Out of scope" and its scope decision point here for remote agent work. [headless.md](headless.md)'s "Not yet" list loses "reading or answering a chat", and its flags and security sections get `--allow-desktop`.
- `docs/ARCHITECTURE.md`:
  - under Security, after "Command-line socket": "Remote workspaces" (the bridge, `remote.open`, `ViaSSH`, `--allow-desktop` and its limit);
  - the project layout: `internal/remoteproto`, `internal/remotesession`, `internal/seqring`.
- `docs/FEATURES.md`: a "Remote workspaces" entry after "Remote terminals", and that entry's "Out of scope" line updated: agent chats on a machine are now in remote workspaces; remote files, editor, git, search, language servers and debugging are not yet.
- `site/`:
  - a new page `site/how-to/work-on-a-remote-machine.md`, listed in `_nav.md`, covering the daemon with `--allow-desktop`, Open Remote Workspace…, what the remote decides, reconnection, and what is not remote yet;
  - `site/how-to/run-flint-headless.md`: the flag and the new `chat` and `task stop` commands;
  - `site/reference/cli.md`: the new commands;
  - `site/guides/terminals.md` and `site/reference/settings.md`, where machines are described: a pointer to the new page.
- `site/why-flint.md`: the remote point becomes "You edit files on a remote machine over SSH, or edit together in real time. From the desktop app you can [drive a remote machine's Flint](how-to/work-on-a-remote-machine.md): its workflow runs, agent tasks and agent chats, with gates approved in your window. But files, search, git and language servers there are not in the app yet, and there is no real-time collaboration."

## Steps

Each step keeps `make test`, `make test-headless` and `make lint` green.

1. Move `agenthost`'s ring to `internal/seqring` (a pure move).
2. Add `chat list`, `chat show` (with the daemon's transcript ring), `chat send`, `chat stop` and `task stop`, with their tests and the command-line docs.
3. `internal/remoteproto`, `cli.Caller.Remote` and `DispatchWith`.
4. `clisock`: first-line dispatch, `remote.open`, `ViaSSH`, the bridge.
5. `internal/remotesession`, `--allow-desktop`, the `emit` observer, open questions with a desktop.
6. `internal/remote`: `DaemonArgv`, `DaemonLink`, the `Hub` and first-use dialog, the install steps.
7. `RemoteWorkspaceAPI`, the bindings, the end-to-end tests.
8. The frontend feature and `lib/remoteWorkspace.ts`.
9. Docs, the smoke test.

## Not yet

- **Stage (c):** remote language servers and debugging (stage (b), the remote file tree, editor, search and git, is built). Paths in a remote transcript or run cannot be opened yet, and a task's diff is not shown (`task diff`'s numbers may be added later).
- **Opening a folder the daemon has not opened**, adding or removing folders, and starting or restarting the daemon from the desktop. The daemon's folders are fixed at its start (headless.md's "Not yet").
- **Trusting a remote folder, changing the remote's approval policy, and "always allow" from the desktop.** These are the remote's decisions, made on the remote.
- **Continue anyway, pause and resume, schedules, pull requests and merge, the project board, and usage and costs** for a remote workspace. The commands exist for some of these, but each needs its UI and tests, and continue-past-failure is a human decision that deserves its own review.
- **Desktop notifications** when a remote run waits at a gate or a remote agent asks while the tab is in the background.
- **Transcripts from before the daemon's start**, and a chat's history kept on disk on the remote.
- **Attachments** in a remote chat message.
- **Another configuration directory** on the remote (the bridge uses the login's `FLINT_CONFIG_DIR` or the default), and several daemons on one machine.
- **macOS and Windows remotes.** The headless daemon is Linux only (headless.md).
- **One ssh connection** for terminals and the workspace without `ControlMaster`.
- **A stronger proof than `ViaSSH`** that the bridge was started by the desktop app, such as a per-session secret the desktop holds and remote agents cannot read. It needs somewhere on the remote that agents of the same user cannot reach.
