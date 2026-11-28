# Agent sandbox: agent tasks confined by the operating system

Today the operating system's sandbox (`internal/extensions/sandbox`: Landlock, seccomp and `no_new_privs` on Linux, `sandbox-exec` on macOS) confines extensions and, by default, a workflow's script steps ([workflows.md, "Sandbox"](workflows.md#sandbox)). Agents are not confined: a chat's agent runs with the user's rights, and only the approval policy (`agentsession.Policy`) and the agent's own sandbox, if it has one, stand between it and the user's keys.

This design adds one opt-in setting, **Settings ▸ Agents ▸ Agent tasks ▸ Run agent tasks in a sandbox** (`agentTasks.sandbox: "on"`), that starts the agent process of every chat working in an agent task's worktree inside the same sandbox: the chats of New Agent Task, of a project item's Delegate, and every agent and review step of a workflow run (their chats work in the run's task worktree). The agent may write only its worktree, the parts of git it needs to commit there, the temporary folders, its own data folders and the folders the user adds; it cannot read keys, credentials, shell history, keychains, browser profiles or Flint's own folder. The network stays open, because the agent must reach its model provider.

## Decisions

- **Opt-in, off by default.** A confined agent fails where it needs something the sandbox closes: a build cache outside the worktree (`~/.cache/go-build`, `~/.npm`), `git push` over SSH, Claude Code's login in the macOS Keychain. Those need the user's decision (add a folder, give the agent a token), so the user switches it on knowing that. `workflows.sandbox` (script steps, on by default) is unchanged and independent.
- **Agent tasks only, not every chat, in this version.** An agent task works in a worktree whose git data lives in the main checkout's `.git`, so Flint can grant the agent the parts of git it needs to commit (objects, refs, its own worktree folder) without `hooks` or `config`. A chat in a workspace folder works next to its `.git` folder, and git creates its lock files at that folder's top: on Linux, Landlock can only grant `.git` whole, hooks and config included, which a later unconfined git would run. Every chat is in [Not yet](#not-yet).
- **Flint decides, from the folder.** Whether a chat is confined is derived from its working folder when it starts or resumes (an agent task's worktree, with the setting on), as the joint folders are (`withJointFolders`). The UI, a defined agent, a workflow file and an agent's tool call cannot ask for less.
- **Fails closed.** With the setting on, a task chat that cannot be confined (no sandbox on this system, a worktree that cannot be granted, a driver that cannot wrap its process) does not start. It never runs unconfined.
- **The sandbox bounds the approval policy; it never replaces it.** Every permission request is asked or answered exactly as in an unconfined chat. What an approved action can reach is limited by the sandbox, "Do everything" included.
- **No new dependency.** The launcher, the policy builder and the probes are the extensions' own; a third kind of policy, `sandbox.BuildAgent`, sits next to `Build` (extensions) and `BuildScript` (script steps).

## What a sandboxed agent may do

The agent process and everything it starts (its commands, MCP servers, sub-agents) are in one sandbox for the chat's lifetime.

| | Allowed | Not allowed |
|---|---|---|
| **Read** | What the user can read | `sandbox.ProtectedPaths` (SSH and GPG keys, cloud, registry and Git credentials, `.netrc`, password stores, shell and tool history, keychains, browser profiles, Flint's own folder) and the background session host's run directory, as for script steps |
| **Write** | The worktree, and a joint group's other worktrees (`agentsession.Folders`); git's parts for each worktree (below); `$TMPDIR`, `/tmp` and on Linux `/dev/shm`; the engine's data places (below); `agentTasks.sandboxWritable`; the terminal (`/dev/tty`) | Everything else: the main checkout, other repositories, the home folder, the agent's own configuration |
| **Run** | Any program it can read (`ExecAny`) | |
| **Network** | Internet sockets, always (the model provider; Flint's MCP server is on `127.0.0.1` over TCP) | |
| **Local sockets** | Only with `agentTasks.sandboxLocalSockets` (Linux) | On Linux by default: Unix sockets cannot be opened (`socket(AF_UNIX)` is refused by the seccomp filter, abstract sockets by Landlock scoping from ABI 6), so the Docker socket, `ssh-agent`, `gpg-agent` and the background host's socket are out of reach. `socketpair`, which runtimes use for child processes, keeps working. macOS cannot tell local sockets from the network: they stay open there |

**Git.** For each granted worktree, Flint asks git once (`git rev-parse --absolute-git-dir --git-common-dir` in the worktree, through `internal/git`) and grants writing: the worktree's own git folder (`<common>/worktrees/<name>`: its `HEAD`, `index`, locks, logs), and of the common folder `objects`, `refs`, `logs` and, when it exists, `reftable`. Not `hooks`, `config`, `info` or the common folder's top: an agent can commit, amend, rebase and stash on its branch; `git gc --auto` only warns; `packed-refs` cannot be rewritten (deleting a packed branch fails). Every path must resolve outside the protected places, or the chat does not start.

**What `BuildAgent` does not add.** No `DenyWrite` inside the worktree: unlike a script step, the agent is the author of the worktree and may edit its `CLAUDE.md` or `.claude` (the approval policy asks before edits in `.git`, `.claude`, `.codex`, `.vscode`, `.idea` and `.flint`, as in any chat; the workflow engine's fingerprint check around script steps is unchanged).

## The agent's own data

An agent needs to write its transcripts, logs and refreshed login. Its configuration (settings, hooks, MCP servers, rules, instructions) holds commands that the user's other, unconfined chats and terminals run, so it stays read-only: a confined agent that could add a hook there would run it unconfined in the user's next chat.

Each driver says what its engine writes, through an optional interface (`agentsession.StateDirs`, one method on the driver; adding an agent is adding its list there):

| Engine | Written (data) | Read-only (configuration) |
|---|---|---|
| Claude Code (`$CLAUDE_CONFIG_DIR`, else `~/.claude`) | `projects`, `todos`, `shell-snapshots`, `statsig`, `session-env`, `file-history`, `plans`, `debug`, the file `.credentials.json` | `settings.json`, `settings.local.json`, `hooks`, `commands`, `agents`, `skills`, `plugins`, `CLAUDE.md`, everything else, and `~/.claude.json` (user and per-project MCP servers) |
| Codex (`$CODEX_HOME`, else `~/.codex`) | `sessions`, `archived_sessions`, `log`, the files `history.jsonl` and `auth.json` | `config.toml` (MCP servers, `notify`), `AGENTS.md`, `prompts`, `rules`, `skills`, everything else |
| A custom ACP agent | nothing | everything: the user adds its data folder to `agentTasks.sandboxWritable` |

Flint creates a missing data folder (mode 0700, only these names, only inside the engine's root) before the start, because Landlock grants only what exists and the agent may not create it in the read-only root. A data file that does not exist is not granted (the agent writes it the first time it runs unconfined). The `$CLAUDE_CONFIG_DIR` and `$CODEX_HOME` values come from the environment the agent gets.

## Settings

In the existing `agentTasks` section (`internal/settings/tasks.go`), next to `worktreeDir`, `branchPrefix` and `maxParallel`, named like `workflows`' sandbox keys:

| Key | Type | Default | |
|---|---|---|---|
| `agentTasks.sandbox` | `"off"` \| `"on"` | `"off"` | Confine the agent of every chat in an agent task's worktree. A missing value is off. An unknown value (a newer Flint's) reads as on, the safe reading of a request for confinement; saving one is refused. |
| `agentTasks.sandboxWritable` | string[] | `[]` | More folders a confined agent may write (a build cache, a custom agent's data folder). At most 10, absolute or starting with `~/`, checked like `workflows.sandboxWritable` (one shared check in `internal/settings`). A folder that does not exist, or is, holds or sits inside a protected place, is not granted and the chat header says so. |
| `agentTasks.sandboxLocalSockets` | bool | `false` | Let a confined agent open Unix sockets (Linux; on macOS they are always open). |

A change applies to chats started or resumed after it; a running chat keeps what it started with, and its header says which. The rules (the protected places, git's parts, the engine's configuration being read-only, failing closed) are security limits and stay constants.

**Hook for defined agents.** Another change adds per-agent permissions, tools, scope and turn limits to `internal/agentdefs`. This one adds no per-agent key. The one place that builds a chat's sandbox, `a.agentSandbox(ctx, cwd, engine string, def *agentdefs.Definition)`, takes the defined agent the chat starts as (nil otherwise) and ignores it in this version, so per-agent sandbox settings plug in there.

## How it is built

**`internal/extensions/sandbox`** (pure, tested on every system):
- `agent.go`: `AgentRequest` (GOOS, Home, ConfigDir, RunDir, `Worktrees` with each one's `GitWrite` paths, `TempDirs`, `State`, `Writable`, `LocalSockets`, `Resolve`, `ReadDir`) and `BuildAgent(AgentRequest) (Policy, AgentWhat, error)` (`AgentWhat` says what each written path is, for the chip's text). It shares `BuildScript`'s protected list, grant check and Linux read listing (`readableAround`), factored into helpers both call. A worktree or a git path that cannot be granted is an error; a temporary, state or user folder that cannot be is left out with a note. `Network: true`, `LocalSockets` as asked, `ExecAny`, no `DenyWrite`.
- `gitlinks.go`: `GitLinks(worktree, common string)` checks that the worktree's `.git` is a regular file reading `gitdir: <common>/worktrees/<name>`, that the worktree's git folder's `gitdir` file points back at `<worktree>/.git` and its `commondir` is `../..`, and that it has no `config.worktree` while the repository uses `extensions.worktreeConfig`. See [Security](#security).

**`internal/agentsession`**:
- `sandbox.go`: `type Confiner func(argv, env []string) ([]string, []string, error)`, `WithConfiner(ctx, c)`, `Confined(ctx) bool` and `Confine(ctx, argv, env)`, which returns argv and env unchanged when ctx carries none. Like `WithFolders` and `WithReviewer`, it travels in the context of Start and Resume, so the `Driver` interface is unchanged. `RefuseConfiner(ctx, agent)` for a driver that cannot wrap its process.
- `StateDirs` interface: `SandboxState(home string, env func(string) string) (root string, data []string)`.
- `claude`: `spawn` passes `[path, args...]` and env through `Confine` before `exec.Command`. `codex`: `start` does the same before `startProcess`; the `codex mcp add --help` probe stays unconfined (it runs no agent code). `acpdriver` / `internal/acp`: `Options.Wrap`, the same function, applied after `resolveCommand`. The process-group handling is unchanged: the launcher execs the agent in its own process.
- **Codex on macOS.** Codex runs its commands in its own Seatbelt sandbox, and `sandbox-exec` cannot start inside another sandbox. So, when `Confined(ctx)` on macOS, Codex's thread starts with sandbox `danger-full-access` and approval `untrusted` (`innerSandbox(goos, confined, sandbox, approval)`, a small table): Flint's sandbox replaces Codex's, and Codex asks before each command it does not know to be read-only, which Flint's policy answers as for any command. On Linux Codex keeps `workspace-write` inside Flint's sandbox (Landlock domains stack), to be checked ([Unverified](#unverified-behaviour-to-check-before-the-step-that-relies-on-it)).
- `SessionInfo.Sandbox *SandboxView` (`json:"sandbox,omitempty"`): mechanism, where it writes (as the user reads it: "the worktree", "git's objects and refs", "Claude Code's data", `~/…`), network (always), local sockets, the system's gaps and the notes. Set by the App, not by drivers.

**The App** (`agents_sandbox.go`, next to `features_steps_sandbox.go`, sharing `probeSandbox`, `sandboxLauncher`, `scriptTempDirs` and `realPath`):
- `a.agentSandbox(ctx, cwd, engine, def)` returns nil when the setting is off or `cwd` is no agent task's worktree (`tasksByFolder`). Otherwise it probes, asks git for each worktree's folders (`git.Open`: a folder whose git folder is the common one is refused), gets the `StateDirs` of the driver registered under the engine (`Manager.Driver`) and creates missing data folders, builds the policy, and returns the `Confiner` (a closure over `sandbox.Command` with Flint's executable as the launcher) and the `SandboxView`, or an error.
- `openChatWith` and `resumeChatWith` call it after `withJointFolders`. With a confiner, the context carries it, and `startChat` / `resumeChatWith` start the chat in the window's own manager (`agentMgr.StartWith` / `ResumeWith`), as they already do for folders and reviewers: the background host does not get Flint's context. So a confined chat does not survive closing the window ([Not yet](#not-yet)).
- The `SandboxView` goes into the `SessionInfo` that `ChatOpened` and a resume carry (a reloaded window's chats get it again when they resume), and in a map by chat id dropped in `forgetChat`.
- The task is marked `agenttask.Task.Sandboxed = true` with `GitCommon`, the common git folder git reported then (persisted), the first time a confined chat starts in its worktree, for the git guard.
- `git.Guard func(dir string, args []string) error` (set by the App, like `git.Untrusted`) runs at the top of `internal/git`'s `run`. For a folder inside the worktree of a task marked `Sandboxed`, or an absolute argument naming it (`git worktree remove`), it checks `sandbox.GitLinks` with the task's `Worktree` and `GitCommon`; a worktree folder that no longer exists is not checked. On a mismatch, Flint runs no git there: "the agent changed how git finds this worktree's repository (<file>): Flint will not run git in it. Look at the worktree before you remove it or run git there yourself."

**Frontend**:
- `lib/agentSandbox.ts` (pure, `node:test`): the chip's label and the tooltip's lines from a `SandboxView`, and the Settings text (`AGENT_SANDBOX_TEXT`, with `unavailable` saying the same as Go).
- Chat header (`AgentChat.tsx`): a **Sandboxed** chip with a shield icon when `info.sandbox` is set; its tooltip lists the mechanism, where the agent writes, "network: on (needed for the model provider)", local sockets, the gaps and the notes. No chip means not confined.
- Workflow run, step card (`RunView.tsx`, `components/agent/SandboxChip.tsx`): the same chip on an agent or review step whose chat's `SessionInfo` has `sandbox`, read from the chat store by the step's chat id; no new field in the run's record or the workflow feature.
- Settings ▸ Agents ▸ Agent tasks: the switch, the writable folder list, the local sockets checkbox (Linux only; on macOS a line saying local sockets stay open), and a status line: "Available: Landlock (ABI 6) and seccomp" or "Not available here: <reason>", from a bound `AgentSandboxSupport()` that returns `Probe()`'s fields.

## When the sandbox is not available

With `agentTasks.sandbox: "on"`, a chat in a task worktree does not start when this system has no sandbox (another system, a kernel without Landlock, `sandbox-exec` missing or refusing), when a worktree or its git folders cannot be granted, or when the driver refuses a confiner. The error, from `a.agentSandbox`:

> the sandbox is not available here (<reason>): switch off “Run agent tasks in a sandbox” in Settings ▸ Agents ▸ Agent tasks to run agents without it

It reaches the user where the start was asked for: New Agent Task and Delegate show it, a queued task becomes failed with it as its error, a workflow step fails with it (the run's error; a schedule's run likewise), `start_agent` returns it, and a resume (Open on a finished task, a restart) fails with it. Nothing falls back to an unconfined start.

## Composition with the approval policy and the agent's own sandbox

- **`agentsession.Policy` is unchanged.** Edits, reads and commands are asked or auto-approved exactly as in an unconfined chat. The sandbox bounds what an approved action reaches: "Do everything" (`AutoApproveAll`) in a confined chat still cannot read `~/.ssh` or write outside the worktree, and an edit outside the worktree that the user approves fails with a permission error. A reviewer chat still asks for everything, and is confined like any step's chat.
- **Confinement does not relax a prompt.** The network is open, so a command could still send out what the agent can read (the source code), and the user's approval of commands stays the control for that. Auto-approving commands because a chat is confined is [Not yet](#not-yet).
- **The agent's own sandbox stays where it can run inside Flint's.** Flint's is the outer layer; it never silently drops the inner one. The one exception is Codex on macOS (above), where Codex's sandbox cannot start and the chat instead asks before commands. Claude Code's optional sandbox (its `sandbox` setting) is not changed by Flint; on macOS it cannot start inside Flint's, and the docs say to switch one of them off.

## Security

- **What is protected.** A confined agent, and everything it runs, cannot read the protected places (keys, credentials, history, keychains, browser profiles, Flint's folder, the host's run directory), cannot write outside its worktree, git's parts for it, the temporary folders, its data folders and the user's folders, cannot change its own configuration (hooks, MCP servers, rules), cannot write the main checkout, and on Linux cannot reach local sockets unless allowed. Landlock also keeps it from tracing or (from ABI 6) signalling the user's other processes.
- **Git cannot be turned against Flint.** The worktree's git folder is writable, so the agent could repoint it (the `.git` file, `commondir`, `gitdir`) at a repository of its own whose configuration names hooks or an fsmonitor. Flint's own git in that worktree would then run them unconfined. `git.Guard` refuses git there when the links are not what Flint created, after a restart too (the expected values come from the task, the mark is persisted). Flint's git already sets `core.fsmonitor=false` and switches off a repository's filter and textconv drivers.
- **The agent cannot choose.** The confiner is put in the context by the App from the setting and the folder; the UI, an MCP tool, a workflow file and a defined agent cannot remove it. The setting is the user's (`settings.json`), never a project's.
- **Bounded.** 10 writable folders, the protected list, the data names per engine and the git parts are constants.

**What is NOT protected**, said as plainly in the docs (site/guides/ai-agents.md):
- **The network is open.** The agent can send anything it can read, including your source code and the files outside the protected list (other repositories, documents), to any host. It can reach services on your machine and network over TCP (a local database, a development server, a cloud metadata endpoint).
- **Local sockets on macOS** (and on Linux when allowed): the Docker socket (which can start a container with your files mounted), `ssh-agent` (which signs with your keys without revealing them).
- **Environment variables.** The agent gets Flint's environment, as any chat does; a token exported in your shell profile is readable.
- **The worktree's code.** What the agent wrote runs with your rights when you or Flint run it outside the sandbox: your terminal, a run configuration, an unsandboxed script step, language servers and their plugins, git hooks of a later merge.
- **Writable folders you add.** A cache folder unconfined programs later run from (Go's build cache, `~/.local/bin`) is a way out: add only what the agent needs.
- **Your other git commands.** Git you run yourself in the worktree is not guarded by `git.Guard`.
- **The rest of the system.** On macOS system services (Mach, XPC) stay reachable; on Linux `/proc` stays readable, and an older kernel closes less (the chip's tooltip lists the gaps). Running chats are not confined by switching the setting on.

## Tests

No test needs a real agent or the network; fakes on `PATH` as in `claude/fakeclaude_test.go`, `codex/driver_test.go` and `acpdriver/driver_test.go`, and `FLINT_CONFIG_DIR` in a temporary folder.

- `sandbox`: `BuildAgent` table tests on every system for linux and darwin (worktree, joint worktrees, git parts granted and `hooks`/`config` not, data folders, a writable folder that is missing, protected or holds one, refused worktree or git path, `Network` always, local sockets both ways, no `DenyWrite`, the darwin profile); `GitLinks` (intact, `.git` replaced by a folder, repointed, `commondir` changed, `config.worktree` with `worktreeConfig`).
- A Linux launch test (skipped without Landlock, as `worktree_launch_linux_test.go`): a fake agent script under the agent policy with a temporary `HOME` writes its worktree, a data folder and the git objects folder; cannot read a fake `~/.ssh/id_ed25519`, write `~/.claude/settings.json`, write the common `.git/hooks`, or open a Unix socket; can connect to a TCP listener on `127.0.0.1`.
- `agentsession`: `Confine` with and without a confiner; each driver starts its fake through a test confiner (a wrapper script that records its arguments and environment, then execs the rest) on Start and on Resume (`internal/agentsession/confinetest`); `RefuseConfiner` is there for a driver that cannot wrap its process (all three can). `innerSandbox` table; the fake Codex sees `danger-full-access`/`untrusted` only when confined on darwin.
- App: with the setting on, a task chat (New Agent Task, a workflow step, a review step, a resume) is started through the confiner and in the window's manager, and its `SessionInfo.Sandbox` is set; a chat in a workspace folder is not confined; the setting off confines nothing; probe unavailable (`probeSandbox` replaced) starts no process (the fake records none) and returns the message; `git.Guard` refuses after the fake agent rewrote `.git` or `commondir`, and allows an untouched worktree and unmarked tasks; the `Sandboxed` mark survives a reload of the store.
- `settings`: defaults, missing and unknown `sandbox`, writable checks, bounds.
- Frontend: `lib/agentSandbox.test.ts` for the chip and tooltip lines and the Settings text.

## Documentation to update with the code

`site/guides/ai-agents.md` (a "Sandbox for agent tasks" section: what it does, the common folders to add, the macOS Claude Code login, what is not protected), `site/reference/settings.md` (the three keys), `site/why-flint.md` (lines 76 and 100), `site/guides/workflows.md` ("agent steps are not sandboxed" now points at the setting), `site/reference/privacy-and-security.md`, `docs/FEATURES.md`, and in [workflows.md](workflows.md#sandbox) "What it is not" a pointer here.

## Unverified behaviour to check before the step that relies on it

- **Claude Code with read-only `~/.claude.json`.** It writes the file during a session (start counters, per-project state). The design keeps it read-only. If Claude Code does not run then, the fallback is granting it as a file (written in place, Landlock gives a file rule no right to replace it), listed under "What is NOT protected" as the one configuration file a confined Claude Code can change (its MCP servers run in your other chats), and said in the Settings description.
- **Claude Code on macOS keeps its login in the Keychain**, which the profile closes. Expected: it starts but is not logged in. The start error then gets a line: "Claude Code keeps its login in the macOS Keychain, which the sandbox closes: export CLAUDE_CODE_OAUTH_TOKEN (from `claude setup-token`) or ANTHROPIC_API_KEY in your shell profile". Whether a confined process can use the Keychain through `securityd` is to be checked; if it can, the line goes.
- **The data lists.** That Claude Code and Codex run with only the listed data writable, and which root files they create (Codex's `version.json`, `models_cache.json`): a file they need is added to the driver's list, never their configuration.
- **Codex's sandbox inside Flint's.** On Linux, Codex's Landlock helper under Flint's Landlock (expected to stack); if Codex uses bubblewrap, which needs mounts that Landlock refuses, Linux gets the macOS treatment in `innerSandbox`. On macOS, that nested `sandbox-exec` fails as expected.
- **Unix sockets off.** That Claude Code (Node or its native build) and Codex start without `socket(AF_UNIX)`. If one does not, `sandboxLocalSockets` defaults to true and the docs say so.
- **Git in a worktree** with the git grants: commit, amend, rebase, stash, fetch, and `gc --auto` only warning.

## Not yet

- **Every chat**, including chats in a workspace folder (needs a way to give git its `.git` folder without hooks and config on Linux) and agents started in a terminal tab.
- **Confined chats in the background session host** (the host does not get Flint's context; it would need the confinement in the start request and its own launcher). Until then a confined chat ends with the window.
- **Per-defined-agent sandbox settings** (more writable folders, no network, always confined) in `internal/agentdefs`, through `a.agentSandbox`'s `def` parameter.
- **A network allow-list** (only the model provider's hosts): needs a proxy or a firewall Flint doesn't have; Landlock and `sandbox-exec` filter by port or not at all.
- **Fewer prompts in a confined chat** (auto-approving commands the sandbox bounds).
- **Replacing Claude Code's own sandbox** where it cannot nest, as for Codex on macOS.
- **A chip on agent task rows** in the tasks panel; the chat header and the step card show it.
- Remote (SSH) agents, and the extensions' private temporary folder per chat.
