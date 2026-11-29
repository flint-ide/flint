# Terminals

Flint's terminals are real terminals: each one runs your login shell in a pseudo-terminal, with your `PATH`, aliases and prompt, rendered with WebGL. This guide explains how they fit into the tab area, how they connect to the agent, and how they come back after a restart.

## Opening terminals

| How | Where the terminal starts |
|---|---|
| `⌘J` | Toggles between the terminal and your last file; opens a terminal if there is none |
| `⇧⌘T`, or `+` ▸ **Terminal** | A new terminal in the active tab's folder |
| File tree ▸ **Open in Terminal** | In the selected folder |
| An extension's command or panel | Whatever the extension starts, such as a container's log, a login, or a shell as an AWS profile or in a Kubernetes context (see [AWS](aws.md), [Kubernetes](kubernetes.md) and [Docker](docker.md)) |

With several folders in the window, the `+` menu has a section per folder so you can choose where the terminal starts.

A terminal can also run on another computer over your own SSH (**Settings ▸ Machines**, then **New Terminal on Machine…**). To drive that machine's workflow runs, agent tasks and agent chats too, see [Work on a remote machine](../how-to/work-on-a-remote-machine.md).

## Tab names

A terminal tab is named after its current directory, or after the program running in it. A terminal an extension opens keeps the title it was given, for example the AWS Profiles extension's `aws:<profile>`.

## Working in the terminal

- `⌘`-click a `path:line` (for example in compiler or agent output) to open the file at that line. The file opens next to the terminal, and `⌘[` brings you back.
- URLs are clickable, including ones wrapped over several lines.
- `⌘K` clears the screen (outside a terminal, `⌘K` opens the Commit panel).
- `⇧↵` inserts a new line in `claude` and `codex` prompts.
- Right-click selected text for **Copy** and **Send to agent**.

## Sending output to the agent

Select output and press `⌘L`, or right-click ▸ **Send to agent**. The text goes to the agent chat of the terminal's folder as a code block, in the draft, so you can add a question before sending. See [AI agents](ai-agents.md#giving-the-agent-context).

## Running agents in a terminal

You can run `claude` or `codex` interactively in a terminal tab, exactly as in any other terminal. Flint's own [agent chat](ai-agents.md) is an alternative that adds tool call diffs, the plan and the changed-files list.

## Terminals after a restart

Terminals are saved with the window's session. After a restart, each terminal starts a new shell in its last directory (it follows `cd`), with its last ~400 lines of output shown dimmed above the new prompt. Full-screen programs, such as the interactive claude interface, are not saved.

Before a session is saved, Flint removes credentials it recognizes from the terminal output. The session file is readable only by your user.

## Restricted Mode

In a folder you haven't trusted, Flint doesn't start a terminal automatically, because shell prompts often run `git status` and version-manager hooks that read the folder's configuration. You can still open one yourself. See [Restricted Mode](restricted-mode.md).

## Fonts

Settings ▸ Terminal sets the font family, size and line height for terminals and run consoles. The change applies immediately. See [Settings](settings.md).

## Related

- [Use terminals](../how-to/use-terminals.md)
- [Work on a remote machine](../how-to/work-on-a-remote-machine.md)
