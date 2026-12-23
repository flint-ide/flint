# Going back in an agent chat

An agent went the wrong way three messages ago. At each of the user's messages, **Go Back to Here…** shows what the
files were before that message and brings back the files, the conversation, or both.

Code: `internal/features/rewind` (snapshots, plan, restore, settings, `flint chat back`), the dialog is
`frontend/src/features/rewind`, the copies of a conversation are in `internal/agentsession` (`ForkAt`).

## The files

### What is noted, and when

Every turn has an id. Before the prompt goes to the agent, `App.turnStarting` calls the module, which notes the chat's
folder; after the turn it looks again and writes down what changed.

- **In a git repository** only what differs from `HEAD` is copied: `git status` names the changed and untracked files.
  Everything else is read from the commit when it is needed, so a snapshot of a large clean repository is one
  `git status`. Commits, the index, branches and refs are never written.
- **Elsewhere** all files are listed (up to 20,000) and copied once; the first turns copy for at most 700 ms each, so a
  large folder is covered bit by bit. What had no copy yet is listed as such.
- The texts go to the content-addressed store that local history uses (`filehistory.Blobs`), in a folder of their own:
  local history leaves out binary files and versions within a second of each other, and going back needs exact states.

Measured on a repository of 12,045 files: 26–72 ms before a turn when clean, 240 ms the first time 300 files were new,
42–92 ms after that. Without git: 0.8–0.9 s for the first turns, about 100 ms once everything is copied. A snapshot
that takes over 3 s is given up, and after two in a row the folder is left alone for 10 minutes.

A commit object made with `git write-tree` on a second index was the alternative. It writes into the user's object
store, reads credential files unless each is excluded, runs filters, and does nothing for folders without git.

### Whose change it was

A change belongs to the turn when the file was written while one of the agent's edits or commands ran (waiting for a
permission does not count). Every other change gets a reason, is listed under "Left alone unless you tick them", and is
not touched by default:

| Reason | When |
| --- | --- |
| you | Flint wrote the file for the user during the turn |
| other | another chat worked in the folder at the time |
| unknown | no edit or command of the agent explains it |
| restart | Flint was closed before the turn ended |
| edited | the file is not what the agent left |
| unsaved | the editor has unsaved edits (known to the window only); its buffer is kept |

### Bringing files back

The plan for message N is each file's state before the first change in turn N or later. A pick carries the state the
user saw; the file is read again right before it is written, and one that changed in between stays. All access goes
through `os.Root` of the chat's folder, a path with a symbolic link in it is refused, and so is `.git`. The exec bit
comes back too.

What is replaced is kept first, as a step of the same record. That makes going back undoable, by the same rules: files
changed since then stay.

If the agent committed since, or the branch changed, the dialog says so. History stays, and files that come back are
changes in the working tree.

### What is never kept

Files git ignores, files whose names say that they hold credentials (`redact.SecretFile`), files over the size limit,
symbolic links, submodules and nested repositories, and files behind a git filter such as LFS. When Flint knows that
such a file changed, the dialog lists it with the reason.

## The conversation

The old chat always stays as it is; going back opens another one with the message as its draft. Nothing is sent.

| | What happens |
| --- | --- |
| Claude Code | a copy of the session that ends before the message: `--resume <id> --fork-session --resume-session-at <message>`. The last flag is hidden in the CLI's help; it is `resumeSessionAt` in the Agent SDK. A CLI that does not know the message exits, and Flint says so |
| Codex | `thread/fork` with `lastTurnId`. Older versions ignore the field, so the answer's last turn is compared, and a copy that has more is refused |
| the first message, any agent | a new chat |
| anything else (ACP agents, a turn whose position Flint did not see) | a new chat whose draft quotes the end of the conversation (8,000 characters, redacted). The dialog says that the agent can't go back and knows only the draft. Not ticked by default |

Pictures of the earlier messages are copied for the new chat ([chat-images](chat-images.md)), since each chat deletes its
own when it is closed.

The conversation goes first: when the copy can't be opened, no file is touched.

## Who may do it

The user. There is no MCP tool, the commands refuse agents, and `flint chat back` and `flint chat undo` ask in Flint's
own dialog. While the agent works, going back is off. In Restricted Mode it works,
as saving a file and local history's Restore do: it writes texts the folder had, and runs nothing but git without
hooks.

## Storage and limits

`<Flint's configuration folder>/chat-history/`, folders 0700 and files 0600: `blobs/` and one record per chat in
`chats/`. Settings (`rewind`): on, 14 days, 500 MB in all, files up to 5 MB; at most 100 messages per chat. The oldest go
first. Cleaning up runs hourly and after 32 MB of new texts.

## Known limits

- What commands did in databases, on the network or outside the chat's folder is not undone. The dialog says it.
- A program the user runs in a terminal while a command of the agent runs looks like the agent. The diff is there to
  check.
- What a background command writes after its call ended is "unknown", so it is left alone.
- Empty folders the agent made stay.
- A copy of a Claude conversation is written by the CLI with its first message. If Flint is closed before that, the
  chat starts anew after the restart and says so.
- The command line brings back files only.
- Chats of a remote workspace don't offer it: the calls are not on the list a remote window may make.
