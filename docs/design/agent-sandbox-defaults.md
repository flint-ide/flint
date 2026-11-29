# Agent sandbox: on by default for agent tasks, and for chats in workspace folders

The [agent-task sandbox](agent-sandbox.md) confines the agent of every chat in an agent task's worktree, workflow steps included, but only when the user turns it on (`agentTasks.sandbox: "on"`). Chats in workspace folders are never confined. `site/why-flint.md` gives both as reasons not to choose Flint: "You need every agent confined …".

This design changes three things:

1. **Agent tasks are confined by default on new installations**, where the system can do it properly (Linux with Landlock and the seccomp socket filter). Existing installations keep what they have and see a one-time offer to turn it on. Where the sandbox is not available, the default is off and Settings says why.
2. **Builds work in a confined agent without extra setup.** By default the usual build tools (Go, npm, pnpm, yarn, pip, cargo) get **cache folders of their own for confined agents**. A one-click option grants **your own** cache folders instead: faster, but less safe. A sandboxed task commits on its branch even when your git config signs commits.
3. **An opt-in setting confines chats in workspace folders** (`agentTasks.sandboxWorkspaceChats: "on"`). The agent may write the folder, but **not its `.git`**: it edits files and you commit (or Flint's Git panel does). Like task chats, a chat that cannot be confined does not start. The network setting applies to these chats in the same way.

What stays the same: the sandbox limits what an approved action can reach and never replaces the approval policy. Flint decides from the folder, not the agent. There is no new dependency.

## Decisions

- **The default is a value of its own: `""` means "this installation's default".** Version 1 Flint wrote `"sandbox": "off"` on every save, whatever the user chose, so a stored `"off"` cannot tell a choice from a default. The settings file's version cannot tell an existing user from a new one either, because an existing user who never saved settings has no file at all. So:
  - `agentTasks.sandbox` gets a fourth value. The values are `""` (missing: this installation's default), `"auto"` (on where this system supports it), `"on"` and `"off"`.
  - The installation's default is recorded once in `state.json` (`agentSandboxDefault`), by the first start of a Flint with this change. It is `"auto"` when neither `settings.json` nor `state.json` existed before that start (a new installation), and `"off"` otherwise (an existing installation).
  - A stored `"off"`, from an old save or a choice, stays off. Nobody's running behaviour changes on upgrade.
  - The settings package stays pure: `Default()` is `""` and `normalize` keeps `""`. One function in the App combines the value, the recorded default and the system (see [Settings](#settings)).
- **Existing installations: keep the behaviour, offer once.** Switching on a sandbox that a user's builds were never tried in would break chats that worked yesterday (a cache outside the worktree, `git push` over SSH, the Keychain login on macOS) without warning. So an existing installation keeps `"off"`. If this system supports the sandbox, Flint shows a one-time notice: **Turn on** (saves `"on"`) or **Not now**. Either answer is remembered (`agentSandboxNotice` in `state.json`), and the notice never comes back. The upgrade notes say the same (see [Upgrade and release notes](#upgrade-and-release-notes)).
- **`"auto"` is on only where nothing it needs is missing: Linux with Landlock and the seccomp socket filter.**
  - Without seccomp, local sockets (the Docker socket, `ssh-agent`) stay open. That is a sandbox users have not chosen with its gaps in view, so `"auto"` is off there and Settings says why.
  - **macOS stays off by default in this version**, although `sandbox-exec` works there. Claude Code keeps its login in the macOS Keychain, which the profile closes. A default-on sandbox would therefore most likely leave most Mac users with an agent that is not logged in at their first task (see [agent-sandbox.md, Unverified](agent-sandbox.md#unverified-behaviour-to-check-before-the-step-that-relies-on-it)). Codex would also lose its own sandbox there and ask before every command.
  - macOS is one row in one table (`sandboxAuto`). It is turned on when the Keychain behaviour has been checked and dealt with. On macOS the explicit `"on"` keeps working as today.
- **`"auto"` fails closed wherever it is on.** The only thing `"auto"` asks about is the system: does it have the sandbox? Where the answer is yes, `"auto"` behaves exactly as `"on"`. A worktree that cannot be granted, a reftable repository, a branch at the top of `refs/heads` or a driver that cannot wrap its process all stop the chat, with the reason. `"auto"` never falls back to an unconfined start because of something about the task. The probe is cached for the process, so the answer does not change while Flint runs.
- **Separate caches for confined agents by default, not the user's own.** A build cache is code that later builds load without checking it again:
  - Go's build cache keeps compiled packages and test results under action IDs that Go trusts.
  - Go's module cache and cargo's registry hold unpacked sources that builds use as they are.
  - pip's cache holds built wheels.

  A confined agent that can write the user's own caches can therefore put code into a build the user later runs unconfined, in any project. That is a way out of the sandbox. Flint instead points each tool's cache variable at a folder that only confined agents use (`agent-caches/<tool>` in Flint's cache folder). Builds work out of the box, and nothing Flint or the user runs unconfined reads those folders. The cost is a cold cache: the first build downloads and compiles again.

  **Your own caches** (`"yours"`) is the one-click alternative. It grants a fixed list of cache folders, resolved for this system, and Settings says plainly what that allows.
- **The cache list is only caches, and it is a constant.** It has one entry per tool. Each entry is the tool's own cache variable if Flint's environment sets it, else the tool's default for this system. It never names configuration, credentials or programs:
  - from cargo, `registry` and `git`, never `~/.cargo` itself (`bin`, `config.toml`, `credentials.toml`);
  - from Go, `pkg/mod`, never `$GOPATH` (`bin`);
  - from npm, `_cacache`, never `~/.npm` (`_npx` holds packages `npx` runs);
  - from pnpm, the store, never `$PNPM_HOME` (global programs).

  Each resolved folder passes the same check as `sandboxWritable`. It must exist, and it may not be the home folder, or be, hold or sit inside a protected place, a configuration place, an engine's folder or Flint's folder. A folder that fails is left out, with a note. The list lives in `internal/extensions/sandbox` next to `ProtectedPaths` and `ConfigPlaces`, because it is a security boundary and not a preference. The user adds anything else through `sandboxWritable`.
- **Commits on a sandboxed task's branch are not signed.** With `commit.gpgSign` (GPG or SSH signing), `git commit` needs `~/.gnupg`, `~/.ssh` or an agent's socket. The sandbox closes all three, so the commit fails and the task cannot finish. A confined task chat's environment therefore sets `commit.gpgSign=false` and `tag.gpgSign=false` through `GIT_CONFIG_COUNT` (added after any entries Flint's environment already has). The user signs when they merge or squash. The docs and the chip's tooltip say so. This is not a weaker sandbox: signing could not work there anyway.
- **Workspace chats: the agent never writes `.git`.** The [original design](agent-sandbox.md#decisions) left workspace chats out because Landlock can only grant `.git` whole, `hooks` and `config` included, and git keeps its lock files at the top of `.git`. The options were:
  - **Grant `.git` whole.** Rejected. The agent could add a hook or set `core.fsmonitor`, `core.sshCommand`, a credential helper or `core.hooksPath` in `.git/config`, and the user's next `git status` (or a shell prompt's), commit or push would run it with the user's rights.
  - **Git through Flint's own tools** (an acting MCP tool `git_commit`). Rejected for this version. It is a new acting tool with its own approval flow, and the commit would run outside the sandbox with hooks the agent may have edited (a `core.hooksPath` inside the folder, such as husky's).
  - **`.git` read-only, chosen.** The agent reads git (`status`, `diff`, `log`, `show`, `blame`) and edits files. The user commits from the Git panel or the terminal, and reviews what they commit. This is the "edits files and Flint/the user commits" option, and it is the simplest one that holds: git's data, hooks and config are out of the agent's reach entirely.
- **How `.git` becomes read-only inside a writable folder.** Landlock cannot deny anything inside a folder it allows. On Linux, Flint therefore makes `<folder>/.git` a **read-only bind mount** in the agent's own mount namespace, which stage 2 of the launcher sets up before it applies Landlock. That stage already exists for private terminals and the private network.
  - After Landlock is applied, the agent cannot change mounts (Landlock refuses mount and umount to a confined process), and its capabilities are dropped.
  - A mount point cannot be renamed or removed (`EBUSY`), so `mv .git x` fails too.
  - On macOS the profile denies writing, creating, renaming and removing `.git`, in any letter case. This is the same rule `DenyWrite` already applies for script steps.

  This needs unprivileged user namespaces on Linux. Where they are not allowed (`user.max_user_namespaces=0`, Ubuntu's `apparmor_restrict_unprivileged_userns`), a workspace chat with the setting on does not start, and Settings shows the option as unavailable, with the reason.
- **Workspace chats only in a folder whose top holds `.git`.** The read-only mount needs something to mount over. More importantly, an agent that can create `<folder>/.git` (`git init`, or a `.git` file pointing at a repository of its own) controls the repository that every later git in the folder uses. On macOS the profile could deny the missing path, but Linux cannot mount over a path that does not exist. So, on both systems, a workspace chat with the setting on starts only when the chat's folder is the top of a git working tree: `.git` is a folder, or for a linked worktree a file whose git folder lies outside the folder anyway. A symbolic link named `.git` is refused. A chat in any other folder (a subfolder of a repository, a folder without git) does not start, with the reason. [Not yet](#not-yet) lists those folders.
- **Workspace chats: Flint does not run what the agent wrote by itself, but the folder stays yours.** In a task's worktree, Flint runs nothing of the folder's own code unconfined (`runTrusted`). A workspace folder is where the user works, so its language servers, terminals and run configurations keep running. The design closes only what Flint itself would run there without the user asking:
  - Flint's headless agents (commit message, inline edit) load no project agent settings there, because a confined agent may have written `.claude/settings.json` hooks.
  - Flint's own git runs no hooks in a confined workspace folder while a confined chat runs there: a hook in the read-only `.git/hooks` may run a tracked script, a pre-commit configuration or lefthook, which the agent can edit.
  - Flint runs no git in a subfolder that holds a `.git` of its own: the agent may have planted one there. This holds while a chat runs there and, while `sandboxWorkspaceChats` is on, for every folder outside a task's worktree (as for the headless agents), also after the chat ended or Flint restarted: the confined folder is not remembered, so the top is the outermost folder from the subfolder up that has a `.git`, and a nested repository you made yourself is refused too.
  - Flint's acting MCP tools refuse calls from a confined chat, as they do in task worktrees.

  What the user runs is the user's decision, as with any code the agent wrote. The docs list it under [What is not protected](#security).
- **Opt-in for workspace chats.** A workspace chat that can no longer commit is a change in how people work with agents. It needs the user's decision, so the default is `"off"`, for new installations too.
- **One set of sandbox settings.** Writable folders, local sockets, the network and the build caches apply to task chats and workspace chats alike. The new key sits with the others under `agentTasks`. It is not under `agents`: `agents` is the map of agent CLIs by name, so `agents.workspaceSandbox` would read as an agent called `workspaceSandbox`. In Settings, the sandbox options become one **Sandbox** group on the Agent tasks page.

## Settings

In `agentTasks` (`internal/settings/tasks.go`):

| Key | Type | Default | |
|---|---|---|---|
| `agentTasks.sandbox` | `""` \| `"auto"` \| `"on"` \| `"off"` | `""` | `""` (or missing) is this installation's default, recorded in `state.json`: `"auto"` for new installations, `"off"` for existing ones. `"auto"` is on where `sandboxAuto` allows it (Linux with Landlock and seccomp), and off elsewhere, with the reason. `"on"` always confines, and a chat that cannot be confined does not start. An unknown value reads as `"on"`, as today, and cannot be saved. |
| `agentTasks.sandboxCaches` | `"separate"` \| `"yours"` | `"separate"` | Where a confined agent's build tools keep their caches: folders of their own (`"separate"`), or your own cache folders from the fixed list (`"yours"`). An unknown value reads as `"separate"`, which grants less. |
| `agentTasks.sandboxWorkspaceChats` | `"off"` \| `"on"` | `"off"` | Confine the agent of every chat in a workspace folder (not in a task's worktree) too. Its folder is writable and its `.git` is not. The chat starts only at the top of a git working tree, and on Linux only where user namespaces are allowed. Otherwise the chat does not start. An unknown value reads as `"on"`. |

`sandboxWritable`, `sandboxLocalSockets`, `sandboxNetwork` and `sandboxAllowedHosts` are unchanged and apply to both kinds of chat. The allowlist's own rules (Linux only, seccomp, user namespaces, no local sockets) are checked in the same way for a workspace chat.

**One decision function.** `sandboxMode(value, installDefault, goos string, s sandbox.Support) (on bool, why string)` lives in `agents_sandbox.go`. It is pure and table-tested:
- `"on"` or an unknown value gives true.
- `"off"` gives false.
- `""` takes `installDefault`. A missing marker counts as `"off"`, but the App always writes the marker before it reads settings.
- `"auto"` gives `sandboxAuto(goos, s)`: on Linux, `s.Available && s.SocketFilter`; on darwin, false, with "off by default on macOS: Claude Code keeps its login in the Keychain, which the sandbox closes"; elsewhere, false, with `s.Reason`.

Every reader goes through `a.tasksConfined()`, which calls `sandboxMode` with the current settings, the marker and `probeSandbox()`: `agentSandbox`, `sandboxedWorktree`, `untrusted` and Settings. `AgentTasks.Confined()` goes away, so no caller can read the raw value by mistake.

Downgrading: an older Flint reads `"auto"` as on (an unknown value) and `""` as off. The release notes say so.

## What a confined workspace chat may do

As in a task chat ([agent-sandbox.md](agent-sandbox.md#what-a-sandboxed-agent-may-do)), except:

| | Task chat | Workspace chat |
|---|---|---|
| **Its folder** | the worktree (and a joint group's worktrees) | the chat's folder, the top of a git working tree |
| **Git** | the worktree's own git folder, `objects`, its branch's folder of refs | nothing: `<folder>/.git` is read-only (a read-only bind mount on Linux; a workspace chat does not start on macOS); for a linked worktree its git folder lies outside the folder and is not granted |
| **The engine's private folder** | `<common>/worktrees/<name>/flint-agent/<engine>` | `agent-homes/<hash>/<engine>` in Flint's cache folder (`os.UserCacheDir()/Flint`). `<hash>` is the first 16 hex digits of the SHA-256 of the folder's real path, so the chats of one folder share it. Only that folder is granted, never its parent |
| **Restricted Mode** | the worktree, for everything Flint runs unconfined (`runTrusted`) | unchanged: only Flint's headless agents ignore the project's agent settings, and Flint's git skips hooks from inside the folder (above) |

The private folder is made and refreshed by `agentsession.PrivateHome`, as for a task. An unconfined chat cannot resume a confined conversation, and a confined chat cannot resume an unconfined one: the transcript lives in another folder. A chat restored after the setting was switched on reopens as a new conversation. The tab says so.

## Build caches

`sandbox.BuildCaches(goos, home string, env func(string) string) []CacheFolder` (`internal/extensions/sandbox/caches.go`, pure). A `CacheFolder` is `{Tool, Var, Path}`:

| Tool | Variable (`"separate"` sets it; `"yours"` reads it) | Default, Linux | Default, macOS |
|---|---|---|---|
| Go builds | `GOCACHE` | `$XDG_CACHE_HOME/go-build`, else `~/.cache/go-build` | `~/Library/Caches/go-build` |
| Go modules | `GOMODCACHE` | first entry of `$GOPATH` + `/pkg/mod`, else `~/go/pkg/mod` | same |
| npm | `npm_config_cache` | `~/.npm/_cacache` (yours); the folder itself (separate) | same |
| pnpm | `npm_config_store_dir` | `$XDG_DATA_HOME/pnpm/store`, else `~/.local/share/pnpm/store` | `~/Library/pnpm/store` |
| yarn | `YARN_CACHE_FOLDER` | `$XDG_CACHE_HOME/yarn`, else `~/.cache/yarn` | `~/Library/Caches/Yarn` |
| pip | `PIP_CACHE_DIR` | `$XDG_CACHE_HOME/pip`, else `~/.cache/pip` | `~/Library/Caches/pip` |
| cargo | `CARGO_HOME` (separate) | `$CARGO_HOME/registry` and `$CARGO_HOME/git`, else under `~/.cargo` (yours) | same |

- **`"separate"`**:
  - The App makes `agent-caches/<tool>` (0700) in Flint's cache folder for each tool. It grants each folder on its own, never `agent-caches` itself, so an agent cannot replace one with a link.
  - The confiner sets the variables on the command line it wraps. The variables only point the tools at their folders. The boundary is still the sandbox: an agent that sets `GOCACHE=~/.cache/go-build` again is refused the write.
  - `CARGO_HOME` moves cargo's whole home. A confined cargo therefore does not read `~/.cargo/config.toml` (registry mirrors) or `credentials.toml`. Programs in `~/.cargo/bin` stay on `PATH`. See [Unverified](#unverified-behaviour-to-check-before-the-step-that-relies-on-it) for rustup.
  - The caches are shared by all confined agents. One confined agent can feed another a wrong cached test result, but nothing reaches an unconfined build.
- **`"yours"`**: the resolved, existing folders are added to the policy's writable folders (`AgentRequest.Caches`, checked like `Writable`). Each one that is left out because it is protected or a configuration place gets a note; a folder that does not exist (a tool the user does not use) is left out silently, and Settings lists it as "not there yet". No variable is changed.
- Settings lists the resolved folders under the option, each marked as granted, missing or refused with its reason, from a bound `SettingsAPI.AgentSandboxCaches()`. Under **Your own caches** it says: "A confined agent can then change what your own builds load from these caches (compiled Go packages, downloaded sources, built wheels): choose it only if you would run the agent's builds anyway."

## How it is built

**`internal/extensions/sandbox`**:
- `caches.go`: `CacheFolder`, `BuildCaches` (above), and `CacheVars(dir string) []string`, the `"separate"` variables for a folder of folders.
- `Policy.ReadOnly []string`: paths inside `Write` that the process may read but not change, create, rename or remove.
  - On darwin, the profile denies them as it denies `DenyWrite`, in any letter case.
  - On Linux, `LinuxRules.ReadOnly` lists them. Stage 2 bind-mounts each one over itself, then remounts it `MS_BIND|MS_REMOUNT|MS_RDONLY|MS_NOSUID|MS_NODEV`, before Landlock. Any `ReadOnly` path turns on the user and mount namespace (`CLONE_NEWUSER|CLONE_NEWNS`, with `CLONE_NEWNET` too when the network is private), with `/` made private first, as `privateTerminals` does. A path that is missing, or that is a symbolic link, fails the launch.
  - `wrap` refuses a policy with `ReadOnly` on Linux when `Support.ReadOnly` is false, and on any other system.
- `Support.ReadOnly`, `ReadOnlyReason`: filled in by `ProbeReadOnly()`, which uses `probeNamespaces` with a read-only mount over a temporary folder and `ProbeOnly`. The result is cached like `ProbeTerminals`. It is always true on darwin.
- `AgentRequest` grows `ReadOnly []string` (each must sit inside a worktree, exist and not be a link, or `BuildAgent` errors) and `Caches []string` (granted like `Writable`, as kind `"cache"`). `AgentWhat` gains `"cache"`. A worktree with no `GitWrite` is allowed: a workspace chat has none. Script policies are unchanged. They keep `DenyWrite` and the fingerprint.

**The App** (`agents_sandbox.go`, and a new `agents_sandbox_workspace.go`):
- `a.agentSandbox(ctx, cwd, engine, def)`:
  - When `cwd` is in a task's worktree and `a.tasksConfined()`, it builds the task chat's sandbox as today, plus the caches and the git signing variables.
  - When `cwd` is in no task's worktree and `sandboxWorkspaceChats` is `"on"`, it calls `a.workspaceSandbox(ctx, cwd, engine)`.
  - Otherwise it returns nil.
  - The errors end with the setting that applies: "switch off “Confine chats in workspace folders” …" for a workspace chat.
- `a.workspaceSandbox` probes the sandbox, and on Linux `ProbeReadOnly`. It then:
  - checks `cwd/.git` with `os.Lstat` (a folder, or a regular file; not a link, not missing);
  - makes the engine's private folder in `agent-homes/<hash>/<engine>`;
  - builds the policy with `Worktrees: [{Path: cwd, Workspace: true}]` (`BuildAgent` refuses a workspace folder that is, holds or sits inside a `ConfigPlaces` or `EngineRoots` entry, as given or with links resolved, so a version-controlled `~/.claude` or `~/.config/nvim`, or a dotfiles repository that `~/.zshrc` links into, does not start), `ReadOnly: [cwd/.git]` and the caches, and the allowlist exactly as for a task (`allowlistSupport`, `newChatEgress`, the MCP port forwarded);
  - records the folder in `a.confinedFolders` (by real path; it is needed by the git guard and the headless agents and is dropped with the last confined chat of the folder);
  - returns the `chatSandbox`.

  It marks no task, and the folder does not become Restricted Mode.
- `sandboxView` adds "git: read only (you commit)" for a workspace chat, "build caches: separate" or the list for yours, and "commits are not signed" for a task chat.
- **The marker and the notice.** At startup, before anything writes `state.json`, `loadState` reports whether the file existed, and `loadStartupSettings` whether `settings.json` did. When `appState.AgentSandboxDefault` is empty, the App sets it as described in [Decisions](#decisions) and saves it. `appState.AgentSandboxNotice` is `""`, `"pending"` or `"done"`. The App sets `"pending"` with an `"off"` marker. The UI asks `SettingsAPI.AgentSandboxNotice() bool`, which is true when the notice is pending, the effective mode is off and `sandboxAuto` allows it here. `AnswerAgentSandboxNotice(turnOn bool)` saves `agentTasks.sandbox: "on"` when asked and sets `"done"`.
- **Flint's own runs in a confined workspace folder** (a folder in `a.confinedFolders`; the hooks check below holds only while a confined chat runs there; the planted-repository check below holds while the setting is on, and a hook the agent wrote in a `core.hooksPath` folder runs again when the user commits after it ends):
  - `headless`: the commit message and inline edit agents get `untrusted = true` for project settings (`--setting-sources user`; for Codex, the project's configuration is not loaded) through a new `a.untrustedAgentRun(dir)`. `untrustedRun` is left as it is, because it also gates language servers.
  - `git.Untrusted(dir)` is also true in any confined workspace folder, so git runs with `core.hooksPath=/dev/null`.
  - `git.Guard` (`plantedRepository`) refuses when a `.git` entry exists in any folder between `dir` and the top: "the agent made a repository in <sub>: Flint will not run git there". It holds while `sandboxWorkspaceChats` is on for any dir outside a task's worktree, with no chat running too (after `forgetChat` or a restart), and always while a confined chat runs there. Without a remembered folder the top is the outermost folder from `dir` up that has a `.git`.
  - `approveAction` refuses a call whose calling chat is confined (its id is in `chatSandboxes`), whatever the root, before it asks anything.

**`SettingsAPI.AgentSandboxSupport()`** gains these fields:
- `TasksOn` (the effective mode) and `DefaultOn`, `DefaultReason` (what `""` means here, and why it is off);
- `Workspace`, `WorkspaceReason` (Linux: `ProbeReadOnly`).

**Frontend**:
- `lib/agentSandbox.ts` (pure, `node:test`) holds the Settings texts: the switch's line ("On by default on this system", "Off by default here: <reason>"), the workspace line, the caches list and its warning, and the notice's text.
- Settings ▸ Agents ▸ Agent tasks gets a **Sandbox** group:
  - **Run agent tasks in a sandbox**: a switch showing the effective state. A toggle saves `"on"` or `"off"`.
  - **Confine chats in workspace folders**: a switch, unavailable with the reason where `Workspace` is false.
  - **Build caches**: Separate for confined agents, or Your own caches, with the list.
  - The existing writable folders, local sockets and network options.
- The notice is a bar in `Overlays.tsx` with **Turn on**, **Not now** and a link to the guide. It is shown once per installation.
- The chat header's **Sandboxed** chip is unchanged. Its tooltip lines come from `SandboxView` as today.

## When the sandbox is not available

- **`agentTasks.sandbox` at `""` or `"auto"` on a system `sandboxAuto` refuses**: task chats run unconfined, as before. Settings shows the switch off, with "Off by default here: <reason>". This is the requested "default stays off where unavailable", and the one case where Flint runs an agent unconfined while the value is not `"off"`. The chip is absent, as for any unconfined chat.
- **`"on"`**: unchanged. The chat does not start, with the message in [agent-sandbox.md](agent-sandbox.md#when-the-sandbox-is-not-available).
- **`sandboxWorkspaceChats: "on"`**: a workspace chat does not start on macOS (see [Not yet](#not-yet)), when this system has no sandbox, when user namespaces are not allowed (Linux), when its folder's top has no `.git` or it is a link, or when anything else cannot be granted. The message names the reason and ends with "switch off “Confine chats in workspace folders” in Settings ▸ Agents ▸ Agent tasks to run them without it". It reaches the user where the chat was asked for (the chat tab, `start_agent`, a resume), and nothing falls back to an unconfined start.

## Security

- **What it adds.** On a new Linux installation, every agent task's agent is confined from the first task. With the workspace setting on, every chat agent Flint starts in a workspace folder (orchestrated children and reviewers included) is confined. It cannot read keys and credentials, write outside its folder, or reach local sockets, and its network is limited if the allowlist is chosen.
- **Git cannot be turned against the user.** A confined workspace agent cannot write `.git`: no hook, no `config` (`core.fsmonitor`, `core.sshCommand`, credential helpers, `core.hooksPath`), no index or refs. It cannot replace `.git` (a mount point; a profile deny). Flint's own git skips hooks from inside the working tree while a confined chat runs there, and, while the workspace setting is on, refuses a repository planted in a subfolder even after the chat ended or Flint restarted.
- **Caches cannot be turned against the user by default.** `"separate"` caches are read only by confined agents. `"yours"` is a way out, and Settings and the docs say so.
- **Flint decides, from the folder.** Whether a chat is confined, and how, comes from its folder and the user's settings (`settings.json`, never a project's). The UI, a workflow file, a defined agent and an agent's tool call cannot ask for less.
- **Bounded.** The cache list, the read-only `.git`, the protected places and the configuration places are constants.

**What is NOT protected**, in the docs as plainly as in [agent-sandbox.md](agent-sandbox.md#security):
- **A workspace folder's code, when you or your tools run it.** A confined workspace agent writes the folder you work in. Your language servers, terminals, run configurations, builds and tests run what it wrote with your rights. That includes language servers that build on their own: rust-analyzer's build scripts and proc macros, and TypeScript plugins named in `tsconfig.json`. So do an agent CLI you start in a terminal there, which loads the project's `.claude/settings.json` hooks or `.mcp.json`, other editors' `.vscode` and `.idea` tasks, and git hooks from a `core.hooksPath` inside the folder (husky) when you commit. The stronger boundary is an agent task: its worktree stays in Restricted Mode for Flint until you merge.
- **Repositories it creates in subfolders.** The agent can make `sub/.git` with a configuration that runs commands (`core.fsmonitor`). Flint's git refuses to run there, but your shell's git prompt in `sub/` would run it.
- **A repository whose configuration includes a file from the folder** (`[include] path = ../project.gitconfig`): the agent can change that file.
- **Your own caches** with `"yours"` (above). Another confined agent's cache entries with `"separate"`.
- **On a system where the default is off**, nothing changes. Settings and the chat's missing chip say so.
- Everything listed in [agent-sandbox.md](agent-sandbox.md#security) and [agent-network.md](agent-network.md#security) for task chats still holds.

## Tests

No test needs a real agent or the network. They use fakes on `PATH` and `FLINT_CONFIG_DIR` in a temporary folder, as in agent-sandbox.md.

- **`settings`**:
  - Defaults: `sandbox` is `""`, `sandboxCaches` is `"separate"`, `sandboxWorkspaceChats` is `"off"`.
  - `normalize` keeps `""`, `"auto"`, `"on"` and `"off"`, and reads an unknown `sandbox` or `sandboxWorkspaceChats` as `"on"` and an unknown `sandboxCaches` as `"separate"`.
  - Saving an unknown value is refused.
  - A version 1 file with `"sandbox": "off"` stays `"off"`, and one without the key loads as `""`.
- **The marker** (App, table over what existed before the start):
  - No `settings.json` and no `state.json` gives `"auto"`.
  - `state.json` only, `settings.json` only, or both give `"off"` and the notice `"pending"`.
  - The marker, once set, is never changed: a later start with both files present keeps `"auto"`.
  - A deleted `settings.json` keeps the installation's default.
- **`sandboxMode`**: a table of value × marker × goos × support. `"auto"` is on for Linux with seccomp, off without seccomp, off on darwin and elsewhere, each with its reason. `""` follows the marker. `"on"` and unknown values are on everywhere.
- **The notice**: shown only when pending, effectively off and allowed here. **Turn on** saves `"on"` and sets `"done"`. **Not now** sets `"done"` and saves nothing. It is not shown again after either answer.
- **`BuildCaches`**, on every system for linux and darwin:
  - It gives the defaults with an empty environment, and each variable is honoured.
  - The paths are clean and absolute, resolved through `Resolve`.
  - No entry is the home folder, `$GOPATH`, `~/.cargo`, `~/.npm` or `$PNPM_HOME`.
  - A property test over every entry, with the environment pointing each variable at `~/.ssh`, `~/.config/x`, `~/.claude`, `~/.cargo`, Flint's folder and the home folder: what `BuildAgent` grants from `Caches` is never within `ProtectedPaths` or `ConfigPlaces`, never holds one, and never names a program folder. Each refused one has a note.
  - `CacheVars` sets exactly the table's variables.
- **`BuildAgent`**:
  - A workspace request (no `GitWrite`, `ReadOnly: [<folder>/.git]`) writes the folder and puts `.git` in `ReadOnly`.
  - `ReadOnly` outside the worktree, missing, or a link is an error.
  - The darwin profile denies `.git` (any case) after the folder's write allowance.
  - Protected paths stay closed with the folder writable.
  - `Caches` are granted as kind `"cache"`.
- **The App, workspace chats**:
  - With the setting on, a chat in a workspace folder is started through the confiner, with the engine's variable naming `agent-homes/<hash>/<engine>`, and its `SessionInfo.Sandbox` says git is read-only.
  - Folders without `.git`, with `.git` as a link, and subfolders of a repository start no process and return the message.
  - With the probe unavailable, or `ProbeReadOnly` false on Linux, no process starts (fail closed).
  - With the setting off, nothing is confined.
  - A task worktree still gets the task sandbox.
  - The allowlist applies to a workspace chat (its proxy is started and forwarded) and is refused there as for tasks.
  - The headless commit message agent in a confined workspace folder runs with project settings off.
  - `git.Untrusted` is true in a confined folder whatever the hooks' place.
  - `git.Guard` refuses a dir under a planted `sub/.git`.
  - `approveAction` refuses a confined workspace chat's call.
- **The App, task chats**:
  - With the marker `"auto"` and a supporting probe, a task chat is confined with no setting saved.
  - With a probe without seccomp, it is not, and Settings' reason says why.
  - With `"separate"`, the confiner's environment has the cache variables, and the folders exist and are granted one by one.
  - With `"yours"`, no variable is set and the list is granted.
  - `GIT_CONFIG_COUNT` carries `commit.gpgSign=false` after an existing count.
- **Linux launch tests** (skipped without Landlock or user namespaces, like `agent_launch_linux_test.go`), with a fake agent under a workspace policy, a temporary `HOME` and a real `git init` folder:
  - It writes a new file in the folder and in a subfolder.
  - It is refused writing `.git/hooks/pre-commit`, `.git/config` and `.git/index.lock`, and `mv .git x` and `rm -rf .git`.
  - Real `git status` and `git diff` succeed under the policy, and `git commit` fails.
  - It cannot read a fake `~/.ssh/id_ed25519`, write `~/.claude/settings.json`, or open a Unix socket.
- **Linux launch test, task chats**: a real `git commit` with `commit.gpgSign=true` in the fake home's `.gitconfig` succeeds under the task policy with the signing variables, and goes unsigned. A `go env GOCACHE` under `"separate"` names the agent cache folder, and a write there succeeds.
- **Frontend**: `lib/agentSandbox.test.ts` for the new Settings lines, the caches list and warning, the notice text, and the workspace line with and without the reason.

## Upgrade and release notes

The pull request's **Release notes**, with an `### Upgrade notes` part (docs/DEVELOPMENT.md, "Release notes"):

> **Agent tasks run in the sandbox by default on new installations** (Linux with Landlock and seccomp). Their builds get cache folders of their own (Go, npm, pnpm, yarn, pip, cargo), or your own caches in one click, and commits on a sandboxed task's branch are not signed. **Chats in workspace folders can be confined too** (Settings ▸ Agents ▸ Agent tasks ▸ Sandbox ▸ Confine chats in workspace folders): the agent edits the folder and cannot write `.git`, so you commit.
>
> ### Upgrade notes
> - **Nothing changes for an existing installation**: if you never turned on "Run agent tasks in a sandbox", it stays off. Flint offers once to turn it on where your system supports it. Your answer is kept, and you can change it any time in Settings.
> - **If the sandbox was already on**, confined agents now use cache folders of their own by default. A build cache you added to the writable folders is no longer used by Go, npm, pnpm, yarn, pip or cargo, and the first build is slower. Choose **Your own caches** to keep the old speed (Settings says what that allows).
> - On macOS the default stays off in this version: Claude Code keeps its login in the Keychain, which the sandbox closes.
> - Going back to an older Flint: it reads the new value `"auto"` as on, and an unset value as off.

`site/reference/troubleshooting.md` gets two entries: "A sandboxed agent's build fails with permission denied" (the caches option, writable folders) and "A workspace chat does not start" (the reasons above).

## Documentation to update with the code

- `docs/design/agent-sandbox.md`:
  - The intro and **Decisions**: "Opt-in, off by default" becomes "On by default on new Linux installations" and points here.
  - "Agent tasks only" points here.
  - The **Settings** table gets the new values and keys.
  - **Not yet**: "Every chat" narrows to what is left (below).
- `site/guides/ai-agents.md`, "The sandbox for agent tasks":
  - the default and the notice;
  - the caches option (replacing "Common folders to add");
  - unsigned commits;
  - a new "Confined chats in workspace folders" part: what it does, `.git` read-only and committing yourself, the git-top requirement, user namespaces, and what is not protected.
- `site/reference/settings.md`: the `agentTasks` keys and the example line.
- `site/why-flint.md`:
  - Line 76: agent tasks are sandboxed by default on Linux, and workspace chats can be.
  - Line 100: "You need every agent confined" says what remains. Workspace chats are opt-in and cannot commit. macOS is not on by default. Agents in terminal tabs and Flint's headless agents are not confined.
- `site/guides/workflows.md`: agent steps are sandboxed by default on new Linux installations.
- `site/reference/privacy-and-security.md`.
- `docs/FEATURES.md`: Agent tasks, Agent chat.
- `docs/ARCHITECTURE.md`:
  - the sandbox paragraph (`Policy.ReadOnly`, workspace chats);
  - the stored files table: `state.json` `agentSandboxDefault` and `agentSandboxNotice`, and `agent-caches/` and `agent-homes/` in Flint's cache folder (removed by nothing; safe to delete; deleting `agent-homes` loses confined workspace chats' history).

## Unverified behaviour to check before the step that relies on it

- **A hard link into `.git` on macOS.** On Linux the read-only bind mount makes `ln .git/config x` fail (`EXDEV`). On macOS `.git` is only a profile deny, and nothing shows that a hard link to a file in it, then written through the link, is refused. Until a darwin launch test checks it, `workspaceSandbox` refuses on macOS (fails closed, naming the way out).

- **git without its locks.** That `git status` and `git diff` succeed with `.git` read-only and only skip the optional index refresh (Flint's own git sets `GIT_OPTIONAL_LOCKS=0`; the agent's does not). Checked by the launch test. If `status` fails, the confiner sets `GIT_OPTIONAL_LOCKS=0` for workspace chats.
- **Read-only bind mounts and Landlock together.** That a Landlock rule on the folder still covers the bind-mounted `.git` for reading (the walk crosses the mount point upward), and that `mount` and `umount` are refused after `landlock_restrict_self` with capabilities dropped. Checked by the launch test.
- **npm with only `_cacache`** (`"yours"`): that npm warns and goes on when it cannot write `~/.npm/_logs`. If it fails, the confiner sets `npm_config_logs_dir` to the temporary folder.
- **cargo with `CARGO_HOME` moved** (`"separate"`): that rustup's `cargo` proxy still finds its toolchains (through `RUSTUP_HOME`). If not, cargo leaves the `"separate"` list and is only in `"yours"`.
- **Claude Code and Codex resuming in `agent-homes`**: as for task chats ([agent-sandbox.md](agent-sandbox.md#unverified-behaviour-to-check-before-the-step-that-relies-on-it)).

## Not yet

- **Workspace chats on macOS**, once the hard-link behaviour above is checked.

- **macOS on by default**, once Claude Code's Keychain login inside the profile is checked and dealt with (one row of `sandboxAuto`).
- **Workspace chats in other folders**: a subfolder of a repository or a folder without git (needs a way to keep `.git` from being created there on Linux).
- **Committing from a confined workspace chat**: an acting `git_commit` tool that runs git with hooks off and the user's approval, or a per-chat staging area.
- **Resuming an unconfined conversation in a confined chat** (copying its transcript into the private folder).
- **Confining Flint's headless agents** (commit messages, inline edits) and agents started in terminal tabs.
- **Read-only agent configuration in workspace folders** (`.claude`, `.mcp.json`, `CLAUDE.md`), which Linux can only protect where they already exist.
- **`ReadOnly` for script steps on Linux** (today `DenyWrite` is enforced on macOS only, plus the fingerprint).
- **More tools in the cache list** (Gradle, Maven, Bundler, Composer, Hex) and per-task separate caches.
- Everything else in [agent-sandbox.md, Not yet](agent-sandbox.md#not-yet) and [agent-network.md, Not yet](agent-network.md#not-yet).
