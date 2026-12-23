# Local history

Flint keeps earlier versions of your project's files on this computer, so you can get back what an agent, a tool or you yourself overwrote before a commit. Git covers what you committed and the editor's undo covers what you typed in an open tab; local history covers the rest.

## See what a file looked like

Right-click a file in the file tree or in the editor and choose **Show Local History**, or run "Show Local History" from the command palette. The tab lists the versions, newest first, with what made each one:

| Row | Meaning |
|---|---|
| You saved it, You renamed the file, Replace in Files, … | Flint wrote the file for you |
| claude edited it, with the agent task's title | The agent's own edit tool named this file, and the text it wrote is in it |
| Changed outside Flint | Anything else: a terminal, another program, a command an agent ran. If a chat was busy in the folder, the row says "while claude was working", and no more: Flint can't tell the two apart |
| Last commit, When Flint opened the folder | The text from before the first change Flint saw |

Below the list, the selected version is on the left and the file as it is now on the right, unsaved edits included. Point at a row to see the time to the second and the size.

## Restore

- **Restore** puts the whole version back.
- The arrow `→` next to a change puts back only those lines.

Both are ordinary edits in the file's editor: `⌘Z` in the file undoes them, and they are saved right away. What they replace is in the history too. If the file has unsaved edits, **Restore** asks first.

## Get a deleted file back

Run "Show Deleted Files" from the command palette, or right-click a folder in the file tree and choose **Show Local History**. The tab lists the folder's deleted files that Flint saw go; select one to read it and click **Restore**. Flint never writes over a file that is there again.

## What is kept, and for how long

By default 14 days, 100 versions of a file and 500 MB in all; files over 1 MB are left out. A version's age counts from when it was *replaced*. Changes within about a second of each other are one version. Change the limits, switch local history off or clear it in **Settings ▸ Local History**, or with the [`localHistory`](../reference/settings.md#localhistory) setting.

Never recorded:

- binary files, symbolic links and files git ignores;
- files whose names say they hold credentials (`.env`, private keys, credential files);
- dependency and build folders, and the folders excluded from [file watching](settings.md#file-watching);
- files on [remote machines](../how-to/work-on-a-remote-machine.md);
- the worktree of an [agent task](ai-agents.md#agent-tasks-agents-in-parallel), unless you open it as a folder.

Changes made while Flint was closed are noticed when you open the folder again, as one version.

The versions are in [Flint's data folder](../reference/files-and-data.md), readable only by your user, never in your repository, and never sent anywhere. A credential you typed into an ordinary source file is in its versions too; **Clear…** deletes them all.

To take back everything an agent did since one of your messages at once, use [Go Back to Here…](ai-agents.md#go-back-to-an-earlier-message) in its chat.

Local history also works in [Restricted Mode](restricted-mode.md): it reads files as text and runs nothing from the folder.

## From the command line

```sh
flint file history src/cart.go
flint file show src/cart.go <version>
flint file restore src/cart.go <version>
flint file deleted
```

See [Command line](../reference/cli.md#files).
