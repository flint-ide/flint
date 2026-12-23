# Files and data

This page lists where Flint stores what, on your Mac and in your folders. Flint writes its own files with permissions that only your user can read, and writes JSON files atomically so a crash never leaves a half-written file.

## Flint's data folder

Most of Flint's data lives in:

```text
~/Library/Application Support/flint/
```

| File or folder | What it holds |
|---|---|
| `state.json` | Recent folders, the agent approval policy, trusted folders, the [dev containers](../guides/dev-containers.md) you allowed (`devContainers`: the folder, the configuration, a fingerprint of its files and the container's id), the [workflow runs](../guides/workflows.md) (`workflowRuns`: at most 100, each with a copy of its workflow, its steps' states and its log), [agent tasks](../guides/ai-agents.md#agent-tasks-agents-in-parallel) per repository (description with credentials removed, agent, branch, base, worktree folder, last state, pull request link, for a task of a [joint group](../guides/ai-agents.md#joint-groups-one-agent-in-several-repositories) the group's id as `joint` and `lead` on the first task, and for a task that Delegate started for a project item its `origin`: the project folder, the item id and the repository, plus, for a project whose folder was not trusted, a hash of the part of `PROJECT.md` you were shown and the item's title and repositories as you confirmed them), the [projects](../guides/projects.md) you opened (folders), the folder you chose with **Locate…** or cloned with **Clone…** for each repository URL (`projectCheckouts`), which agent tasks belong to each project item (task id, repository name, last state, pull request link, merged or removed), and the items you asked to start when their dependencies are done (`projectWaiting`: since when, the active folder for an item without repositories, a hash of the item's file when you asked, and why the last automatic start failed), the labels whose issues a project [proposes](../guides/projects.md#propose-issues-with-a-label) (`projectIssueWatches`) and, with an agent task, its [CI repair](../guides/git-and-github.md#keep-ci-green) (who pushes, the tries used, why it stopped), whether the tool check has been shown, and the [update check](privacy-and-security.md#update-check)'s last time, the release it found and a version you skipped. The extension sources you trusted and which source each extension came from (`extensionSources`; only Flint writes it, after a dialog). |
| `settings.json` | Your preferences: theme (and an imported custom theme), fonts, Vim mode, default agent, auto-save, notifications, update check, shortcut overrides, TODO excludes, agent CLIs, language servers, agent context, inline completions, edit predictions, agent tasks, usage budgets and model prices. No secrets. See [Settings file](settings.md). |
| `connections.json` | Database connection profiles: host, port, user, default database, TLS and read-only options, or the path of a SQLite file. No passwords. A one-time `connections.json.native-backup` appears next to it when Flint moves old native ClickHouse connections to HTTP. |
| `sessions/` | One file per folder you open in a window: open tabs, terminals, agent conversations, attached folders, the selected run configuration and breakpoints. |
| `chat-images/` | The [images of agent chats](../guides/ai-agents.md#images), one folder per chat: those you attached and those the agent's tools returned, without their metadata. Deleted when you close the chat. At most 500 MB; past that the oldest go, and the chat shows an empty box. Private to your user; safe to delete. |
| `scratch/` | Scratchpads: SQL consoles and notes, with the connection and database each console uses. |
| `agent-commits/` | [Which agent chat made which commit](../guides/git-and-github.md#which-agent-made-a-commit), one file per repository: the commit, the chat, its task or workflow step, and the prompt with recognized secrets removed. Cleared with **Forget all…** in **Settings ▸ Agents**; safe to delete. |
| `file-history/` | [Local history](../guides/local-history.md): the earlier texts of files in the folders you opened (`blobs/`, compressed, each text once) and one list of versions per file (`files/`), which names its path. Bounded by the [`localHistory`](settings.md#localhistory) setting. Cleared in **Settings ▸ Local History**; safe to delete while Flint is closed. |
| `chat-history/` | What files were before each message to an agent, to [go back in a chat](../guides/ai-agents.md#go-back-to-an-earlier-message): texts (`blobs/`) and one record per chat (`chats/`), which names the files and holds the start of each message. Bounded by the [`rewind`](settings.md#rewind) setting. Cleared in **Settings ▸ Going Back**; safe to delete while Flint is closed. |
| `history/` | Query history, one file per database connection. |
| `devcontainer/` | While a [dev container](../guides/dev-containers.md) is in use: the environment variables a shell in it has, one private file per project, for the commands Flint runs there. Deleted when the container stops. |
| `usage.json` | [Agent usage](../guides/ai-agents.md#usage-and-budgets): totals per day, folder, agent, model, agent task and chat (tokens, cache tokens, reported cost, tokens without a reported cost, turns and turns cut short); each chat's name, made from its first message with recognized credentials removed; which budget warnings were already shown; the last [plan limits](../guides/ai-agents.md#what-is-left-of-the-plan) Claude Code and Codex reported (percentage, reset time, time of the report; forgotten after 14 days); and the budgets you chose to continue past. Written a couple of seconds after each model call and when Flint quits. Kept for `usage.retentionDays` days (default 90), at most 20,000 rows and 500 chats. A file that can't be decoded is renamed `usage.json.bad-<date-time>` and Flint starts a new one; a file that can't be read, or that a newer Flint wrote, is left alone and nothing new is saved until that is fixed (the Usage panel says so). |
| `prompts/` | Your personal [prompts](../guides/ai-agents.md#prompt-library), one Markdown file each. Repository prompts live in the repository's `.flint/prompts`. |
| `workflows/` | Your personal [workflows](../guides/workflows.md), one Markdown file each. Repository workflows live in the repository's `.flint/workflows`. |
| `agents/` | Your personal [agent definitions](../guides/ai-agents.md#defined-agents), one Markdown file each. Repository definitions live in the repository's `.flint/agents`, and Flint loads them only from a trusted folder. |
| `extensions/` | Installed [extensions](../guides/extensions.md), one folder per extension id, copied there when you install one and deleted when you uninstall it. Their settings are in `settings.json` under `extensions`; their secrets in the keychain. |
| `extension-index/` | The signed [extension index](../extensions/index-format.md) as last downloaded (`index.json`, `index.json.sig`, and the address it came from), written when you click **Browse Extensions** or **Check for Updates**. Flint verifies the signature again each time it reads it. Safe to delete. |
| `extension-sources/` | The verified indexes of the [sources](../guides/extensions.md#from-another-source) you added, one folder per source (named by a hash of its address). Removed when you remove the source. Safe to delete. |
| `extension-data/` | Each extension's own data folder (`extension-data/<id>`), created before it starts. Kept when you uninstall the extension. |
| `unconfined.json` | Windows only: which kinds of process (`agents`, `scriptSteps`, `extensions`) you confirmed may [run without a sandbox](settings.md#windows). Written by Flint after the dialog you answered; removed when you turn the switch off. Editing it cannot turn a switch on: the switch in `settings.json` must be on too. |
| `run/` | The [command line](cli.md)'s socket `cli.sock`, its token `cli.token` and its lock `cli.lock` while Flint runs, and the background session host's files when background terminals are on (on Linux this folder is `$XDG_RUNTIME_DIR/flint-<hash>/` instead). Private to your user; the socket and the token are removed when Flint quits. On Windows this folder holds `cli.lock`, `cli.token`, `host.lock` and `host.token` (with an access list for you and the system only), and the sockets are named pipes, `\\.\pipe\flint-<hash>-cli` and `-host`, which exist while Flint or the host listens. |

### Window sessions

A session file in `sessions/` contains:

- the other folders attached to the window;
- file tabs with cursor positions, scratchpads and diffs;
- terminals: their folder, last directory and the last ~400 lines of output (with recognized credentials removed);
- agent conversations: the last 200 transcript entries, token usage and cost;
- the selected run configuration of each folder, and breakpoints.

Sessions are written shortly after changes and when Flint quits, and are limited to 4 MB. A larger session is saved shortened: terminals keep less output and chats keep fewer of their older messages (the agent still remembers them), but every open tab is kept. A chat shortened this way says so above its transcript after a restart. If a session doesn't fit even then, Flint tells you once and keeps the last saved session. Delete a folder's file from `sessions/` to reset its session.

### Query history

Each connection's history keeps its last 5000 statements, with the database, time, duration, row count and error. Passwords in role statements are masked. The history is deleted when you delete the connection, or with "Clear History…".

## Keychain

Database passwords are stored in the macOS Keychain under the service `flint-db`, one item per connection. They are deleted together with the connection.

## Logs

```text
~/Library/Logs/Flint/flint.log
```

The log rotates at 5 MB, keeping one old file (`flint.log.1`). Secrets and your home path are redacted. **Help ▸ Show Logs in Finder** opens the folder.

## In your folders

| File | What it holds | Commit it? |
|---|---|---|
| `.flint/run.json` | [Run configurations](../guides/run-debug-test.md#run-configurations) | Yes, it is meant to be shared |
| `http-client.env.json` | Public [HTTP client environments](../guides/http-client.md#environments), next to the `.http` file | Yes |
| `http-client.private.env.json` | Secret HTTP client variables (tokens, passwords) | No, add it to `.gitignore` |
| `.flint/workflows/*.md` | [Workflows](../guides/workflows.md), one Markdown file each | Yes, they are meant to be shared |
| `flint-project.json` and `items/*.md` | A [project](../guides/projects.md): its repositories, and one Markdown file per work item with its status, `after` and `together`. The folder can be anywhere, inside a repository or not. Flint writes an item's `status:` line, and a new file when you use **New Item…** or an agent uses `add_project_item` after you said yes | Yes, if your team shares the project. Which agent tasks belong to an item stays in `state.json` |
| `.claude/settings.local.json` | "Always allow" choices for Claude commands, written by Claude Code itself | Usually not |

## Kept by other tools

| What | Where |
|---|---|
| Agent conversation history | The agent CLIs: `~/.claude/projects/…` and `~/.codex/sessions/…`. Flint resumes conversations from there after a restart. |
| GitHub token | The Keychain (service `flint-accounts`), written by Sign in with GitHub or the GitHub CLI import; `GH_TOKEN` is read from the environment and never stored. The account's login, avatar, host and scopes are in `state.json`. |
| AWS and Kubernetes credentials | `~/.aws/`, your kubeconfig and the tools that use them. Flint itself doesn't read them; the AWS Profiles and Kubernetes extensions do, if you install them. |
| Language server caches | The servers' own folders, for example `~/Library/Caches/gopls`. |
## Temporary and in-memory data

| What | Where |
|---|---|
| Flint's [jest and vitest](../guides/run-debug-test.md#supported-runners) reporters | `~/Library/Caches/Flint/testrun`, rewritten when Flint changes. They hold none of your data and can be deleted. |
| Copies for [checking tests](../guides/ai-agents.md#check-that-the-tests-notice-the-change) | A folder in `~/Library/Caches/Flint/test-checks` while a check runs. Removed when it ends, or at the next start after a crash. |
| The [extensions repository](../guides/extensions.md#from-the-repository) | A shallow clone in `~/Library/Caches/Flint/extensions-repo`, made the first time you open Settings ▸ Extensions and fetched again by **Refresh Repository**. Safe to delete. |
| The clones of [repository sources](../guides/extensions.md#from-another-source) | Shallow clones in `~/Library/Caches/Flint/extension-sources/<hash>`, made by **Fetch Extensions** on the source and deleted when you remove it. Safe to delete. |
| Binaries of `go` run configurations | `$TMPDIR/flint-run/`, overwritten on every run |
| CPU and memory profiles from profiling runs | `$TMPDIR/flint-profile-*/`, removed when the profile tab closes and when Flint quits |
| Coverage reports from test runs with coverage | `$TMPDIR/flint-profile-*/`, removed as soon as the run ended |
| HTTP responses and cookies | Memory only; "Save to file" writes a body where you choose |
| Pull requests, files and review threads | Memory only, cached for a short time |
| Deleted files | The macOS Trash; use **Put Back** in Finder to restore them |

## Moving the data folder

The `FLINT_CONFIG_DIR` environment variable replaces `~/Library/Application Support/flint` with another folder. It is mainly meant for development builds. A Flint started with a different `FLINT_CONFIG_DIR` runs as a separate instance.
