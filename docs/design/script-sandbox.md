# Script-step sandbox that test suites can live with

A workflow's script step runs in the operating system's sandbox by default ([workflows.md, "Sandbox"](workflows.md#sandbox)). Building Flint with Flint showed that an ordinary test suite cannot pass in it on Linux ([discovery, item 4 and decision 2](../discovery/2026-11-29-dogfooding.md)). With `workflows.sandbox` on, Flint's own `go test ./...` failed in three ways:

- terminal tests could not open `/dev/ptmx`;
- every `httptest` server failed with `socket: permission denied` on `[::1]:0`, because "no network" also closes loopback;
- `/tmp` was refused outright ("the temporary folder /tmp is not granted: it contains …") because Flint's configuration folder lived under `/tmp`, so `go` could not make its work folder. Moving `TMPDIR` into the worktree broke other tests: Unix socket paths grew past 108 bytes, and temp folders ended up inside a git repository.

The only way out was to switch the sandbox off, which defeats the point of having one.

This design keeps the sandbox's guarantees and removes those three obstacles. It also makes a failure say which of them it hit and which setting allows it:

1. **A private temporary folder per script step.** It has a short path, sits outside any repository and outside Flint's folder, is `0700`, is removed when the step ends, and `TMPDIR`, `TMP` and `TEMP` point at it.
2. **Loopback networking as its own level** of `sandboxNetwork`: `"off"`, `"loopback"` (the new default) or `"on"`. On Linux the step gets its own private loopback in a new network namespace. On macOS `sandbox-exec` limits it to `localhost`. Unix sockets get their own switch, `sandboxLocalSockets`, as agent tasks already have.
3. **Pseudo-terminals** behind an option, `sandboxTerminals`. It is off by default because it is not as harmless as it looks (see [Security](#security)).
4. **A hint that names the cause.** When a sandboxed step fails, Flint reads its output for a refused `/dev/ptmx`, a refused socket, an unreachable network, or a refused write outside the writable set. The hint names what was refused and the setting that allows it.

Everything else is unchanged. Keys, credentials, history and Flint's folder stay unreadable. Writes go only to the worktree, the step's temporary folder, the shared temporary folders that can be granted, and the user's folders. The macOS write denials and the fingerprint check of `WorktreeProtected` are unchanged.

## Decisions

- **One three-valued `sandboxNetwork`, not a second boolean.** `sandboxLoopback` next to `sandboxNetwork` would allow a meaningless pair (network on, loopback off) and makes the UI two switches for one question. A string with three values says what the step can reach. Old files keep working:
  - `true` reads as `"on"`.
  - `false` reads as `"loopback"`. It was the default and the only way to say "no Internet", and loopback does not open the Internet.
  - An unknown string reads as `"off"`. For the network the closed value is the safe one. For `sandbox` itself, by contrast, an unknown value reads as on.
- **Loopback on Linux is a private network namespace, not Landlock rules.** Landlock's network rules (ABI 4, Linux 6.7) filter TCP `bind` and `connect` by **port only**, never by address, so they cannot say "loopback only". They do not cover UDP or Unix sockets either. seccomp cannot read the address behind `connect`'s pointer. A new user and network namespace has only `lo`, so nothing outside is reachable, whatever the protocol: TCP, UDP, ICMP, raw sockets. Abstract Unix sockets are per network namespace too, so they are cut off as well. This is the only way to enforce "loopback only" without a supervisor process or root.
- **Default `"loopback"` only where it can be enforced.** Unprivileged user namespaces can be switched off: `user.max_user_namespaces=0`, Ubuntu's `kernel.apparmor_restrict_unprivileged_userns`, or a container's seccomp profile. Flint probes once whether a namespace can be made and its `lo` brought up. Where it cannot, `"loopback"` falls back to **no network**, not to full network. The run tab's first line and the failure hint say why and that only `"on"` would allow sockets there. On macOS the profile always enforces it.
- **Private loopback, not the computer's.** On Linux the step cannot reach services listening on the computer's own `localhost`, such as a database in Docker, a dev server, or Flint's own MCP server. That is a security gain, and it is documented: a test that needs such a service needs `"on"`. macOS cannot make a private loopback: there `"loopback"` reaches the computer's `localhost`, and the docs say so.
- **Unix sockets stay off unless asked for.** With `sandboxLocalSockets` a script can connect to any pathname socket it can reach. On Linux before Landlock ABI 9, and on macOS, that includes Docker's socket (root on many machines), `ssh-agent`, `gpg-agent` and the session bus (which reaches the keyring's secrets). This is the agent-task sandbox's rule (`agentTasks.sandboxLocalSockets`), applied to script steps. `"on"` still implies local sockets, as today.
- **Pseudo-terminals behind an option, off by default.** The task assumed `/dev/ptmx` does not widen file access. It does. New ptys appear as `/dev/pts/N` with unpredictable numbers, so allowing them means granting `/dev/pts`. That folder also holds the user's other terminals (mode `620`, same user): a script could read what the user types in another terminal or print into it. A private `devpts` instance closes this where a user namespace can be made: the step then gets a mount namespace of its own with a new `devpts` on `/dev/pts`, which holds none of the user's terminals (see [Pseudo-terminals](#pseudo-terminals)). Where it cannot (no unprivileged user namespaces, macOS), the run tab, the settings hint and the docs say plainly that the step can open the user's other terminals. Flint's own pty tests already skip, rather than fail, without `/dev/ptmx` (`internal/terminal/pty_test.go`, `internal/runner/env_test.go`).
- **The private temporary folder lives under `/tmp`, not the worktree.** `/tmp` gives a short path (`/tmp/flint-step-1234567890`, 26 bytes, leaving room for Unix sockets under Go's `t.TempDir()`), outside any repository. `$TMPDIR` is used only when `/tmp` is missing. On macOS this is `/private/tmp`, not the long per-user `/var/folders/…/T`. The shared temporary folders are still granted when they can be (some tools hard-code `/tmp`). When one cannot be granted, it gets the existing note and nothing fails: `TMPDIR` now points somewhere writable.
- **The hint is computed where the policy is known.** The main package knows the policy (what is writable and what is protected) and the step's output. A pure `sandbox.Explain` turns the two into causes. The workflows engine turns causes into sentences naming its own settings. Agent tasks can reuse `Explain` later.
- **No new dependency, no cgo, no helper binary.** The namespace stage is the launcher's own (`golang.org/x/sys/unix` and `os/exec`'s `SysProcAttr`).

On Windows, with no sandbox, a script step whose `workflows.sandbox` is on runs only after the user's script-step switch (Settings ▸ Windows), then like `workflows.sandbox` off with the per-checkout OK: see [windows.md](windows.md#precedence).

## What a sandboxed script step may do

| | Allowed | Not allowed |
|---|---|---|
| **Read** | What the user can read | `ProtectedPaths` and the background host's run directory, as today |
| **Write** | The worktree (but `WorktreeProtected`), **its private temporary folder**, the shared temporary folders that can be granted (`$TMPDIR`, `/tmp`, `/dev/shm` on Linux), `sandboxWritable`, `/dev/tty`; with `sandboxTerminals`, `/dev/ptmx` and `/dev/pts` | Everything else |
| **Network** | `"off"`: nothing. `"loopback"` (default): its own loopback (Linux) or `localhost` (macOS). `"on"`: everything | With `"loopback"` on Linux: the computer's `localhost` services and anything outside, for every protocol |
| **Unix sockets** | With `sandboxLocalSockets`, or with `"on"`: pathname sockets the file rules let it reach, and abstract sockets it created itself | Otherwise: `socket(AF_UNIX)` is refused (seccomp). Always (Landlock scoping from ABI 6, and the namespace with `"loopback"`): abstract sockets of other programs. `socketpair` keeps working |
| **Pseudo-terminals** | With `sandboxTerminals`: its own (a private `devpts`) where a user namespace can be made, otherwise the computer's `/dev/pts` | Otherwise: opening `/dev/ptmx` is refused |

## Settings

In the `workflows` section (`internal/features/workflows/settings.go`), next to `sandbox` and `sandboxWritable`:

| Key | Type | Values | Default | |
|---|---|---|---|---|
| `sandboxNetwork` | string (a boolean is still read) | `"off"`, `"loopback"`, `"on"` | `"loopback"` | What a sandboxed script may reach. `true` reads as `"on"`, `false` as `"loopback"`, any other value as `"off"`. Saving writes the string; `checkSettings` refuses other strings |
| `sandboxLocalSockets` | boolean | | `false` | Unix sockets in the sandbox. Implied by `"on"` |
| `sandboxTerminals` | boolean | | `false` | Pseudo-terminals (`/dev/ptmx`, `/dev/pts`; `/dev/ttys*` on macOS) |

- **Go.** `Settings.SandboxNetwork` becomes a `NetworkMode` string type with its own `UnmarshalJSON`, which accepts a boolean, so a section with the old type still decodes. The constants are `NetworkOff`, `NetworkLoopback` and `NetworkOn`. `normalizeSettings` maps an unknown value to `NetworkOff`. A missing key takes the default from `defaultSettings`.
- **The engine's options.** `scriptOptions` passes the new keys on `feature.Sandbox`:

  ```go
  type Sandbox struct {
      Network      string   // "off", "loopback", "on" (feature.Network*)
      LocalSockets bool
      Terminals    bool
      Writable     []string
  }
  ```

- **Frontend.** `features/workflows/settings.ts` makes `sandboxNetwork` a `'off' | 'loopback' | 'on'` and coerces old booleans the same way. `WorkflowsSection.tsx` replaces the "Allow network" switch with a select, **Network in the sandbox**: *None*, *Its own loopback (local test servers)*, *Full network*. Its hint reads: "On Linux the loopback is the step's own: services on this computer's localhost are not reachable. Where the system cannot make one, the step gets no network and the run tab says so. On macOS it is this computer's localhost." Two switches are added, **Unix sockets in the sandbox** and **Pseudo-terminals in the sandbox**, each with a hint that says what it opens. The sandbox row's hint and `SANDBOX_TEXT.on` in `workflows.ts` mention the temporary folder and the loopback.

## How it is built

### The private temporary folder (`features_steps_sandbox.go`)

- **Creating it.** `stepSandbox` creates the folder with `os.MkdirTemp(base, "flint-step-")` before it builds the policy. `MkdirTemp` makes a fresh `0700` folder and never reuses one. `base` is `/tmp` when it is a folder, otherwise `os.TempDir()`. The path is resolved with `EvalSymlinks`.
- **Granting it.** The folder is passed as `ScriptRequest.PrivateTemp`. `BuildScript` grants it like the worktree: it must exist, and if `refuseWrite` finds it inside a protected place it is an error. That happens only when Flint's folder is `/tmp` itself or holds it, and the message then says to move `FLINT_CONFIG_DIR`. When this check fails, the folder is removed and the step fails before anything runs.
- **Pointing tools at it.** `confine` adds `TMPDIR=`, `TMP=` and `TEMP=` the folder to each command's `Env`, after the launch's own. The runner appends `step.Env` last, and the last value of a key wins, so these override a configuration's own `TMPDIR`. The configuration cannot make a non-writable temporary folder work anyway.
- **Removing it.** `RunConfiguration` calls the step's `cleanup` once the run has ended: normally, stopped, or failed to start. `cleanup` runs `os.RemoveAll`, which removes links rather than following them. A failure to remove is logged (path through `redact`) and does not change the step's result.
- **The run tab's first line** names it: "writes only to the worktree, its temporary folder /tmp/flint-step-…, …".

### The network levels and Unix sockets (`internal/extensions/sandbox`)

- **`Policy`** gets `Loopback bool`: with `Network` false, the process gets a loopback only. `LocalSockets` is unchanged. `Build` (extensions) and `BuildAgent` never set `Loopback`, so their behaviour is unchanged.
- **`ScriptRequest`** gets these fields:
  - `Network bool`, as today, meaning `"on"`: Internet and local sockets.
  - `Loopback bool`.
  - `LocalSockets bool`.
  - `Terminals bool`.
  - `PrivateTemp string`.
- **Who decides `Loopback`.** The main package sets `Loopback` only when the user asked for `"loopback"` and `Support.Loopback` says this system can enforce it. Otherwise it leaves `Loopback` false and adds the note "network: its own loopback is not available here (<reason>): the step has no network". `wrap` refuses a policy with `Loopback` on a system without it, so a mistake fails closed.
- **`LinuxRules`** gets `PrivateNetwork bool`. With `p.Loopback` and not `p.Network`:
  - `PrivateNetwork` is true.
  - `HandledNet` is 0: TCP is free inside the namespace, which is the confinement.
  - The socket filter allows `AF_INET`, `AF_INET6` and `AF_NETLINK`, plus `AF_UNIX` with `LocalSockets`.
  - Abstract-socket scoping stays on, with or without `LocalSockets` (and in every mode, for extensions and agents too): a program reaches the abstract sockets it created, never the host's (X11's `@/tmp/.X11-unix/X0`, some D-Bus buses), which no file rule could close in the host's network namespace.
  - `"off"` and `"on"` produce the same rules as today.
- **The launcher's namespace stage** (`sandbox_linux.go`, new `netns_linux.go`). A Go process has threads, and `unshare(CLONE_NEWUSER)` refuses a process with threads. So when `spec.Linux.PrivateNetwork` is set, the launcher runs in two stages:
  1. **Stage 1** (the launcher as started; it is still unconfined Flint code) sets the resource limits and starts itself again (`/proc/self/exe --flint-sandbox-launch`). The spec, marked `Stage: 2`, goes in the launch variable. The new process gets `SysProcAttr{Cloneflags: CLONE_NEWUSER|CLONE_NEWNET, UidMappings: [{uid, uid, 1}], GidMappings: [{gid, gid, 1}], GidMappingsEnableSetgroups: false, AmbientCaps: [CAP_NET_ADMIN], Pdeathsig: SIGKILL}` (and `CLONE_NEWNS` with `CAP_SYS_ADMIN` for private terminals) and inherits stdin, stdout, stderr and the terminal. It stays in the same session and process group, so the runner's stop (the process group) and the terminal's Ctrl-C reach it directly.
     - Stage 1 ignores `SIGINT` and `SIGQUIT`, forwards `SIGTERM` and `SIGHUP`, and waits. It exits with the child's code. When a signal ended the child, stage 1 resets that signal to its default and raises it on itself, so the runner sees the same end.
     - Stage 1 reads nothing from the child and runs nothing else.
  2. **Stage 2** (in the new namespaces, its uid mapped to itself) brings `lo` up: `SIOCGIFFLAGS` and `SIOCSIFFLAGS` with `IFF_UP` on an `AF_INET` datagram socket, which it closes before the seccomp filter is installed. It then drops every capability (`dropCapabilities`), applies the rules as today (`no_new_privs`, Landlock, seccomp) and `exec`s the program.
     - **Capabilities.** A non-root user's stage 2 starts with `execve` as a non-root uid, which clears every capability the new user namespace gave, so `SIOCSIFFLAGS` would fail with `EPERM`. Stage 1 therefore passes `CAP_NET_ADMIN` as an ambient capability (Go raises it in the child after the clone, where the child holds every capability of its namespace). After `lo` is up, stage 2 clears the ambient set, drops the bounding set when it can (a launcher run as root, which would otherwise regain everything at `execve`; refusing is an error then), and sets the inheritable, permitted and effective sets to nothing. The program has no capability, which the tests check from `/proc/self/status` as root and as `nobody`. `no_new_privs` keeps them from coming back, and Landlock refuses mounts.
- **Only this mode adds a parent process.** The program is no longer the launcher's own pid: stage 1 stays as its parent. `"off"` and `"on"`, extensions and agents keep the single `exec` in place.
- **`Support`** gets `Loopback bool` and `LoopbackReason string`, filled by `ProbeLoopback()`:
  - On Linux it is a `sync.OnceValue` that runs the launcher once with a spec whose stage 2 brings `lo` up and exits 0 instead of `exec`ing (`ProbeOnly`). The probe has a 5-second limit. A failure becomes a reason: "unprivileged user namespaces are not allowed on this system (user.max_user_namespaces, or AppArmor's restriction on Ubuntu)" only when making the namespaces was refused; "the loopback of its own network namespace could not be brought up (…)" when `lo` would not come up inside them; otherwise the error.
  - It runs lazily, the first time a step asks for `"loopback"`, not at startup.
  - On macOS it is always available. `sandbox_other.go` says no.
- **`DarwinProfile`**. With `Loopback` and not `Network`, the profile has `(deny network*)` followed by:

  ```
  (allow network-bind network-inbound (local ip "localhost:*"))
  (allow network-outbound (remote ip "localhost:*"))
  ```

  - With `LocalSockets` it adds `(allow network* (local unix-socket))` and `(allow network-outbound (remote unix-socket))`.
  - `"off"` always has `(deny network*)`; with `LocalSockets` the two Unix-socket rules follow it, so Unix sockets are an exception to the denial, never a reason to leave it out (before, `"off"` with `LocalSockets` wrote no denial at all and the step had the Internet). `"on"` is unchanged: macOS cannot keep local sockets closed while it allows the network.

### Pseudo-terminals

- **`Policy.Terminals`** (scripts only).
- **Linux.** `LinuxRules` adds a file rule on `/dev/ptmx` and a folder rule on `/dev/pts`. Both get read and write rights, plus `fsIoctlDev` from ABI 5: `TIOCGPTN`, `TIOCSPTLCK` and window sizes are ioctls.
- **macOS.** The profile allows `file-write-data` on `(literal "/dev/ptmx")` and `(regex #"^/dev/ttys[0-9]+$")`. Reading is already allowed outside the closed folders. macOS has no private instance: the step can open the user's other terminals, and the run tab says so.
- **A private `devpts` on Linux** (`Support.PrivateTerminals`, `LinuxRules.PrivateTerminals`). `ProbeTerminals()` runs the launcher once, like `ProbeLoopback`, with a stage 2 that sets up private terminals and exits. Where it works, `wrap` sets `PrivateTerminals` on a policy with `Terminals`, and the launcher runs in two stages even without `"loopback"`:
  - Stage 1 adds `CLONE_NEWNS` and the ambient `CAP_SYS_ADMIN` (with `"loopback"` too, one stage 2 gets both namespaces and both capabilities).
  - Stage 2 refuses to go on in the computer's own user namespace (`/proc/self/uid_map` is `0 0 4294967295`), makes every mount private (`MS_REC|MS_PRIVATE` on `/`), mounts `devpts` on `/dev/pts` with `newinstance,ptmxmode=0666,mode=0620` (no `gid=`: the tty group is not mapped) and binds `/dev/pts/ptmx` over `/dev/ptmx`. Then it drops its capabilities and applies the rules: the Landlock rules on `/dev/ptmx` and `/dev/pts` are then on the new instance's inodes.
  - The user's terminals are no longer under `/dev/pts`, and they are not reachable another way either: `/proc/<pid>/fd/N` and `/proc/<pid>/root/dev/pts/N` resolve to the computer's instance, where no Landlock rule allows anything.
  - Where it does not work, `Terminals` grants the computer's `/dev/pts` as before, and the run tab adds "terminals: the step can open your other terminals too, read what you type there and print into them (no pseudo-terminals of its own here: <reason>)". The banner says "pseudo-terminals of its own" or "pseudo-terminals allowed".

### The failure hint (`sandbox.Explain`, `workflows/exec.go`)

- **`sandbox.Explain`.** `func Explain(p Policy, output string) []Cause`, with `Cause{Kind, Path string}`, is a pure function, tested on every system. It reads the output line by line, at most the 64 KiB tail `stepRunOutput` already keeps, redacted. It returns at most three causes, first seen first, with no duplicates:
  - **`terminal`.** A line naming `/dev/ptmx` or `/dev/pts` with "permission denied" or "operation not permitted", or Python's "out of pty devices".
  - **`unixSocket`.** "socket: permission denied" or "operation not permitted" on a line that names `unix` or a path ending in `.sock`, while the policy has no local sockets.
  - **`socket`.** The same without `unix`, or Node's `listen EACCES` / `connect EACCES`, while the policy has neither network nor loopback. The pattern is also matched on Linux without seccomp, where Landlock's TCP rules answer `bind`/`connect: permission denied`.
  - **`network`.** With `Loopback`: "network is unreachable", "no such host", "Temporary failure in name resolution", `getaddrinfo ENOTFOUND`/`EAI_AGAIN`, or "connection refused" to an address other than loopback.
  - **`write`, with `Path`.** An absolute path in a refused write that is not inside any `p.Write` path. Recognised forms:
    - Go: `(open|mkdir|create|remove|rename|symlink|link|chmod) <path>: permission denied`
    - Python: `Permission denied: '<path>'`
    - Node: `EACCES: permission denied, <op> '<path>'`
    - coreutils: `cannot create … '<path>': Permission denied`
  - **`protected`, with `Path`.** The same forms when the path is inside `p.Protected` (reading or writing).
- **`feature.RunResult`** gets `SandboxCauses []feature.SandboxCause{Kind, Path, Note}`.
- **What the main package adds.** It runs `Explain` on a failed sandboxed run and adds `Note` to a `socket` cause when `"loopback"` was asked for but could not be enforced (the probe's reason). Paths are shown with `~` for the home folder.
- **The hint text.** `sandboxHint(opts.Sandbox, res)` gives "This step ran in a sandbox." followed by one line per cause. The settings are named as in Settings, with the key:
  - **terminal:** "It could not open a pseudo-terminal (/dev/ptmx): turn on “Pseudo-terminals in the sandbox” (workflows.sandboxTerminals) in Settings ▸ Workflows."
  - **socket:** "It could not open a network socket: with “Network in the sandbox” set to None it has none. “Its own loopback” (sandboxNetwork: "loopback") allows local test servers, “Full network” downloads."
  - **socket, with a note:** "It could not open a network socket: its own loopback is not available here (<reason>), so only “Full network” (sandboxNetwork: "on") allows it."
  - **network:** "It tried to reach beyond its own loopback (the network, or a service on this computer's localhost): that needs “Full network” (sandboxNetwork: "on")."
  - **unixSocket:** "It could not open a Unix socket: turn on “Unix sockets in the sandbox” (sandboxLocalSockets)."
  - **write:** "It could not write <path>, outside the folders it may write: add that folder under “Extra folders a script may write” (sandboxWritable)."
  - **protected:** "It could not use <path>: keys, credentials, history and Flint's folder stay closed to a sandboxed step, whatever the settings."
- **With no cause.** The generic line names the network the step actually had (`RunResult.SandboxNetwork`, set by the main package from the policy), not the one asked for: a step that asked for `"loopback"` where none can be made reads "none". The line: "This step ran in a sandbox: it writes only in the run's folder, its temporary folder and the folders you added, and its network is <None | its own loopback | full>. If the command needs a cache folder, the network, Unix sockets or a terminal, allow it in Settings ▸ Workflows."
- **Where the hint goes** is unchanged: the run's error, or the log only when the work is sent back automatically. The agent's feedback stays the reason and the output, because changing the sandbox is the user's decision.

### Where it plugs in

`featureHost.RunConfiguration` (`features_steps.go`) gets three things from `stepSandbox`: the confiner, the cleanup function and the policy. It calls `Explain` after the run when the step failed, and calls `cleanup` on every path. `ScriptSandbox()` adds `Loopback` and `LoopbackReason` to `feature.SandboxSupport`. Run Workflow… (`Listing.sandbox`) can then show "no network here" next to a script step when loopback is asked for and cannot be enforced.

## Security

- **What stays as it was.** No setting here lets a step read a protected place or Flint's folder, or write outside the worktree, its temporary folder, the grantable shared temporary folders, the user's folders and the devices listed above. `WorktreeProtected` is denied on macOS and fingerprinted everywhere, as before. On Linux, when `/tmp` holds Flint's folder, `/tmp` is still not granted, and `readableAround` still lists only `/tmp`'s other entries, so Flint's folder stays unreadable.
- **The private temporary folder.** It is created by Flint (`MkdirTemp`: `O_EXCL` semantics, `0700`), resolved, and checked against the protected places like the worktree. Removing it never follows a link the script planted.
  - It is **private from other users, not from the user's other steps**. Where `/tmp` itself is granted, another step can read it, as it can read the rest of `/tmp` today.
  - Folders left behind by a crash are not cleaned by Flint ([Not yet](#not-yet)).
- **Loopback on Linux** is a network namespace: no interface but `lo`, for every protocol. A step there cannot reach the computer's own localhost services, which include Flint's MCP server and a local database.
  - Its processes run in a user namespace with their own uid mapped to itself. They get no capabilities after `exec`, `no_new_privs` holds, and Landlock refuses mounts.
  - **Honest cost:** an unprivileged user namespace exposes more kernel code to the script. That is the reason some distributions restrict them. A user who does not want that sets `"off"`.
  - Files of other users show as owned by `nobody` inside the namespace. Access checks are unchanged.
- **What Landlock alone cannot do**, said in the docs:
  - It filters TCP by port, not by address, and only from Linux 6.7.
  - It does not see UDP.
  - It does not control connecting to a pathname Unix socket before ABI 9.

  That is why loopback needs the namespace, and why Unix sockets have their own switch.
- **Loopback on macOS** is the computer's `localhost`: a step can reach every service listening there, as an unconfined program of the user's can. Flint's MCP server still needs its token, and the background host and the command line socket still need theirs.
- **Unix sockets** (`sandboxLocalSockets`, off) open Docker's socket, `ssh-agent`, `gpg-agent` and the session bus to the step, on Linux before ABI 9 and on macOS. The settings hint and the docs say so. **Remaining risk:** pathname sockets are files, and the step reaches every one the file rules let it reach (Docker's `/var/run/docker.sock`, the session bus under `/run/user/<uid>`). Abstract sockets of other programs stay closed on Linux 6.12 and newer (Landlock scoping, always on); with `"off"` and an older kernel the step, still in the host's network namespace, can reach them. Without the network it still has none: on macOS too, the profile keeps `(deny network*)`.
- **Pseudo-terminals** (`sandboxTerminals`, off). On Linux with user namespaces the step gets a private `devpts` and cannot reach the user's terminals. Elsewhere (no user namespaces, macOS) it can open the user's other terminal devices: read what is typed there and print into them. Typing into them (`TIOCSTI`) needs the controlling terminal or, from Linux 6.2 by default, `CAP_SYS_ADMIN`. The run tab, the settings hint and the docs say which case applies.
- **The hint** is built from output that is already redacted and bounded. It shows paths with `~`, and it never reaches the agent's feedback.
- **The namespace stage** runs only Flint's code unconfined (stage 1 waits for its child). The spec travels in the launch variable as today and is removed before the program starts. A confined process that starts the launcher again can only narrow its own sandbox.

## Tests

No test touches the network outside the machine or the user's configuration (`FLINT_CONFIG_DIR` in a temporary folder).

- **`sandbox`, on every system:**
  - `BuildScript`:
    - The private folder is granted; it is refused, as an error, when it sits inside the configuration folder.
    - `/tmp` holding the configuration folder still gets its note, and the private folder is still granted.
    - `Loopback`, `LocalSockets` and `Terminals` reach the policy; `Network` implies local sockets.
  - `LinuxRules` table:
    - `"off"`, `"loopback"` (`PrivateNetwork`, no `HandledNet`, families `inet`/`inet6`/`netlink`, plus `unix` with local sockets) and `"on"`.
    - Terminals add `/dev/ptmx` and `/dev/pts`, with `fsIoctlDev` from ABI 5 and without it below.
    - Extension and agent policies are unchanged (the existing tests keep passing).
  - `DarwinProfile`: the loopback rules, local sockets with loopback, the terminals, and `"off"`/`"on"` unchanged.
  - `Explain` table, with Go, Python, Node and coreutils outputs:
    - one case per kind;
    - a write inside a writable folder is not a cause;
    - a protected path is `protected`, not `write`;
    - at most three causes, without duplicates;
    - no cause from a successful line that merely mentions a socket.
- **`sandbox`, Linux launch test** (`launch_script_linux_test.go`, skipped without Landlock; the loopback cases are skipped when `ProbeLoopback` says no, after checking that the reason is not empty). The test binary is the launcher, as in `main_test.go`. Its helper, confined by a `BuildScript` policy with a private temporary folder, a fake `HOME` and a fake configuration folder under `/tmp`, does the following:
  - **Terminals on:** opens `/dev/ptmx`, unlocks it and opens its `/dev/pts/N`. With terminals off, opening `/dev/ptmx` is refused. With the computer's `/dev/pts`, a terminal the test opened outside can be opened (the documented risk); with a private `devpts` it cannot, alone and together with its own loopback. With `CI` set, a system without pseudo-terminals fails the test instead of skipping it.
  - **As a non-root user** (`TestOwnLoopbackAsNonRoot`): run as root, the test copies its binary to a folder `nobody` can reach and runs it as uid 65534; the loopback echo works, a private pty opens, and the program has no capability.
  - **Loopback:** listens on `127.0.0.1:0` and `[::1]:0` (when the host has IPv6), dials both and exchanges a line. A UDP datagram to `10.255.255.1:9` and a TCP connect to `192.0.2.1:80` fail with "network is unreachable". A listener the test opens on the host's `127.0.0.1` cannot be reached.
  - **Off:** listening fails with `socket: permission denied`.
  - **Temporary folder:** writes and removes a file in `$TMPDIR`, and checks that `$TMPDIR` is the private folder.
  - **Closed places:** cannot read the fake configuration folder or `~/.ssh/id_ed25519`, and cannot write `$HOME`.
  - **Exit statuses:** a non-zero exit and a death by signal come back unchanged through the namespace stage, and stopping the process group ends both stages.
- **`sandbox`, macOS launch test** (`launch_darwin_test.go`, macOS CI): loopback listen and dial on `127.0.0.1` and `::1`, a refused dial to `192.0.2.1`, `/dev/ptmx` with and without terminals, and `$TMPDIR` written.
- **App (`features_steps_sandbox_test.go`):**
  - The private folder is made `0700` under `/tmp`, given as `TMPDIR`, `TMP` and `TEMP` on each command after the configuration's own, and removed after a normal end, a stop and a failed start.
  - With `FLINT_CONFIG_DIR` under `/tmp`, the step still gets a writable `TMPDIR`.
  - With a probe stub that says no, `"loopback"` gives the "no network here" note and a `Note` on the `socket` cause.
  - `SandboxCauses` are filled only for a failed, sandboxed step.
- **`workflows`:**
  - Settings: `sandboxNetwork` read from `true`, `false`, each string, an unknown string (`"off"`) and a missing key (`"loopback"`); `Check` refuses other strings; the new booleans have their defaults.
  - `scriptOptions` passes every field.
  - `sandboxHint`: one line per cause, the generic line without causes, nothing for a passed, stopped or unsandboxed step, and the log-only rule as today.
- **Frontend:** `settings.test.ts` (coercing booleans and strings, defaults) and the `SANDBOX_TEXT` lines.
- **Dogfooding check, by hand, before merging:** Flint's own `go test ./...` passes as a script step with the defaults plus `~/.cache/go-build` in `sandboxWritable` (the module cache `~/go/pkg/mod` is already readable). With `sandboxLocalSockets` and `sandboxTerminals` on, the host and terminal tests run instead of skipping.

## Documentation to update with the code

- `site/guides/workflows.md`, "The sandbox" and "First run in a Go or npm project": the three network levels, the private temporary folder, Unix sockets, pseudo-terminals, the hint, and what Landlock can and cannot restrict.
- `site/reference/_settings/workflows.md`: the three keys, and the new default and old values of `sandboxNetwork`.
- `docs/FEATURES.md`: the Sandbox entry.
- [workflows.md, "Sandbox"](workflows.md#sandbox): what a sandboxed script may do, the hint, "What it is not".
- `docs/ARCHITECTURE.md`, the Sandbox bullets: the namespace stage on Linux, `ProbeLoopback`, and the step's temporary folder.
- The release notes: the default changes from no network to loopback, and an old `"sandboxNetwork": false` now means loopback. Going back is not compatible: an older Flint cannot decode `"sandboxNetwork": "loopback"` (a string where it expects a boolean) and falls back to its default settings; the settings reference and the guide say to set it back to `true` or `false` before a downgrade.

## Unverified behaviour to check before the step that relies on it

- **Ubuntu's AppArmor restriction.** Under `kernel.apparmor_restrict_unprivileged_userns=1`, creating the namespace is expected to succeed while `SIOCSIFFLAGS` fails with `EPERM`. The probe must check bringing `lo` up, not only creating the namespace. If the namespace cannot be created at all there, the reason text changes; the behaviour does not.
- **The macOS filters.** That `(local ip "localhost:*")` and `(remote ip "localhost:*")` cover both `127.0.0.1` and `::1`, and the exact form `sandbox-exec` accepts for Unix sockets (`unix-socket` with `local` and `remote`). The macOS launch test decides. If `::1` is not covered, the docs say "IPv4 loopback". If the Unix socket filter is refused, `LocalSockets` with loopback falls back to today's rule on macOS (network not denied), and the hint says so.
- **Go's `httptest` on `[::1]:0`.** In a namespace whose `lo` is up, `::1` is expected to work when IPv6 is enabled in the kernel. When IPv6 is disabled, `httptest` falls back to `127.0.0.1` by itself.

## Not yet

- **Pseudo-terminals on by default** where the private `devpts` works: they are off by default today because macOS and systems without user namespaces would expose the user's terminals.
- **Private loopback for macOS**, which has no network namespace for an unprivileged process.
- **Loopback and the private temporary folder for extensions and agent tasks.** `Build` and `BuildAgent` could reuse `Loopback`, `PrivateTemp` and `Explain`. Agent tasks always have the network today.
- **Cleaning temporary folders a crash left behind** (`/tmp/flint-step-*` older than a day, owned by the user). Until then the system's own `/tmp` cleaning removes them.
- **A setting for where the private folder is made**, and an option to stop granting the shared temporary folders once the private one covers a user's tools.
- **A host allow-list** (only a package registry): it needs a proxy Flint doesn't have.
- **An AppArmor profile in the Linux packages** that allows Flint user namespaces on Ubuntu, so that `"loopback"` works there by default.
