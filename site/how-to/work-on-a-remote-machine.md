# Work on a remote machine

Drive Flint on another computer from the desktop app, over your own SSH: its workflow runs, its agent tasks and its agent chats, with the gates approved in your window. This is the first stage of remote development. **Files, the editor, search, git and language servers there are not in the app yet** (see [What is not remote yet](#what-is-not-remote-yet)).

You need Flint's [headless build](run-flint-headless.md) on the machine (Linux), and the machine in **Settings ▸ Machines** with key-based SSH login.

## Start the daemon on the machine

Once, in `tmux` or as a systemd user service:

```sh
flint daemon --trust --allow-desktop ~/src/api ~/src/web
```

`--allow-desktop` lets Flint's desktop app on another computer drive this daemon over ssh. Without it the desktop app is refused, and the refusal says how to start the daemon. Use it only where agents on that machine run sandboxed (no access to your SSH keys or the network) or where you trust them with your SSH access: an agent that could `ssh` into the machine as you could do what your desktop can, including approving a gate.

The daemon serves the folders you name. Add or remove folders by restarting it.

## Open a remote workspace

1. Run **Open Remote Workspace…** from the command palette, or press **Open Remote Workspace…** on the machine's row in **Settings ▸ Machines**.
2. Flint shows the exact `ssh` command it will run on your computer and asks. It uses your own keys and configuration, never asks for a password and opens no port. Press **Open**.
3. Pick a folder. Each shows **trusted**, or **Restricted Mode on <machine>**: trust is the machine's own decision.

The folder opens as a tab, **`<machine> ▸ <folder>`**.

## What the tab shows

- **Runs.** The folder's workflow runs. **Run Workflow…** starts one (a task, and optionally an agent). Open a run to see its steps, the output of a script step and the log. **Approve…**, **Retry**, **Send back…** (a step and a note) and **Stop** work as in the [Workflows](../guides/workflows.md) panel.
- **Agent tasks.** **New Agent Task…**, **Open chat**, and **Stop**, which ends the task's running chats and keeps its worktree.
- **Chats.** The chats that run in the folder or in one of its tasks' worktrees. A transcript updates live and looks like a local chat. Send a message, or **Stop** the chat. An open permission question shows the tool call with **Allow once…** and **Deny**.

## What the machine decides

Everything that is a decision stays on the machine:

- **Trust.** A folder in Restricted Mode there stays restricted: the desktop cannot trust it, and **Run Workflow…** is refused with the machine's own message. A trust you gave the same path on your computer means nothing there.
- **Permission policy.** Requests the machine's approval policy already answered never reach your window. You answer only the questions still open, and only **once**: never "always".
- **Your yes.** **Approve…** and **Allow once…** are asked in a native dialog that the window's web view cannot answer: "On <machine>: Approve this step?", with the machine's own question. Cancel is the default.
- **Who did it.** A run you start from the tab records "Run started from Flint's desktop app over ssh".

## When the connection drops

A banner in the tab, and an item in the status bar, say **connecting…**, **reconnecting in 4 s…** or **connection failed:** with ssh's own message, and a **Retry** button. While it is down, buttons that act are disabled and nothing is queued to run later. After a reconnect the tab reads everything again, and an open chat continues from the last event it showed. If the daemon was restarted meanwhile, the chat says "earlier messages are not available on <machine>": the daemon keeps the last 2,000 events of each chat in memory, and nothing from before it started.

A restored tab says **Not connected**, with a **Connect** button. Flint runs no `ssh` before you ask.

## If it does not connect

Flint tells these apart, each with one sentence and a hint:

| It says | What to do |
|---|---|
| Cannot reach the machine, with ssh's message | Fix the login (key, host key, name) as for any `ssh` command; **Settings ▸ Machines ▸ Check** helps. |
| No Flint daemon runs on the machine | Start it: `flint daemon --allow-desktop --trust <folder>`. |
| Flint on the machine cannot be used (missing, too old, or the host-only build) | Install the headless build of this version; the tab and **Settings ▸ Machines** show the steps. Flint installs nothing for you. |
| The machine refused this window | The daemon was started without `--allow-desktop`, or something on the machine that is not your own ssh login started the connection. |
| Flint on the machine and this Flint cannot talk | Update the older one: the message names both protocol versions. |

## What is not remote yet

- Files, the editor, search, git, language servers and debugging of the remote folder. Paths in a remote transcript or run are shown, never opened.
- Opening a folder the daemon has not opened, trusting a folder, or changing the approval policy from the desktop: do these on the machine.
- Continue anyway, pause and resume, schedules, pull requests, the project board and usage for a remote workspace.
- Desktop notifications when a remote run waits at a gate.
- macOS and Windows machines: the headless daemon is Linux only.
