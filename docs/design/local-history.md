# Local file history

Flint keeps earlier versions of the project's files on this computer, so you can get back what an agent, a tool or
you yourself overwrote before a commit. Git covers what was committed; the editor's undo covers what was typed in an
open tab. Local history covers the rest: an agent rewrote a file twice, a `git checkout -- .` in a terminal, a deleted
notes file nobody had added yet.

Code: the store is `internal/filehistory`, the recorder, settings and `flint file …` are
`internal/features/localhistory`, the view is `frontend/src/features/localhistory`.

## What is recorded

A version is the text of a file after a change, with when it was, and what made it as far as Flint knows. A version is
added when the text differs from the last recorded one:

- **Flint's own writes**: a save, a new file, a rename, Replace in Files, a refactoring's edits to closed files, a
  rollback, a restore. The text before the write is read first, so it is kept even when Flint had never seen it.
- **Changes from outside**: agents, terminals, other programs, as the existing file watcher reports them. Nothing else
  is watched and nothing is polled.
- **What was there before the first change.** For a file without a history that is the version in `HEAD`, read from git
  when the change is seen (nothing is copied for files nobody touches). Files that are modified or untracked when a
  folder is opened exist nowhere in git, so those are recorded then, in the background. In a folder that is not a git
  repository the first 2,000 files are.
- **Deletions**: the last text and the fact that the file was deleted. A rename made in Flint is one history; a rename
  made elsewhere is a deletion and a new file.

The recorder is one goroutine that settles for a second, waits while git holds `index.lock` (a checkout or a rebase in
progress), and takes at most 2,000 files from one batch. Edits that follow each other within that second are one
version.

### What made a change

Flint writes down only what it observed:

| Shown | When |
| --- | --- |
| You: saved, renamed, replaced … | Flint wrote the file for the window |
| *Agent*, with its chat | a chat's own edit tool call named this file, was running or ended in the last seconds, and the text it wrote is in the file |
| Outside Flint | everything else. If a chat was busy in the folder, it says so ("while *Agent* was working"), and no more: a command it ran and a command in a terminal look the same |
| Last commit, When Flint opened the folder | the version from before the first recorded change |

### What is left out

Files over the size limit, binary files, files git ignores, symbolic links, `.git`, dependency and build folders
(`internal/depdirs`), the folders in `watchExclude`, Flint's own configuration folder, and files whose names say they
hold credentials (`redact.SecretFile`: `.env`, keys, credential files). When git cannot say what is ignored (it is not
installed, or refuses the repository), nothing of that repository is recorded.

## Storage

`<Flint's configuration folder>/file-history/`, folders 0700 and files 0600, never in the project:

- `blobs/<2 hex>/<sha256>`: a text, compressed, once however many versions and files share it. The hash is checked on
  every read, so a file cut off by a power loss is reported as damaged, never shown as a version.
- `files/<hash of the path>.jsonl`: one line per version, appended with one write. A torn last line is skipped.
- `lock`: held (flock, LockFileEx) while a process appends or cleans up. The system releases it when a process dies.
  Several Flint processes on one configuration folder (a window and `flint serve`) can record at once.

Losing the last seconds in a power loss is accepted: saves are not slowed down by an fsync for the history.

**Limits** (settings `localHistory`): 14 days, 100 versions of a file, 500 MB in all, files up to 1 MB. A version's age
counts from when it was replaced, so the text a file had for a month is still there for 14 days after it changed. The
cleanup runs shortly after start, every hour, and when 32 MB were added since; over the total it drops what was
replaced longest ago.

## Restoring

Restoring is an ordinary edit. The file opens in the editor, the change is one undo step, and it is saved like any other
edit, so it becomes a version itself and nothing is lost by it. With unsaved edits in that file Flint asks first. One
changed block can be put back with the arrow next to it. A deleted file is written back only where no file is.

`flint file history`, `show`, `deleted`, `restore` and `clear` do the same from a terminal. `restore` writes to disk
(the editor reloads, or shows its usual "changed on disk" question if the tab has unsaved edits) and records the text
it replaces first.

## Decisions

- **Restricted Mode**: local history works. It reads files as text and runs nothing of the project; git runs hardened as
  everywhere in such a folder. An agent's `flint file restore` is refused there, like every other agent action.
- **Agents**: chats Flint started may read the history of files (they can read the files) and may not restore or clear.
  An agent outside Flint may restore after your yes to that call, and never clear.
- **Agent task worktrees**: recorded only when opened as a workspace folder. Flint does not watch them otherwise; a task
  has its own branch, and its changes are reviewed against its base.
- **Remote files**: left out. The versions would hold another machine's files on this one.
- **On by default**, because it is of use only if it was on before the accident. Everything stays on this computer; it
  can be switched off and cleared in Settings.
- **No extra index.** Listing deleted files reads the version lists of the folder. The size limit bounds them.

## Left out

Labels ("before refactoring"), a history of whole folders at a point in time, a search in old versions, and unsaved text
(the editor already restores unsaved buffers).
