# Remote workspaces, stage (b): the remote folder's files, search and git in the desktop

Status: built. This document is the contract for stage (b); [As built](#as-built) lists where the code differs. Where the code and this text disagree, fix one of them in the same pull request, and mark differences found while building as **as built**.

Stage (a) ([remote-workspaces.md](remote-workspaces.md)) built the channel: the stdio bridge that ssh starts, the token, remote protocol 1 (`internal/remoteproto`), the daemon's session (`internal/remotesession`), the desktop's `remote.DaemonLink` and `RemoteWorkspaceAPI`, and the remote workspace tab. Stage (b) adds the folder's files to that channel. It adds methods to the protocol and changes nothing of stage (a). Its threat model still holds: **a hostile remote must not be able to attack the desktop**, and nothing of the desktop decides for the remote.

Stage (c), remote language servers and debugging, stays out of scope. [Ready for stage (c)](#ready-for-stage-c) says how (b) leaves room for it.

## Problem

A remote workspace shows a folder's runs, tasks and chats, but not its files. To read what an agent changed, fix a line, look for a symbol or commit, the user still needs an ssh session and an editor on the machine. A remote transcript names files that cannot be opened.

## What the user sees

1. **A Remote panel.** While a remote workspace tab is open, the activity bar shows **Remote**. The panel follows the remote workspace of the active tab (a workspace tab or a remote file tab), and otherwise the last one used. Its header reads **`<machine> ▸ <folder>`**, with a picker when several are open. It names the folder's trust: "trusted" or "Restricted Mode on <machine>: commit is off". The workspace tab gets a **Files** button that opens the panel.
2. **Files.** The folder's tree, read one directory at a time, directories first, like the local tree. `.git` is hidden. A symbolic link whose target is outside the folder is shown dimmed with "outside the folder" and does not open. Devices, sockets and pipes are shown dimmed and do not open. The tree has **Refresh**, and it reads again when the panel is shown and when the window regains focus. Not in this stage: creating, renaming, deleting and moving files.
3. **Remote file tabs.** Clicking a file opens it in the editor area as a **remote file tab**. The title is the file name with the machine badge, and the tooltip is `<machine> ▸ <folder>/<path>`. The editor is Flint's editor: highlighting by file name, find and replace in the file, the keymap, vim mode, theme and fonts. Language-server features, run and test gutters, breakpoints, blame, the git gutter, AI completions and inline edit are not there ([Remote documents are their own kind](#remote-documents-are-their-own-kind)).
   - **Save** (⌘S, Save All, autosave on blur when `autoSave` is on) writes the file on the machine.
   - **Too large.** A file over 512 KiB opens **read-only**, showing its first 512 KiB, with the notice "Read-only: <size> is more than a remote workspace can edit (512 KiB). The first 512 KiB are shown."
   - **Binary.** A binary file, or one that is not valid UTF-8, shows "Binary or non-UTF-8 file on <machine>: not shown", as locally.
4. **Conflicts.** A file that changed on the machine since it was opened is never overwritten without the user's say:
   - When the tab becomes active or the window regains focus, the tab asks the machine for the file's version. A clean buffer whose file changed is reloaded in place. A dirty buffer gets a bar: "Changed on <machine> since you opened it", with **Compare**, **Reload** (discards your edits, after a confirmation) and **Overwrite**.
   - A save always sends the version the buffer is based on. When the file changed meanwhile, the machine refuses the write and the tab shows the same bar. **Overwrite** saves again against the version the machine reported, so a third change in between is caught too.
   - **Compare** opens a read-only diff: the machine's current text against the buffer.
5. **Search.** The Remote panel's **Search** section has the local search's fields: query, regex, case, whole word, include and exclude globs. Results stream in as the machine finds them, grouped by file. Clicking a match opens the remote file at that line. A search stops at 2,000 matches, at 4 MiB of results or after 30 seconds, and says so ("first 2,000 matches"). A new search cancels the one that runs. Replace is not in this stage.
6. **Changes (git).** The **Changes** section shows the Commit panel's parts for the remote folder: the branch, the changed files grouped as in the Commit panel, an include checkbox per file and group, the commit message box and **Commit**.
   - Clicking a file opens a read-only diff, HEAD against the file on the machine.
   - Including a file is the Commit panel's staging: the included paths are `git add`ed when you commit, and only they are committed (`git.Repo.Commit`, as locally).
   - **Commit** is disabled in Restricted Mode, with the reason. A commit runs the repository's hooks on the machine, and an untrusted folder runs nothing of the repository's.
   - The section reads the status again when it is shown, after a save or a commit, when the window regains focus, and on **Refresh**.
   - Not in this stage: amend, rollback, push, pull, branches and stashes.
7. **A dropped connection** shows in the tabs the way stage (a) shows it. Remote file tabs keep their buffers and stay editable. Save fails with "Not connected to <machine>: your edits are kept in this tab", and nothing is queued. After the reconnect, the next save checks the version as usual.
8. **Restored windows.** A remote file tab is saved in the session snapshot by its address only: machine, folder and path. It restores as "Not connected" with **Connect**, as the workspace tab does. No ssh runs before the user asks. File contents from the machine are never written to the local disk.
9. **Closing and quitting** with unsaved remote edits asks, like a local file. A save that fails (not connected, a conflict) keeps the tab open and cancels the quit.
10. **An older daemon.** A daemon of protocol 1 that does not list the stage (b) methods in hello still works for runs, tasks and chats. The Remote panel says "Flint on <machine> is too old to show its files: update it", with the install steps.

## Decisions

- **New methods, not command lines.** Stage (a)'s rule was "the protocol is the command line", because every action of its tab is a workflow, task or chat action that the `flint` command has. Files, search and git are different. A person or an agent on the machine already has the files, `git` and `rg` there, so a `flint` command would add nothing. So stage (b) adds JSON-RPC methods (`fs.*`, `search`, `git.*`) to remote protocol 1, as stage (a)'s "What (b) and (c) add" planned. **Trade-off against principle 4** ("anything a panel can do, the command line can do"): these panels only reach what the machine's own tools already do, so there is no capability a command line would lack.
- **Additive within protocol 1.** `remote.hello`'s reply gains `methods`, the list of stage (b) methods the daemon serves. An older daemon omits it, and the desktop then offers no Remote panel for that machine. `remoteproto.Protocol` stays 1.
- **Paths are relative to a hello folder, and the daemon resolves them.** Every method takes `{folder, path}`: `folder` is exactly one of the hello folders, and `path` is a slash-separated path relative to it (`""` is the folder itself). The desktop never sends or receives an absolute remote path beyond the folder it already knows. Both sides check the shape of the path. The daemon then resolves it inside the folder through an `os.Root`, so no symbolic link, `..` or race can lead outside ([Path rules](#path-rules)).
- **Small bounded messages, not streams of bytes.** A file travels in one message, base64-encoded, which makes its size exact: 512 KiB of file is about 683 KiB of JSON, under the 1 MiB message limit of stage (a), which stays. Bigger files are shown read-only (their first 512 KiB). Chunked transfer is in "Not yet". This keeps the daemon stateless between requests: there are no upload handles and no partial files.
- **The version is a content hash.** `version` is `sha256:<64 hex digits>` of the file's bytes. It does not depend on modification times or their granularity, and the daemon compares it right before it writes.
- **Remote documents are their own kind of tab, not a path with a prefix.** A local document is a `file` tab with an absolute path, and every local feature hangs off that kind. A remote document is a `remote-file` tab with `{machine, folder, path}` and a URI `flint-remote://<machine>/<folder-index>/<path>` as its id. It is shown by its own view, which has none of the path-bound hooks. So no local feature can see it by accident, and Go refuses such a URI wherever a local path is expected ([Remote documents are their own kind](#remote-documents-are-their-own-kind)).
- **The Remote panel, with the local panels' parts.** The Files, Search and Commit sidebar panels stay local. The Remote panel reuses their presentational parts: the tree rows, the search result list and the Commit panel's change list and commit box. Those parts are factored out of `CommitPanel.tsx`, `SearchPanel.tsx` and `FileTree.tsx` into components that take props, so the local panels and the remote one draw the same UI. The local stores get no remote mode.
- **The remote decides trust.** Reading, listing, searching, `git status` and `git show` run in Restricted Mode, whatever the folder's trust (`git.Repo.Restricted`): hooks are off, the filters, textconv and fsmonitor of the repository's own configuration are switched off, and git never recurses into a submodule (`--ignore-submodules=all`, `submodule.recurse=false`, `diff.submodule=short`), because a submodule's own configuration (`.git/modules/<name>/config`) can define a filter that its `.gitattributes` select and that no override of the top repository reaches. A filter from the user's global configuration (git-lfs) still runs: it is the user's, not the repository's. Writing a file runs nothing either, so it is allowed as in a local untrusted folder. `git.commit` can run hooks, so it is **refused** in a folder in Restricted Mode on the machine. That is stricter than local, where a commit in Restricted Mode runs with `core.hooksPath=/dev/null`. A commit without hooks would silently skip the repository's checks (`pre-commit`, `commit-msg`) on a machine the user does not see. Refusing says plainly what to do instead: trust the folder on the machine. Stage (a) refuses runs and tasks there for the same reason. Trust is read from the daemon on every call.
- **Git only where the folder is the repository.** `git.*` serves a folder whose repository top level (`git rev-parse --show-toplevel`, resolved) is the folder itself. A folder inside a larger repository would show and commit paths outside the folder, so the Changes section then says "<folder> is not the top folder of a git repository on <machine>". Nested repositories are not shown.
- **No new settings and no new stored files.** The limits are security constants in `remoteproto`. The session snapshot gains the remote file tab's address, and nothing else is stored on either side. The daemon writes only the file a save names, and git writes only for a commit.

## Protocol additions (remote protocol 1)

`internal/remoteproto` gains the method names, the types, the limits, the path rules and the checked decoders. The daemon serves the methods only after hello, and only those in `remoteproto.Methods`. Every other method is "method not found", as today.

| Method (desktop → daemon) | Params | Result |
|---|---|---|
| `fs.list` | `{folder, path}` | `{entries: [{name, kind, size}], truncated}`; `kind` is `file`, `dir`, `outside` or `other` |
| `fs.stat` | `{folder, path}` | `{kind, size, mtime, version?}`; `version` only for a regular file of at most `MaxEdit` |
| `fs.read` | `{folder, path}` | `{data, size, version?, binary, truncated}`; `data` is base64 of at most `MaxEdit` bytes, `version` only when not truncated |
| `fs.write` | `{folder, path, data, expect}` | `{version, size}` |
| `search` | `{folder, token, query, regex, caseSensitive, wholeWord, include, exclude, maxResults}` | `{matches, files, truncated, engine, elapsedMs}` (the summary) |
| `git.status` | `{folder}` | `{branch, head, upstream, ahead, behind, operation, files: [{path, origPath, kind, index, worktree}], truncated}` |
| `git.show` | `{folder, rev, path}` | as `fs.read`, without `version`; `rev` is `HEAD` or `:` (the index) |
| `git.commit` | `{folder, message, paths}` | `{hash}` |

| Notification (daemon → desktop) | Params |
|---|---|
| `search.batch` | `{token, matches: [{path, line, text, ranges: [{start, end}]}]}`, sent only while that `search` request is in flight |

**Errors.** Refusals are JSON-RPC errors with codes of `remoteproto`. The desktop maps them to sentences and never shows the remote's own message without cleaning and bounding it.
- `CodeConflict` (-32010): `fs.write`'s `expect` is not the file's version. `data` is `{version, size}` of the file now.
- `CodeRefused` (-32011): outside the folder, not a regular file, inside `.git`, the file is read-only on the machine, Restricted Mode (for `git.commit`), or not a repository's top folder.
- `CodeTooLarge` (-32012): a write over `MaxEdit`, or a write to a file that is now over `MaxEdit`.

**Limits** (constants in `remoteproto`, beside stage (a)'s):

| Constant | Value | What it bounds |
|---|---|---|
| `MaxEdit` | 512 KiB | a file's bytes in one `fs.read`, `fs.write` or `git.show` |
| `MaxEntries` | 5,000 | entries of one `fs.list`; more sets `truncated` |
| `MaxPath` | 4,096 bytes, 255 bytes per name, 128 names deep | a relative path |
| `MaxSearchResults` | 2,000 matches | one search |
| `MaxSearchBytes` | 4 MiB | the match data of one search |
| `SearchWait` | 30 s | one search |
| `MaxBatch` | 200 matches or 256 KiB | one `search.batch` |
| `MaxQuery` | 1,000 bytes | the query |
| `MaxGlobs` | 1,000 bytes and 32 globs | each of include and exclude |
| `MaxStatusFiles` | 5,000 | entries of `git.status`; more sets `truncated` |
| `MaxCommitPaths` | 1,000 | paths of a commit |
| commit message | `cli.MaxText` (64 KiB) | the message |
| `CommitWait` | 3 minutes | `git.commit`, hooks included |
| `ReadWait` | 30 s | every other method |

Stage (a)'s limits are unchanged: 1 MiB per message, 4 requests in flight per session, 4 sessions per daemon. Every stage (b) request takes one of the in-flight places. A search holds its place until it ends, and the desktop runs at most one search per machine. Stage (b) methods are never interactive: the daemon sends no `ui.confirm` from them (`remotesession`'s `inCall` counts only `remote.cli` calls), and the desktop answers no to a `ui.confirm` that comes while only stage (b) calls are in flight. That is stage (a)'s question binding, unchanged.

### Path rules

`remoteproto.CheckPath(path)` is pure, used by both sides and tested as a table. A path is refused when:
- it is absolute (`/x`), has a drive letter (`C:`, `c:/x`), starts with `\\` or `//`, or contains a backslash anywhere. Windows-style paths are refused outright, not translated, so a Linux file name containing a backslash cannot be opened (it is listed, dimmed);
- it has an empty, `.` or `..` element, or a trailing slash;
- it contains NUL, a control character or a bidi control, or is not valid UTF-8;
- it is over `MaxPath`;
- any element is `.git` (compared without case). The repository's internals are not files of the folder; hooks and configuration live there.

On the daemon, `internal/remotefs` (below) then:
1. Opens the hello folder as an `os.Root`. That folder must still be a directory and must still resolve to the path it had at hello.
2. `Stat`s the path through the root. `os.Root` follows a symbolic link only while it stays inside the root, so a link that leads out is an error. `fs.list` shows such a link as `outside`, and every other method refuses it.
3. For `fs.read`, `fs.write` and `git.show` of a work-tree file, refuses anything that is not a regular file: devices, FIFOs, sockets and directories. Then it opens with `O_RDONLY|O_NONBLOCK|O_NOCTTY` through the root, so a FIFO swapped in after the stat cannot block. It `Fstat`s the open file and refuses it unless it is the same regular file (device and inode) as the stat.
4. Reads at most `MaxEdit + 1` bytes, so `size` comes from the stat and `truncated` from the read.

**Writes** (`fs.write`):
1. The target must exist and be a regular file, at most `MaxEdit`, and writable by the user (`mode & 0200`). Creating files is not in this stage.
2. A path that is a symbolic link is resolved inside the root (`Root.Readlink`, at most 8 links, each step checked with `CheckPath` and kept inside), and the link's target is written, as the local editor does. A link out of the folder is refused.
3. The daemon opens the file's directory as a root of its own, one name at a time from the folder: each name must be a directory, not a link and not `.git`, and the directory opened (`Fstat`) must be the one `Lstat` saw. Everything after goes through that handle by the file's base name, so a directory swapped for a link (to `.git/hooks`, say) after the path was resolved cannot redirect the save. It opens the file there again (a regular file, not a link) and reads it, and compares `sha256` with `expect`. A mismatch is `CodeConflict`.
   The saves of one file (by its absolute resolved path) are serialised in the whole daemon, across sessions, from this check to the rename: of two saves based on the same version, exactly one succeeds and the other gets `CodeConflict`.
4. It writes the new bytes to a temporary file in that directory through its handle (`.flint-save-<random>`, `O_CREATE|O_EXCL`, mode of the old file), syncs it, and renames it over the target with `Root.Rename`. A failure removes the temporary file.
5. **Unlike the local editor, a hard-linked file is not written in place.** The rename replaces the link, so a hard link inside the folder to a file outside (one an agent could have made) never carries a write out.
6. Between the hash check and the rename, another program on the machine (not another Flint save) can still change the file, and a directory moved meanwhile carries the save with it. That window is a few system calls; the rename never mixes the two contents.

## The daemon side

- **`internal/remotefs`** (new, no imports from package main, tested on Linux and macOS) serves the stage (b) methods for a set of folders, given `Trusted func(folder string) bool`:
  - `List`, `Stat`, `Read`, `Write` implement [Path rules](#path-rules) over `os.Root`. `List` hides `.git` and drops entries whose names fail `CheckPath`'s element rules (counted, with a note in the result).
  - `Search` runs `internal/search.Run` with `Root` set to the folder and the options bounded. ripgrep runs with its fixed arguments: `--json`, no `--follow`, no `--pre`, and globs as separate `--glob` values. The Go fallback walks without following links. Matches are cut by `search`'s own 400-rune preview and grouped into `search.batch` notifications of at most `MaxBatch`. The search stops at `MaxSearchResults`, `MaxSearchBytes` or `SearchWait`, or when the desktop cancels the request (`$/cancelRequest` ends its context).
  - `GitStatus`, `GitShow` and `GitCommit` use `internal/git` (`Repo.Status`, `Repo.FileAt`, `Repo.Commit`) in the folder, after checking that the repository's top level is the folder. Every git call keeps `internal/git`'s safety: the repository's filters, textconv and fsmonitor are off, status, diff, log and show get `--ignore-submodules` (`all` in Restricted Mode, else `dirty`, which shows a moved submodule from its refs without running git in it), `GitStatus` and `GitShow` run as in Restricted Mode (`Repo.Restricted`: `core.hooksPath=/dev/null`, `submodule.recurse=false`, `diff.ignoreSubmodules=all`) and so does every call in a folder in Restricted Mode (`git.Untrusted`), `git.Guard` applies, `GIT_TERMINAL_PROMPT=0` is set, and the message goes on stdin. `GitCommit` is refused unless `Trusted(folder)`. Its paths go after `--`, each one checked by `CheckPath`.
- **`internal/remotesession`**:
  - `Config` gains `Files` (an interface that `remotefs` implements; nil serves no stage (b) method and lists no `methods` in hello).
  - `Request` dispatches the new methods after hello: strict decoding (unknown fields refused), the folder check against the hello folders and `CheckPath`, then `Files`.
  - It sends `search.batch` notifications on the session's connection for a search that is in flight, and none after the request has returned.
  - It logs each call: method, a result kind (`ok`, `conflict`, `refused`, `too large`, `error`) and the time. It never logs contents, queries, messages or paths.
- **`remote_headless.go`**: `remoteOptions` passes `remotefs.New(remotefs.Config{Trusted: a.isTrusted})` as `Files`. Nothing else of the daemon changes. Its folders, trust and `--allow-desktop` are as in stage (a).

## The desktop side

- **`internal/remote`**:
  - `DaemonLink` gains `Request(ctx, method, params, result)`, a non-interactive call that takes a read slot as `Call` does and maps JSON-RPC errors to `*remoteproto.Refusal{Code, Data}`.
  - It also gains `Search(ctx, params, onBatch)`: one search per link, a fresh `token` (16 random bytes, hex), and `search.batch` notifications routed to `onBatch` by token. A batch with an unknown or finished token, or one past the bounds, is dropped. The desktop counts matches and bytes itself and cancels the request when the remote sends more than the limits.
  - `Hello` exposes `Methods`, and `HasFiles()` reports that every stage (b) method is listed.
- **`api_remote_workspace_files.go`** (package main, beside `api_remote_workspace.go`) adds narrow bindings to `RemoteWorkspaceAPI`. Each binding checks `machine` against the settings, `folder` against hello and `path` with `CheckPath`, bounds its texts, and builds its params in Go:
  - `ListDir(machine, folder, path) ([]RemoteEntry, error)`
  - `StatFile(machine, folder, path) (RemoteStat, error)`
  - `ReadFile(machine, folder, path) (RemoteFile, error)`. `RemoteFile` is `{path, content, size, version, binary, readOnly, truncated}`. The base64 is decoded here, and the bytes are checked again on the desktop: NUL or invalid UTF-8 makes it binary, whatever the remote said. A truncated text is cut at a UTF-8 boundary.
  - `WriteFile(machine, folder, path, content, expect) (RemoteSaved, error)`. `content` must be at most `MaxEdit` bytes and `expect` must match the version pattern. A conflict is the error `remote-changed: <version>`, which the frontend recognises as stage (a)'s errors use prefixes (`settings-changed:`).
  - `StartSearch(machine, folder, id, opts)` and `CancelSearch(machine)`. Results arrive as `remote:search` `{machine, id, matches}` and `remote:search-done` `{machine, id, summary, error}`, like the local `search:batch`.
  - `GitStatus(machine, folder)`, `GitShow(machine, folder, path)` (HEAD only from the UI), `GitCommit(machine, folder, message, paths)`.
- **Replies are checked** (`remoteproto`'s decoders, as in stage (a)):
  - sizes are bounded, and `data` must be valid base64 within `MaxEdit`;
  - the version must match its pattern;
  - every path or entry name must pass `CheckPath`, and invalid entries are dropped and counted;
  - kinds and git states must be from the known lists;
  - every match's ranges must lie inside its text, and a line number must be positive;
  - branch names and messages are cleaned (`cli.Clean`) and bounded.

  A reply that does not decode is stage (a)'s "answered something this Flint does not understand".
- **Logs**: method, machine, result kind. Never contents, queries, commit messages or paths (they may be personal), as stage (a) logs ids and no texts.

## Remote documents are their own kind

- **`lib/remoteUri.ts`** (pure, `node:test`) builds and parses `flint-remote://<machine>/<folder-index>/<path>`. `folder-index` is the folder's place in the machine's hello list, and each path element is percent-encoded. `isRemoteUri(s)` and `toAddress(uri)` return `{machine, folder, path}`, or nothing for anything else.
- **`store/editor.ts`** gains `RemoteFileTab {id: 'remote-file:' + uri, kind: 'remote-file', machine, folder, path, title, dirty}` and `openRemoteFile(address, line?)`. `EditorArea.tsx` renders it with `components/editor/RemoteFileView.tsx`.
- **`RemoteFileView`** builds its editor from the base extensions that `FileView` uses (theme, keymap, language by file name, find, vim), factored out of `FileView` into `components/editor/baseExtensions.ts`. It adds only the save chain, the read-only state for truncated files, the conflict bar and the version check on focus. It imports nothing of LSP, run, debug, test, blame, git gutter, the HTTP client, editor AI, extension decorations or the MCP editor context.
- **What never acts on a remote document**, and why:
  - local language servers would open a path of this machine;
  - run configurations, the test and main gutters and breakpoints would run code here;
  - terminals would start here;
  - the HTTP client would send a request from this machine, built from the remote's text;
  - inline completions and inline edit would send the remote's text to a provider without a preview;
  - extensions' document hooks see only trusted local roots;
  - the MCP editor snapshot would give the remote's text to a local agent;
  - **Reveal in Finder**, **Copy Path** and **Open in Terminal** name local paths.

  `lib/editorKinds.ts` (pure) states this as data: for each tab kind, the set of path-bound features it gets. `file` gets all of them and `remote-file` gets none. `FileView` and the commands that act on "the active file" (`activeFilePath()` in `store/gitHistory.ts`, which already returns only `file` tabs) use it, so a later feature that forgets a remote tab gets nothing, not the wrong thing.
- **Go refuses a remote URI where a local path is expected**, as a second line of defence. `LSPAPI.Open`/`Change`/`Close`/`Saved`, `TerminalAPI.Start`'s folder, `RunAPI.Configs`/`Start`'s root, `WorkspaceAPI.ReadFile`/`WriteFile`/`ListDir`, `GitAPI`'s directories and `EditorContextAPI.Update`'s entries refuse or drop any path that is not absolute or that starts with `flint-remote:`. Most of them already require an absolute path; the check is made explicit in one helper (`localPath`), with a test per binding.
- **Diffs.** `DiffView`'s loading moves into a loader function. The local loader is the current `Git.FileAt` plus `Workspace.ReadFile`. The remote loader is `RemoteWorkspaceAPI.GitShow` plus `ReadFile`, or a buffer for **Compare**. The two texts are compared by `DiffAPI.Compare` in Go, as locally; they are data. A side that is binary or truncated shows "too large or binary to compare".

## Frontend

- **`lib/remoteFiles.ts`** (pure, `node:test`):
  - the tree's state per workspace: expanded directories, children, and a bound of 500 loaded directories, the least recently opened dropped first;
  - the conflict decision. It takes the buffer's base version, the version the machine reports and whether the buffer is dirty, and returns `same`, `reload in place`, `ask` or `gone`. A file deleted on the machine is `gone`, and the tab says "Deleted on <machine>", keeps the buffer and refuses to save;
  - the save outcome for each error: conflict, not connected, too large, refused;
  - the read-only notice;
  - the merging of search batches by id, bounded by `MaxSearchResults`.
- **`features/remoteworkspace/`** gains:
  - the **Remote** panel, contributed through `contribute('core:remote-workspace', …)` with `when` "a remote workspace tab is open";
  - its sections `RemoteFiles.tsx`, `RemoteSearch.tsx` and `RemoteChanges.tsx`;
  - the **Files** button in the workspace tab;
  - the **Open Remote File…** command, a path box with completion from listed directories (no fuzzy index of the remote in this stage).
- **Shared presentational parts**, factored out without changing the local panels' behaviour: `components/git/ChangeList.tsx` and `components/git/CommitBox.tsx` from `CommitPanel.tsx`, `components/search/ResultList.tsx` from `SearchPanel.tsx`, and `components/sidebar/TreeRows.tsx` from `FileTree.tsx`. The inclusion logic (`tickedOf`, groups) moves to `lib/commitSelection.ts` (pure) and both stores use it.
- **Session restore** (`store/session.ts`): a `remote-file` tab is saved as `{machine, folder, path}`. A machine no longer in settings restores the tab ended, with "<machine> is no longer in Settings ▸ Machines".
- **Rendering.** File contents go into CodeMirror as text. Names, branch names, match lines and messages are React text nodes. No Markdown preview and no image view of a remote file in this stage, so nothing from the machine is rendered as HTML or loaded as a URL.

## Security

The threat model of stage (a) holds. These points are what stage (b) adds.

- **A hostile remote cannot reach the desktop's files or processes.**
  - Remote data is bounded at every step: the message limit, `MaxEdit`, `MaxEntries`, the search bounds and the status bound. Base64, paths, versions, kinds and ranges are checked on the desktop.
  - It is never executed, never rendered as HTML, never written to the local disk, and never handed to a local language server, terminal, run configuration, HTTP client, extension, completion provider or MCP tool ([Remote documents are their own kind](#remote-documents-are-their-own-kind)).
  - A name it lists cannot become a path on this machine: remote paths only ever travel back to the same daemon, inside the URI scheme.
  - It cannot ask questions through stage (b) calls (the question binding is unchanged).
- **A compromised web view, or a confused desktop, cannot reach outside the folders on the machine.**
  - Every path is checked on the desktop and again on the daemon, then resolved through `os.Root`.
  - `.git` is refused.
  - Devices, FIFOs and sockets are refused, and FIFOs are opened non-blocking.
  - Hard links are replaced, never written through. Links out of the folder are refused.
  - No method takes an absolute path, a revision other than `HEAD` or the index, a git argument, a ripgrep flag or a command line.
- **What the bindings newly allow.** Script injected in the web view could already call `WorkspaceAPI.WriteFile` on this machine. Stage (b) gives it the same reach inside the hello folders on the machine: read, write existing files, commit in trusted folders. It cannot do more than the user can in the Remote panel. Writing a project file that the remote later runs (a workflow in `.flint/`) is the same as for a local folder: nothing runs until a person starts it, and the remote's own consent questions stay on the remote.
- **Restricted Mode on the machine is respected.** Nothing of stage (b) runs repository code: the git safety of `internal/git` applies, hooks are off in Restricted Mode, and `git.commit`, the one operation that runs hooks, is refused there. Search runs `rg` with fixed arguments or Go's walker. Trust is read from the daemon per call and cannot be set from the desktop.
- **The limit of `ViaSSH` from stage (a) applies unchanged.** A process of the same user on the machine that can ssh in can open a session and read or write the folders, which it can already do directly.
- **No new listener, port, process or secret.** The daemon runs `git` and `rg` as it already does for its own features.

## Ready for stage (c)

- **Addressing.** Language servers and debuggers in stage (c) key documents by the same `flint-remote://` URI. The daemon maps it to a `file://` URI on the machine and back, so the desktop never handles absolute remote paths. `lsp.*` and `dap.*` methods join `methods` in hello.
- **The editor.** `lib/editorKinds.ts` gains a `remoteLsp` feature for `remote-file` tabs. `RemoteFileView` then adds an LSP extension whose transport is the link, with the same bounded and checked replies. Local LSP stays impossible for remote tabs.
- **Trust.** The daemon starts a language server or a debugger only in a trusted folder, like the rest of the remote's code-running work.
- **Change notifications.** A watcher on the daemon would add a `files` topic to `remote.changed` (paths relative to the folder, merged, bounded). That replaces the focus-time version checks and tree reads, and is what stage (c)'s `didChangeWatchedFiles` needs.

## Tests

- **`internal/remoteproto`** (tables):
  - `CheckPath` accepts `a`, `a/b.go`, `""` and names with spaces and Unicode letters. It refuses `/etc/passwd`, `../x`, `a/../../x`, `a/./b`, `a//b`, `a/`, `C:\x`, `c:/x`, `\\server\share`, `a\b`, `.git/config`, `x/.GIT/hooks/pre-commit`, NUL, control and bidi characters, invalid UTF-8, a 256-byte name and 129 levels.
  - The decoders refuse oversized `data`, invalid base64, a bad version, an entry named `..`, `a/b` or with a control character, an unknown kind, a match range past its text, and a status path with `..`.
  - `HelloResult.Methods`: present, absent (an older daemon) and partial.
- **`internal/remotefs`** (temporary folders; each case through the public methods):
  - **Path scoping.**
    - Traversal (`../outside`) is refused before any file system call.
    - A symbolic link to a file outside the folder: `List` shows it as `outside`, and `Read`, `Stat` and `Write` refuse it.
    - A link to a directory outside cannot be listed.
    - A link inside the folder is read through, and a save through it writes its target.
    - A link swapped to an outside target between stat and open is refused (`os.Root`).
    - Absolute and Windows-style paths are refused.
    - A FIFO (`mkfifo`, unix) is refused by `Read` and `Write` without blocking. `/dev/null` reached through an in-folder link is refused.
    - `.git` is hidden by `List` and refused by every method.
    - A hard link to an outside file is replaced on save, and the outside file is unchanged.
  - **Size limits.** A file of `MaxEdit` bytes reads whole with a version; `MaxEdit+1` reads truncated with no version. A write of `MaxEdit+1` bytes is refused, and so is a write over a file that has grown past `MaxEdit`. A directory of `MaxEntries+1` entries lists truncated. Binary detection works on NUL and on invalid UTF-8.
  - **Writes.** The right `expect` writes and returns the new version. **A stale `expect` is refused with `CodeConflict`** and the current version, and the file is unchanged. A file without write permission is refused. A missing file is refused (no creation). No `.flint-save-*` file is left after a success or a failure. The mode is kept.
  - **Search.** Matches are found with ripgrep and with the fallback. The search stops at `MaxSearchResults` with `truncated`, and at `MaxSearchBytes` on long lines. No batch is over `MaxBatch`. Cancelling the context stops `rg` (no process left). A match behind a link out of the folder is not found. An include glob starting with `-` is a glob, not a flag.
  - **Git.**
    - Status, show and commit work in a trusted repository whose top is the folder.
    - **In an untrusted folder `GitCommit` is refused and no commit is made**, while `GitStatus` and `GitShow` work.
    - A hook in `.git/hooks/pre-commit` that writes a marker runs only in the trusted case. In the untrusted case it does not run, and the commit is refused anyway.
    - A folder inside a larger repository is refused for every git method.
    - Commit paths with `..` or `.git` are refused.
- **`internal/remotesession`** (over `net.Pipe`):
  - The new methods are refused before hello and for a folder not in hello, and unknown fields are refused.
  - With `Files` nil, hello lists no `methods` and the methods are "not found".
  - `search.batch` is sent only while its request is in flight.
  - A stage (b) call counts toward the four in flight.
  - The daemon never sends `ui.confirm` from a stage (b) method.
- **`internal/remote`** (fake daemon):
  - `Request` maps the error codes.
  - `Search` routes batches by token, drops unknown tokens and late batches, and cancels a remote that floods past the bounds, with a bounded number of events.
  - A `ui.confirm` while only an `fs.read` is in flight is answered no without a dialog.
  - Hello without `methods` makes `HasFiles()` false.
- **Package main** (`api_remote_workspace_files_test.go`): every binding refuses a machine that is not configured, a folder that is not in hello, a bad path and oversized content or message before anything is sent. A remote reply whose content is not valid UTF-8 comes back as binary.
- **The desktop never routes a remote document to local features:**
  - **Go:** `LSPAPI.Open`/`Change`/`Saved`, `TerminalAPI.Start`, `RunAPI.Configs`/`Start`, `WorkspaceAPI.ReadFile`/`WriteFile`/`ListDir`, `GitAPI.Status` and `EditorContextAPI.Update` refuse or drop a `flint-remote://` path, and no language server, shell or process is started.
  - **Frontend** (`node:test`):
    - `lib/editorKinds.ts` gives `remote-file` no path-bound feature.
    - `activeFilePath()`, `rootFor()` and `lib/editorContext.ts`'s snapshot ignore a remote tab.
    - `lib/remoteUri.ts` round-trips, and refuses malformed URIs and a URI used as a local path (`rootOf` of local roots gives nothing).
- **End to end** (package main, headless tag, `make test-headless`, stage (a)'s rig: the real daemon side, the fake ssh running the test binary as the bridge, the real `DaemonLink` and `RemoteWorkspaceAPI`):
  - **Unprivileged.** The daemon refuses every bridge when it runs as root (stage (a)). When the test process is root, it runs the round trip in a child test process as an unprivileged user (uid and gid 65534 through `SysProcAttr.Credential`, its temporary folders handed to that user). A separate case checks that as root the session is refused with "run the daemon as an unprivileged user". Where neither is possible the test is skipped with the reason, never passed silently.
  - **Edit and save round trip** in a trusted temporary repository:
    - `ListDir` shows the files without `.git`.
    - `ReadFile` returns the text and its version.
    - `WriteFile` with that version changes the file on disk and returns a new version.
    - The file is then changed behind the desktop's back. `WriteFile` with the old version fails with `remote-changed:`, and the file keeps the other writer's text.
    - `WriteFile` with the reported version succeeds.
  - **Search:** `StartSearch` streams `remote:search` events and ends with a summary, and a second search cancels the first.
  - **Git:** `GitStatus` lists the modified file. `GitShow` returns HEAD's text. `GitCommit` makes a commit, which `git log` on the daemon side shows, and the status is clean.
  - **Restricted:** in a Restricted folder, `GitCommit` is refused with the Restricted Mode sentence and no commit exists, while reading and saving work.
  - **Older daemon:** with a daemon without `Files`, `Open` works and the file bindings say "too old".
- **Smoke** (`scripts/headless-smoke.sh`): unchanged. The daemon still holds no TCP socket.

## Documentation

- This document. [remote-workspaces.md](remote-workspaces.md)'s stage list points here for (b), and its "Not yet" loses the files part.
- `docs/ARCHITECTURE.md`:
  - "Remote workspaces" under Security: the methods, the path rules, the remote document kind and the commit refusal;
  - "Remote machines": its "There are no remote files" sentence is updated;
  - the project layout: `internal/remotefs`.
- `docs/FEATURES.md`: the "Remote workspaces" entry gets the Remote panel (files, editor, conflicts, search, changes), the limits and what stays local-only. Its "Out of scope" line and the one of "Remote terminals" are updated: language servers and debugging are still not remote.
- `site/how-to/work-on-a-remote-machine.md`: a section "Edit files on the machine", covering the Remote panel, saving and conflicts, large and binary files, search, and commit with Restricted Mode. Its intro and "What is not remote yet" are updated.
- `site/why-flint.md`: the remote point becomes "You edit files on a remote machine over SSH, or edit together in real time. From the desktop app you can [work in a remote machine's folder](how-to/work-on-a-remote-machine.md): browse, edit, search and commit its files, and drive its workflow runs, agent tasks and agent chats, with gates approved in your window. But language servers and debugging there are not in the app yet, and there is no real-time collaboration."

## Steps

Each step keeps `make test`, `make test-headless` and `make lint` green.

1. `remoteproto`: methods, types, limits, `CheckPath`, decoders, `HelloResult.Methods`.
2. `internal/remotefs` with its tests: files, search, git.
3. `remotesession` dispatch and `search.batch`; `remote_headless.go` wiring.
4. `DaemonLink.Request` and `Search`; the bindings in `api_remote_workspace_files.go`; the `localPath` refusals in the local bindings; the end-to-end tests.
5. Frontend: `lib/remoteUri.ts`, `lib/editorKinds.ts`, `lib/remoteFiles.ts`, `lib/commitSelection.ts`; the factored components with the local panels unchanged in behaviour; the `remote-file` tab and `RemoteFileView`; the Remote panel; session restore.
6. Bindings regenerated; docs.

## As built

Differences found while building. Everything else is as written above.

- **Addresses.** A remote URI carries the folder's own path (percent-encoded, one segment) instead of its index in the hello list: `flint-remote://<machine>/<encoded folder>/<path>`. An index would point at another folder after the daemon restarted with other folders; the session snapshot saves `{machine, folder, path}` and nothing else, and validates all three on restore.
- **Protocol details.** `fs.read` and `git.show` replies carry `exists`; a binary or non-UTF-8 file comes without `data`. `fs.list` carries `dropped` (entries whose names the desktop would refuse, counted). A match's text is *calmed* on the daemon (`remoteproto.CalmText`: control and bidi characters become spaces of the same UTF-16 width), so ranges stay valid and a batch never needs escaping beyond twice its size; the desktop drops a match whose text still has any, and cuts nothing. A match with more than 256 ranges keeps the first 256. `git.status` omits files whose paths fail `CheckPath`. Limit constant names are `MaxBatchMatches` and `MaxBatchBytes`.
- **Path resolution.** `os.Root` alone follows a link anywhere inside the folder, including into `.git`, so `remotefs` resolves each path by hand first (links followed to at most 8, relative targets only, each name checked) and then calls the file system through the root with the link-free path. `search.Options` gained `NoLinks` (both engines never follow a link, the Go walker reads regular files only), and ripgrep gets a glob that starts with `-` as `--glob=<glob>`.
- **Errors in the bindings** carry prefixes that the frontend reads (`lib/remoteFiles.ts`): `remote-changed: <version>`, `remote-not-connected: `, `remote-too-large: `, `remote-refused: ` and `remote-too-old: `. `ListDir` returns a listing (`entries`, `truncated`, `dropped`), and `RemoteWorkspaceInfo` has `files`, whether the daemon serves the file methods.
- **Searches** run one at a time per machine: `StartSearch` cancels the machine's running search and the new one starts when the old one has ended, so the link's one-search rule never cancels the wrong one.
- **Frontend.**
  - The Remote panel is contributed only while a remote workspace tab or a remote file is open (the activity bar does not follow `when` on its own), and it has its own list, result and change parts. The shared components of the design (`ChangeList`, `CommitBox`, `ResultList`, `TreeRows`, `lib/commitSelection.ts`) were not factored out of the local panels, to leave them unchanged; the pure logic (tree, search merge, groups, inclusion, commit state, conflict decision, save outcomes) is in `lib/remoteFiles.ts`.
  - **Open Remote File…** is a path box above the tree, without completion.
  - Diffs use `RemoteDiffView`, a contributed tab kind whose texts stay in memory and are not saved with the session, instead of a loader in `DiffView`; it shows the same two read-only editors.
  - `editorContext` and the `file`-only places in `store/quit.ts` and the autosave follow `lib/editorKinds.ts` or list `remote-file` where a remote file needs the same behaviour (asking before quit, autosave on blur).
- **Tests.** `remote_files_e2e_test.go` runs the end-to-end cases as an unprivileged user: as root, the test starts a copy of the test binary as uid 65534 (skipped with the reason where that is not possible). The older-daemon case switches the daemon's file service off with `remoteServesFiles`.

## Not yet

- **Creating, renaming, deleting and moving** remote files and folders, and uploads and downloads.
- **Files over 512 KiB editable** (chunked transfer), and image and Markdown previews of remote files.
- **Live change notifications** from the machine (a watcher and a `files` topic). Until then, versions and the tree are checked on focus and on Refresh.
- **Quick open (⌘P) over the remote folder**, and search and replace.
- **Git beyond status, diff and commit:** amend, rollback, branches, push, pull, fetch, stashes, history, blame and the gutter. Push and pull also need the remote's credentials, which stay on the remote.
- **Nested repositories** and folders inside a larger repository.
- **Clickable paths** in remote transcripts and run logs that open the remote file.
- **Ask the agent** from a remote file or search result, into a remote chat's draft.
- **Stage (c):** remote language servers and debugging.
- Everything in stage (a)'s "Not yet" that this stage does not name.
