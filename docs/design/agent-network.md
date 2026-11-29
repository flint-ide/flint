# Agent sandbox: a network allowlist for confined agents

The [agent-task sandbox](agent-sandbox.md) confines files, local sockets and processes, but it leaves the network open, because the agent must reach its model provider. A confined agent can therefore still send anything it can read (the source code, documents outside the protected list) to any host, and reach services on the user's machine and network over TCP (a local database, a cloud metadata endpoint). `site/why-flint.md` lists this as a reason not to choose Flint.

This design adds one setting, **Settings ▸ Agents ▸ Agent tasks ▸ Network for confined agents** (`agentTasks.sandboxNetwork`). It takes two values:

- `"open"` is today's behaviour, and stays the default.
- `"allowlist"` lets the confined agent process, and everything it starts, reach the network **only through an egress proxy that Flint runs for that chat**. The proxy lets through only HTTPS (`CONNECT`) to hosts on a list:
  - the engine's model provider and login hosts, declared by its driver;
  - the hosts the user adds in `agentTasks.sandboxAllowedHosts`.

  It is **Linux only**, and only with the seccomp socket filter and with `agentTasks.sandboxLocalSockets` off. Everywhere else a chat with it does not start (see [Fails closed](#decisions)).

**It narrows egress; it is not data-loss prevention.** The allowed hosts themselves receive whatever the agent sends them. A determined agent can upload what it reads to the model provider's API with another account's key, or to an allowed registry or forge with its own token. The allowlist removes every other destination; it cannot tell a legitimate request to an allowed host from an exfiltrating one.

Flint's MCP server on `127.0.0.1` stays reachable. Every refused connection is logged with its host and shown in the chat, and in a workflow step's log, with the setting to add the host to.

## Decisions

- **A proxy, not a firewall.** Landlock filters TCP by port only. `sandbox-exec` filters by port or by "localhost". Neither knows host names, and Flint has no root to program a firewall. A per-chat `CONNECT` proxy in Flint sees the host the client asks for, before any DNS lookup, so it can decide on names, which is what the user writes. Everything is standard library (`net`, `net/http`); there is no new dependency.
- **Can't be bypassed on Linux: the agent's own network namespace.** The script steps' loopback mode ([script-sandbox.md](script-sandbox.md)) already runs a process in a user and network namespace whose only interface is its own `lo`. The agent runs there too, so nothing outside is reachable directly, over any protocol: TCP, UDP, DNS, ICMP or abstract sockets. Only two things inside the namespace lead out, and stage 1 of the launcher relays both: the proxy's port and the MCP server's port (see [The relay](#the-relay-linux)). `HTTPS_PROXY` and the related variables only tell well-behaved clients where the way out is. They are not the enforcement.
- **Refused on macOS.** `sandbox-exec`'s profile starts from `(allow default)`: it denies what it lists, and Mach and XPC lookups are not among them. A confined agent can therefore run `open https://…`, send Apple Events with `osascript`, or ask another system service to start a program, and that program runs outside the sandbox with the whole network. A port rule on the agent's own sockets cannot stop that, and enumerating the services to deny is not a boundary Flint can promise. So `"allowlist"` is refused on macOS, with the reason, and Settings shows it as unavailable there.
- **Local sockets closed, by seccomp.** A Unix socket leads out of the namespace too: the session bus starts programs with `systemd-run --user`, portals open URLs, systemd-resolved answers over varlink, and the Docker socket runs containers with the host's network. Landlock does not scope pathname Unix sockets, so the seccomp filter that refuses `socket(AF_UNIX, …)` is required: without it, or with `sandboxLocalSockets` on, `"allowlist"` is refused. The two settings cannot be combined, and Settings says so.
- **Fails closed.** In each of these cases the chat does not start, with the reason and the way out (the message names `agentTasks.sandboxNetwork`):
  - `"allowlist"` on macOS, or on any system other than Linux;
  - `"allowlist"` with `sandboxLocalSockets` on;
  - `"allowlist"` on Linux without the seccomp socket filter (`Support.SocketFilter`);
  - `"allowlist"` on Linux where unprivileged user namespaces are not allowed (`sandbox.ProbeLoopback` says no);
  - a proxy that cannot listen;
  - a launcher that cannot set up the relay.

  `sandbox.AgentAllowlist` decides the first four, and two later layers repeat them: `BuildAgent` refuses an allowlist policy on darwin or with `LocalSockets`, and the launcher refuses forwarded ports on macOS, and on Linux without the socket filter or with `AF_UNIX` allowed.

  An unknown value of `sandboxNetwork` (from a newer Flint) reads as `"allowlist"`, because for the network the closed value is the safe reading. This is the same rule as `workflows.sandboxNetwork`.
- **The allowlist bounds where, not what.** An allowed host still receives whatever the agent sends it, and the model provider accepts uploads under any account's key. The default list is the model provider, which receives the code anyway. Each host the user adds is a way out, and the docs say so: the allowlist is not data-loss prevention.
- **Decided before DNS.** The proxy checks the name against the list before it resolves it. A refused name is never looked up, so DNS cannot carry data out either.
- **HTTPS only (`CONNECT`) in this version.** A plain-HTTP request (`GET http://…` sent to the proxy) is refused, logged and shown like a refused host. `HTTP_PROXY` is still set, so that plain HTTP fails at the proxy, where it is shown, rather than with "network unreachable". Forwarding plain HTTP is listed under [Not yet](#not-yet).
- **The defaults come from the driver.** Each engine declares its hosts through an optional interface, in the same way it declares its folder (`StateDirs`). A custom ACP agent declares none, so the user adds its provider. Adding an agent therefore means adding its hosts in its own driver.
- **Opt-in, inside the existing opt-in.** `sandboxNetwork` only applies when `agentTasks.sandbox` is `"on"`. The approval policy is unchanged: the allowlist bounds what an approved command or fetch can reach, and it never answers a prompt.

## What a confined agent may reach

| `sandboxNetwork` | Linux | macOS |
|---|---|---|
| `"open"` (default) | As today: every host, and Internet sockets on the computer's own network | As today |
| `"allowlist"` | Its own loopback (local test servers work), the proxy and Flint's MCP server, both relayed into its namespace on their own port numbers. Nothing else, for any protocol. Unix sockets never: `"allowlist"` requires the seccomp filter and `sandboxLocalSockets` off; abstract sockets never, since they belong to the network namespace | Refused: the chat does not start (Mach and XPC services connect for the agent) |

**Through the proxy.** The proxy accepts `CONNECT host:port`. It allows the tunnel when all of the following hold, and otherwise answers `403` with a one-line reason:

1. The host is a valid DNS name after normalising it: lowercased, one trailing dot removed, ASCII only.
2. The host is not an IP literal.
3. A rule on the list matches the host and the port.
4. The address it connects to is a public unicast address (`egress.DefaultAllowAddr`). Refused: loopback, unspecified and `0.0.0.0/8`; private (10/8, 172.16/12, 192.168/16) and carrier-grade NAT (100.64/10); link-local (169.254/16, fe80::/10), so the cloud metadata endpoint `169.254.169.254`; unique local (fc00::/7), so AWS's `fd00:ec2::254`; multicast, broadcast, and reserved, documentation and benchmarking ranges. IPv6 forms that carry an IPv4 address (IPv4-mapped `::ffff:a.b.c.d`, IPv4-compatible, NAT64 `64:ff9b::/96`, 6to4 `2002::/16`) are judged by that address.

The dial uses `net.Dialer.Control`, so the address that is checked is the address that is connected. A company registry on a private address is therefore not reachable through the allowlist in this version (see [Not yet](#not-yet)).

**Rules.**

| Rule | Matches | Does not match |
|---|---|---|
| `api.example.com` | `api.example.com:443`, `API.Example.com.:443` | `example.com`, `x.api.example.com`, `api.example.com:22` |
| `*.example.com` | `a.example.com:443`, `a.b.example.com:443` | `example.com` (list it as well if needed) |
| `git.example.com:8443` | `git.example.com:8443` | `git.example.com:443` |

- A rule without a port means port 443.
- A target port is required in a `CONNECT`, as HTTP says.
- An IP literal is always refused in this version. This covers `1.2.3.4`, `[::1]` and every bracketed IPv6 form, and names whose last label is all digits or `0x` and hex digits, such as `2130706433`, `017700000001`, `0x7f000001` or `127.1`, which a resolver's `inet_aton` reads as an address.
- A non-ASCII target is refused: clients send punycode. A rule must be written in punycode (`xn--…`). The standard library has no IDNA, and `golang.org/x/net` is not a dependency, so the settings check refuses non-ASCII and says to write the `xn--` form.

**Engine defaults.** Each driver declares its own:

| Engine | Hosts | Environment added in `"allowlist"` |
|---|---|---|
| Claude Code | `api.anthropic.com`, `console.anthropic.com`, `platform.claude.com`, `claude.ai` | `CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC=1` (no telemetry, error reports or auto-update, which would only be refused) |
| Codex | `api.openai.com`, `auth.openai.com`, `chatgpt.com` | none |
| A custom ACP agent | none: the user adds its provider | none |

The exact login hosts still have to be checked (see [Unverified](#unverified-behaviour-to-check-before-the-step-that-relies-on-it)). A host missing from a default list shows up as a refusal in the chat, with the hint, so the user can add it at once and the list can be fixed.

## Settings

These keys go in the `agentTasks` section (`internal/settings/tasks.go`), next to the existing `sandbox*` keys:

| Key | Type | Default | |
|---|---|---|---|
| `agentTasks.sandboxNetwork` | `"open"` \| `"allowlist"` | `"open"` | What a confined agent may reach. A missing value reads as `"open"`. An unknown value reads as `"allowlist"`, and saving one is refused. Has no effect while `sandbox` is `"off"`. |
| `agentTasks.sandboxAllowedHosts` | string[] | `[]` | Hosts a confined agent may reach besides its engine's, with `"allowlist"`. At most 50 entries of at most 260 bytes. Each entry is `host`, `*.suffix` or either one with `:port`. Entries are saved lowercased, without a trailing dot. The check (`egress.ParseRule`, called from `CheckAgentTasks`) refuses an entry that: is empty; is `*`; is a wildcard over a single label (`*.com`); is an IP literal; is `localhost` or `*.localhost`; is not ASCII (the message gives the `xn--` advice); has a label that is not `[a-z0-9-]{1,63}` or starts or ends with `-`; has a last label of digits or of `0x` and hex digits; or has a port outside 1–65535. Saving `"allowlist"` together with `sandboxLocalSockets` is allowed (Settings switches one after the other) and Settings says that a chat with both does not start. |

- **Go.** `AgentTasks.SandboxNetwork string` and `SandboxAllowedHosts []string`, with constants `NetworkOpen` and `NetworkAllowlist` and a method `(AgentTasks) Allowlist() bool`. `normalizeAgentTasks` maps `""` to open and any other unknown value to allowlist, and drops invalid host entries.
- **Frontend.** Under the sandbox switch in Settings ▸ Agents ▸ Agent tasks:
  - A select, **Network for confined agents**, with *Open (any host)* and *Only listed hosts*.
  - A list editor, **Hosts a confined agent may reach**, shown with *Only listed hosts*, in the style of the writable folders list.
  - A hint: "Always allowed: the agent's model provider (Claude Code: api.anthropic.com …). Each host you add can receive what the agent reads." The network hint says that it is Linux only, not available on macOS nor with local sockets, and that it narrows egress but is not data-loss prevention.
  - A status line from `AgentSandboxSupport()`, which gains `Allowlist bool` and `AllowlistReason string` (`sandbox.AgentAllowlist` without local sockets). Examples: "Only listed hosts: available", "Only listed hosts is not available here: macOS cannot keep a confined agent's network to Flint's proxy …", or, with `sandboxLocalSockets` on, "Only listed hosts cannot be combined with Allow local sockets …".
- A change applies to chats started or resumed after it, as for the other keys.

## How it is built

### `internal/egress` (new package, standard library only)

- `rule.go`:
  - `type Rule struct{ Host string; Wildcard bool; Port int }`.
  - `ParseRule(entry string) (Rule, error)` holds the settings check above.
  - `type Rules []Rule`.
  - `NormalizeTarget(authority string) (host string, port int, err error)` splits `host:port`, lowercases, removes the trailing dot, and refuses IP literals, non-ASCII, bad labels, a numeric or hex last label and a missing or bad port. Each error is a short reason the user can read.
  - `(Rules) Allows(host string, port int) bool`.
  - These are pure functions, tested by tables.
- `proxy.go`:
  - `type Proxy`, made with `New(Options)`. The options are:
    - `Rules`;
    - `Refused func(Refusal)`, where `Refusal{Host string; Port int; Reason string}`;
    - `Dial`, defaulting to a `net.Dialer` with a 10 s timeout and `Control` = `checkAddr`;
    - `AllowAddr func(netip.Addr) bool`, defaulting to the address rule above (tests replace it, so they can use loopback upstreams).
  - `Listen("127.0.0.1:0")` returns the port. `Close()` stops the listener and ends every tunnel.
  - It serves with `net/http`: `ReadHeaderTimeout` 10 s, `IdleTimeout` 30 s (a kept-alive connection with no new request is closed) and `MaxHeaderBytes` 8 KiB. A `CONNECT` that is allowed is hijacked, dialled, answered with `200 Connection established`, and copied both ways until either side closes, or until nothing moved either way for 5 minutes.
  - A limit listener (standard library only) accepts at most 128 connections at once per proxy; the next ones wait in the kernel's backlog without holding a descriptor in Flint.
  - Anything else gets `403` and is reported as refused (reason "plain HTTP is not supported: only HTTPS through CONNECT"). This covers a request that is not `CONNECT` and a bad authority.
  - At most 64 tunnels at once per proxy, a security constant. Past that limit the answer is `503`, which is not counted as a refusal.
  - Only two reasons appear in a refusal: "not on the list" and "resolves to a local address". Upstream errors (DNS failure, connection refused) are answered `502` and are not refusals.

### `internal/extensions/sandbox`

- **`Policy.Forward []int`**: with `Loopback` and without `Network`, the computer's loopback ports the process may still reach. `BuildAgent` is the only policy builder that sets it; `Build` and `BuildScript` never do, so their behaviour is unchanged.
- **`AgentRequest.Allowlist bool` and `Forward []int`.** With `Allowlist`, `BuildAgent` refuses darwin and `LocalSockets`, and otherwise gives `Network: false`, `Loopback: true` and `Forward` (the proxy's port and the MCP port, each 1–65535, without duplicates; anything else is an error). Without `Allowlist`, the result is exactly what it is today.
- **`LinuxRules.Forward []int`** goes in the launch spec. It is set from `p.Forward` together with `PrivateNetwork`. `wrap` already refuses `PrivateNetwork` where `Support.Loopback` is false. It also refuses `Forward` without `PrivateNetwork`, and `Forward` without the socket filter or with `AF_UNIX` among the allowed families: mistakes that must fail closed. On macOS `wrap` refuses any `Forward`.
- **The relay (Linux)** <a id="the-relay-linux"></a> extends the two stages of `netns_linux.go`:
  1. Stage 1 creates a `socketpair(AF_UNIX, SOCK_SEQPACKET)` before it starts stage 2 and passes one end as `ExtraFiles[0]` (fd 3).
  2. Stage 2 brings `lo` up. In its namespace, before it drops capabilities, it listens on `127.0.0.1:<port>` for each port in `Forward`. It sends the listening sockets to stage 1 over fd 3 (`SCM_RIGHTS`, one message), then closes them and fd 3. It then confines itself as today and `exec`s the agent, which holds neither the listeners nor fd 3.
  3. Stage 1 accepts on those listeners. A socket stays in the namespace it was created in, whoever holds it. For each connection, stage 1 dials the same port on the computer's `127.0.0.1` and copies both ways. It accepts at most 64 relayed connections at once and closes the rest. It relays nothing but the ports in `Forward`, and it still runs nothing else and reads nothing from the program.

  Because the ports were taken by stage 2's listeners, the agent cannot bind them to impersonate the proxy. It can still bind any other port on its own loopback. A stage 2 that receives no fd 3 while `Forward` is set fails ("its own loopback: no relay"), and so does a stage 1 whose stage 2 sent no listeners.
- **`DarwinProfile`** has no allowlist form: the policy never reaches it.
- **`AgentAllowlist(goos, Support, localSockets, loopback)`** says whether the allowlist can be enforced, and why not: false on darwin (`AllowlistDarwinReason`) and any system but Linux, with local sockets (`AllowlistLocalSocketsReason`), without `Support.SocketFilter` (`AllowlistSocketFilterReason`), and otherwise what `ProbeLoopback` says, asked last because it starts a process. `ProbeAgentAllowlist(localSockets)` runs it for this system.

### `internal/agentsession`

- **`NetworkHosts`**, an optional interface on a driver: `SandboxNetwork() (hosts []string, env []string)`. It returns the engine's default hosts, as rules, and the variables to add in `"allowlist"`. `claude` and `codex` implement it with the table above, and `acpdriver` does not.
- **`SandboxView`** gains three fields:
  - `Network string`: `"open"` or `"allowlist"`.
  - `Hosts []string`: the effective list, engine first.
  - `Forwarded []string`: what stays reachable locally, for example "Flint's MCP server".

### The App (`agents_sandbox.go`, and a new `agents_egress.go`)

- **`a.agentSandbox`**, with `cfg.Allowlist()`:
  1. If `sandbox.AgentAllowlist` says no (for the system, `sandboxLocalSockets` and the probed support), it returns the error "the sandbox cannot limit this agent's network to Flint's proxy here (<reason>): set “Network for confined agents” (agentTasks.sandboxNetwork) to Open in Settings ▸ Agents ▸ Agent tasks (or switch the sandbox off)". Nothing starts.
  2. It builds `Rules` from the driver's hosts and `sandboxAllowedHosts`. Entries that are invalid were already dropped when the settings were read.
  3. It starts the chat's `egress.Proxy` (`chatEgress`) on `127.0.0.1:0`. An error stops the start.
  4. It passes `Allowlist` and `Forward = [proxy port, MCP port]` to `BuildAgent`. The MCP port comes from `mcpserver.Server.Port()`, a new accessor that makes the server listen if it does not yet. A server that cannot listen leaves the MCP port out, and adds the note "Flint's MCP server is not reachable".
- **The confiner** sets, after Flint's environment so that they win (`as.SetEnv`):
  - `HTTPS_PROXY`, `https_proxy`, `HTTP_PROXY` and `http_proxy` to `http://127.0.0.1:<port>`;
  - `NO_PROXY` and `no_proxy` to `127.0.0.1,localhost,::1`, so the MCP server is reached directly through the relay;
  - `NODE_USE_ENV_PROXY=1`, so Node's own `fetch` honours the proxy;
  - the driver's variables.

  It removes `ALL_PROXY` and `all_proxy`.
- **`chatSandbox`** gains `egress *chatEgress`, with these methods:
  - `close()`, called when the start fails and from `forgetChat`. A resume builds a new sandbox with a new proxy.
  - `bind(chatID)`, called from `a.confined`: refusals that arrive before the chat has an id are kept, at most 20, and announced once it has one.
  - `drain() []string`: the hosts refused since the last call.
- **A refusal** does three things:
  - It is logged: `slog.Warn("agent sandbox: refused a connection", "chat", id, "host", host, "port", port, "reason", reason)`. The first 100 refusals of a chat are logged one by one. After that, one line per host with its count is logged when the proxy closes. Every refusal is accounted for and the log stays bounded.
  - The first refusal of each host is announced in the chat (`Manager.Announce`, `KindNotice`, at most 20 hosts, then once "more connections were refused: see the log"): "The sandbox refused a connection to `registry.npmjs.org:443` (not on the list). If the agent needs it, add `registry.npmjs.org` under “Hosts a confined agent may reach” (agentTasks.sandboxAllowedHosts) in Settings ▸ Agents ▸ Agent tasks; it applies to chats started or resumed afterwards." Plain HTTP reads: "The sandbox refused a plain-HTTP request to `example.com`: only HTTPS goes through it."
  - It is recorded for `drain`.
- **Workflow steps.** `feature.ChatResult` gains `NetworkRefused []string`. `featureHost.WaitChat` fills it with `drain()` for the chat. The workflows engine adds one log line on the step when the field is not empty: "The sandbox refused the agent's connections to a.com, b.com:8443: add the hosts this step needs to agentTasks.sandboxAllowedHosts (Settings ▸ Agents ▸ Agent tasks)." The line is not added to the agent's feedback, because changing the sandbox is the user's decision, as for the script hint.

### Frontend

- `lib/agentSandbox.ts`: the tooltip's network line is either "network: on (needed for the model provider)" or "network: only through Flint's proxy, to api.anthropic.com, … (agentTasks.sandboxAllowedHosts); Flint's MCP server stays reachable", followed by "each of them can receive what the agent reads … not data-loss prevention". `AGENT_SANDBOX_TEXT` gains the setting's labels and hints. All of this is tested with `node:test`.
- Settings ▸ Agents ▸ Agent tasks: the select, the host list and the status line described above.
- The chat needs no new view, because refusals arrive as `KindNotice` events, which the chat shows like an error line. The task tracker and the queue ignore them, so a refusal never marks a task `Failed` or an agent down.

## Security

- **What it protects.** With `"allowlist"`, a confined agent and everything it runs reach only:
  - the allowed hosts on their ports, over TLS tunnels that Flint opens;
  - Flint's MCP server, which still needs the chat's token;
  - its own loopback.

  It cannot reach the computer's other `localhost` services, its Unix sockets, the local network, cloud metadata endpoints (`169.254.169.254`, `fd00:ec2::254`), or arbitrary hosts, even through an allowed name that resolves to one of them. It also cannot reach DNS, UDP or the computer's abstract sockets.
- **Can't be bypassed on Linux.** The namespace, not the environment, enforces this, and the seccomp filter keeps Unix sockets (the session bus, portals, the Docker socket) closed, so the agent cannot ask a program outside the sandbox to connect for it. Ignoring `HTTPS_PROXY` gives the agent "network unreachable". Re-running the launcher from inside the sandbox only nests a narrower sandbox inside its own namespace. The relay dials only the ports listed in a spec that Flint wrote before the agent existed.
- **Not offered on macOS**, where it could be bypassed through Mach and XPC services (see [Decisions](#decisions)).
- **The proxy** listens on `127.0.0.1` only, and it gets a fresh port for each chat. Another local process of the user's could use it, but only to reach the same allowed hosts. Names are decided before DNS. The addresses actually dialled must be public unicast addresses. A tunnel carries opaque TLS: Flint does not terminate it, inspect it or hold any certificate.
- **Bounded.** The limits are 50 user hosts, 128 connections and 64 tunnels per proxy, 64 relayed connections, 20 announced hosts and 100 logged refusals per chat (then counts), a header limit, a 10 s header timeout, a 30 s idle timeout for kept-alive connections and a 5-minute idle timeout for tunnels. They are constants.
- **Unchanged.** Every rule of [agent-sandbox.md](agent-sandbox.md): the files, git, the private configuration folder, `runTrusted`, `git.Guard`, and acting MCP tools refusing confined chats.

**What it does NOT protect**, said in the guide:

- **It is not data-loss prevention.** The allowed hosts receive what the agent sends. That includes the model provider, with the user's code, as without a sandbox, and a determined agent can send anything it reads to the provider's API under another account's key, where the user cannot see it. A host the user adds (a package registry, `github.com`) can also receive data, for example as an upload to a repository the agent controls when it has a token. The allowlist narrows where data can go; it does not decide what an allowed host may receive. Add only what the agent needs.
- **Private network addresses** are refused even for allowed names, so a registry on the company network is not reachable this way (see [Not yet](#not-yet)).
- **Plain HTTP** is refused, not forwarded. A tool that needs it fails (see [Not yet](#not-yet)).
- **macOS and Linux without seccomp** do not offer it, and neither does a combination with `sandboxLocalSockets`: the chat does not start.

## Tests

No test touches the network outside the machine.

- **`egress`, table-driven:**
  - `NormalizeTarget` and `Allows`:
    - an exact host allowed on 443 and refused on 22;
    - an exact host with a port rule;
    - `*.example.com` matching `a.example.com` and `a.b.example.com` but not `example.com`, which matches only when it is listed as well;
    - uppercase and a trailing dot normalised;
    - `CONNECT 1.2.3.4:443`, `[::1]:443`, `[2001:db8::1]:443` and `2130706433:443` refused;
    - a missing port, an empty host and `host:0` refused;
    - non-ASCII (`bücher.example`) refused, and its `xn--bcher-kva.example` form allowed when listed.
  - `ParseRule`: valid entries and every refused form above.
  - `Proxy` with a test dialler and `AllowAddr`:
    - an allowed `CONNECT` tunnels to a local echo server;
    - a refused one gets `403` and one `Refused` call with the host;
    - a refused name is never passed to the dialler, so no DNS lookup happens;
    - a name that resolves to loopback, with the default `AllowAddr`, gets `403` with "resolves to a local address";
    - plain `GET http://…` gets `403` and is reported;
    - the 65th tunnel gets `503`;
    - `Close` ends open tunnels;
    - an idle kept-alive connection and a silent one are closed; an idle tunnel is closed, one with traffic either way is not;
    - connections over the cap wait unaccepted until a place is free.
  - `DefaultAllowAddr`: every refused range, its edges, and the IPv4-mapped, IPv4-compatible, NAT64 and 6to4 forms.
  - `NormalizeTarget` and `ParseRule` refuse bracketed IPv6 and decimal, octal and hex IPv4 forms.
- **`sandbox`, on every system:**
  - `BuildAgent` table: `"open"` unchanged (`Network` true, no `Forward`); `"allowlist"` on linux (`Network` false, `Loopback` true, `Forward` as given, no `AF_UNIX`); refused on darwin and with `LocalSockets`; a bad or duplicate port is an error.
  - `AgentAllowlist` table: macOS, other systems, local sockets, no socket filter, no sandbox, no namespace; the loopback probe runs only when nothing else refuses.
  - `LinuxRules`: `Forward` with `PrivateNetwork`, inet families allowed, and abstract scoping on.
  - `wrap`: `Forward` without loopback support, without the socket filter or with local sockets is refused.
- **`sandbox`, Linux launch test** (`launch_agent_net_linux_test.go`), skipped without Landlock or when `ProbeLoopback` says no (after checking that the reason is not empty). The test binary is the launcher. The test starts:
  - an `egress.Proxy` on the host's `127.0.0.1` whose rules allow `allowed.test`, with a test dialler that maps it to an echo server on the host's `127.0.0.1` and `AllowAddr` permitting loopback;
  - a fake "MCP" listener on another host port.

  A helper is confined by a `BuildAgent` policy with `Allowlist` and `Forward = [proxy, mcp]`. It checks that:
  - `CONNECT allowed.test:<port>` through `127.0.0.1:<proxy>`, inside its namespace, echoes a line;
  - `CONNECT refused.test:443` gets `403`, and the test sees one refusal for `refused.test`;
  - a direct dial to the echo server's host port fails;
  - a dial to `192.0.2.1:80` fails with "network is unreachable";
  - a dial to `127.0.0.1:<mcp>` reaches the fake MCP listener;
  - binding `127.0.0.1:<proxy>` inside the namespace fails, because the port is taken;
  - its own listener on `127.0.0.1:0` works;
  - a Unix socket cannot be opened;
  - the exit status comes back through the stages.
- **`sandbox`, macOS** (macOS CI): `ProbeAgentAllowlist` says no with `AllowlistDarwinReason`, and `Command` refuses a policy with `Forward`.
- **`settings`:**
  - `sandboxNetwork` missing reads `"open"`, unknown reads `"allowlist"`, and saving an unknown value is refused;
  - `sandboxAllowedHosts`: the bounds, each refused form, and lowercasing.
- **`agentsession`:** `SandboxNetwork()` for `claude` and `codex`; `acpdriver` has none.
- **App (`agents_sandbox_test.go`):**
  - With `"allowlist"`, a task chat's confiner sets the proxy variables and `NO_PROXY`, removes `ALL_PROXY`, and adds the driver's variables.
  - The proxy's rules are the engine's hosts plus the user's.
  - A refusal before the chat has an id is announced after `bind`; refusals are announced once per host and logged.
  - `WaitChat`'s `NetworkRefused` is drained.
  - The proxy is closed after a failed start and after `forgetChat`.
  - With a probe stub that says no, on macOS, with `sandboxLocalSockets` or without the socket filter, the chat does not start, no process is recorded and the message names the setting.
  - `AgentSandboxSupport` reports the allowlist unavailable on macOS and without the socket filter.
  - `"open"` gives exactly today's confiner.
- **`workflows`:** one log line on the step for `NetworkRefused`, nothing for an empty list, and nothing in the agent's feedback.
- **Frontend:** `lib/agentSandbox.test.ts` covers the network line for each mode and system, and the Settings texts.

## Documentation to update with the code

- `docs/design/agent-sandbox.md`: the **Network** row, "Confinement does not relax a prompt", "What is NOT protected" and "Not yet" point here.
- `site/guides/ai-agents.md`, in "The sandbox for agent tasks": the network setting, the default hosts, adding a host from the chat's hint, and what the allowlist does not protect.
- `site/reference/settings.md`: the two keys.
- `site/why-flint.md`, lines 76 and 100: the network can be limited to listed hosts, opt-in, and on Linux it needs unprivileged user namespaces.
- `site/reference/privacy-and-security.md`.
- `docs/FEATURES.md`: the agent-task Sandbox entry.
- `docs/ARCHITECTURE.md`: the Sandbox bullets (the relay in stage 1, `internal/egress` in the package list).

## Unverified behaviour to check before the step that relies on it

- **The engines honour the proxy.** Claude Code is documented to use `HTTPS_PROXY`, but its MCP client and `WebFetch` need checking too. Codex uses Rust's `reqwest`, which reads the environment proxies by default. Node's built-in `fetch` with `NODE_USE_ENV_PROXY` needs Node 24 or later. An engine that ignores the variables simply fails to reach anything in `"allowlist"`, closed, and the chat shows the engine's network error.
- **The login hosts.** These are the hosts Claude Code's OAuth refresh uses (`console.anthropic.com` or `platform.claude.com`, and `claude.ai`) and Codex's ChatGPT login (`auth.openai.com`, `chatgpt.com`). Both default lists are fixed from what the refusals show during a manual run with each login type.
- **`CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC`** stops Claude Code's telemetry and auto-update connections. If some remain, they are refused and announced. They are then either added to the defaults or left refused, and the decision is noted here.
- **`SCM_RIGHTS` across the namespace boundary.** Passing listening sockets from stage 2 to stage 1 is expected to work: a socket keeps the namespace it was created in. The Linux launch test checks it.

## Not yet

- **Plain-HTTP forwarding** (absolute-form requests), for tools that fetch over `http://`.
- **IP rules and CIDR ranges** in `sandboxAllowedHosts`, and allowing named private ranges (a company registry) as an option.
- **Per-defined-agent host lists** (`internal/agentdefs`), through `a.agentSandbox`'s `def` parameter.
- **"Allow this host" from the chat's notice**, a button that adds the host to the setting after the user confirms. Today the user edits Settings.
- **`"allowlist"` as the default** once the engines' host lists are confirmed in use.
- **The same allowlist for script steps** (`workflows.sandboxNetwork`), for example only a package registry. The proxy and the relay are reusable there.
- **`"allowlist"` on macOS**, which needs a sandbox that denies Mach and XPC lookups by default (a profile starting from `(deny default)`), and a private loopback that macOS does not offer.
- **Inspecting traffic** (TLS interception, per-path rules). That is deliberately not planned: Flint would have to hold a certificate the agent trusts.
