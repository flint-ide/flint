# Troubleshooting

Solutions to common problems. If yours isn't here, see [Report a problem](../how-to/report-a-problem.md).

## Flint won't open

**Symptom:** macOS says Flint can't be opened, or that it can't check it for malicious software.

Release builds that aren't notarized are blocked by Gatekeeper on first launch. Try to open Flint once, then go to **System Settings ▸ Privacy & Security**, click **Open Anyway** next to the message about Flint, and confirm. (Right-click ▸ **Open** works on macOS 14 and earlier only.)

You only need to do this once per version. See [Installation](../installation.md#first-launch).

## The flint command doesn't work

- `command not found`: make sure `~/.local/bin` is on your `PATH`, and that the command is installed (see [the flint command](../installation.md#the-flint-command)).
- `Flint.app is not installed`: the command looks for Flint in `/Applications` and `~/Applications`. Move the app to one of them.
- `… is not a folder`: the command opens folders only. Open single files from inside Flint.

## A panel is empty or a feature is missing

Most panels drive a command-line tool: the Commit panel needs `git`, agent chat needs `claude` or `codex`, and the Docker, Kubernetes and AWS Profiles extensions need `docker`, `kubectl` and `aws`. Choose **Help ▸ Check Tools…** (or "Check Tools…" in the command palette) to see which tools Flint found, their versions, and an install command for each missing one.

- **Not installed** although it is: Flint uses your login shell's `PATH`. Check that the tool runs in a new Terminal window; if you just added its folder to `PATH` (for example `~/go/bin`), restart Flint.
- **Not working**: the tool is on your `PATH` but its version command failed. The window shows the error. A common case is `rust-analyzer` provided by rustup without the component installed: run `rustup component add rust-analyzer`.

See [Recommended tools](../installation.md#recommended-tools).

## A language server doesn't start

Check the status bar; it shows each server's state and, when a server is missing, the command to install it.

1. **Install the server.**

   | Language | Install |
   |---|---|
   | Go | `go install golang.org/x/tools/gopls@latest` |
   | Rust | `rustup component add rust-analyzer` |
   | TypeScript / JavaScript | `npm i -g @vtsls/language-server` (or `npm i -g typescript-language-server typescript`) |
   | Python | `pipx install basedpyright` (or `npm i -g pyright`) |

   Another language: install its extension from Settings ▸ Extensions ▸ Repository (when you open a file of that type, the status bar names the extension to install), or add its server under [Settings ▸ Language Servers ▸ Custom language servers](../guides/editor-and-navigation.md#a-language-flint-doesnt-know).

   Flint finds servers through your login shell's `PATH`, so a server you can run in Terminal is found by Flint too.

2. **Check Restricted Mode.** In an untrusted folder, rust-analyzer, the Python servers, every custom server and every server from an extension don't start, because they may run the folder's code. The message says "Restricted Mode: trust this folder to start its language server". Trust the folder if you trust its authors. See [Restricted Mode](../guides/restricted-mode.md).

3. **TypeScript pin message.** If you see "typescript-language-server has no TypeScript installed next to it, and Flint never runs the folder's own copy", Flint refuses to run the folder's `node_modules/typescript`, for safety. Install TypeScript next to the server with `npm i -g typescript-language-server typescript`, or install vtsls instead, which uses its own bundled TypeScript.

## Search or Go to file is slow

Install ripgrep:

```bash
brew install ripgrep
```

Without it, Flint uses a slower built-in search for `⇧⌘F`, `⌘P` and the TODO list.

## No agent is available

If the `+` menu shows no chat option, or Settings ▸ Agents says "No agent installed (claude or codex)":

1. Install the Claude Code or Codex CLI and sign in to it in Terminal.
2. Check that `claude` or `codex` runs from a new Terminal window. Flint uses your login shell's `PATH`, so the CLI must be on it there.
3. Restart Flint.

If an agent is installed but you get the wrong one by default, pick it in Settings ▸ Agents ▸ **Default agent**.

## A sandboxed agent's build fails with "permission denied"

The agent of an agent task (and of a workspace chat, if you turned on **Confine chats in workspace folders**) runs in the [sandbox](../guides/ai-agents.md#the-sandbox-for-agent-tasks) and writes only its folder. Go, npm, pnpm, yarn, pip and cargo are pointed at cache folders of their own, so the first build is slow but works. If a tool still fails writing a folder outside the worktree:

1. Read the chat's **Sandboxed** chip: its tooltip lists where the agent may write and what was not granted.
2. For a cache you want shared with your own builds, choose **Your own caches** under Settings ▸ Agents ▸ Agent tasks ▸ Sandbox ▸ Build caches (it says what that allows).
3. For anything else, add the folder under **Extra folders an agent may write**. Folders in `~/.ssh`, `~/.config`, `~/.claude` and the like are never granted.

`git push` over SSH and signed commits need your keys, which the sandbox closes: push from Flint or your terminal, and sign when you merge. In a workspace chat `git commit` fails by design: `.git` is read-only, commit from the Git panel or your terminal.

## A workspace chat does not start

With **Confine chats in workspace folders** on, a chat in a workspace folder starts only when the sandbox can be applied. The message names the reason:

- *the sandbox is not available here*: this system has no sandbox (an older Linux kernel without Landlock, or another system);
- *it cannot keep .git read-only here*: on Linux, unprivileged user namespaces are not allowed (`user.max_user_namespaces=0`, or AppArmor's restriction on Ubuntu 24.04: `kernel.apparmor_restrict_unprivileged_userns`);
- *is not the top of a git working tree*: the chat's folder is a subfolder of a repository or has no `.git`; open the repository's top folder;
- *`.git` is a symbolic link*.

Switch off **Confine chats in workspace folders** in Settings ▸ Agents ▸ Agent tasks to run workspace chats without the sandbox.

## Kubernetes: authentication expired

If the panel of the [Kubernetes extension](../guides/kubernetes.md) shows authentication errors:

- **EKS:** the panel shows the AWS profile of the context and its validity. Click refresh next to it, or **Log In** if the login has expired. See [Manage AWS profiles](../how-to/manage-aws-profiles.md).
- **Other providers:** sign in again the way you do in Terminal (for example with your OIDC or `gcloud` login), then refresh the panel.

## AWS refresh fails with "needs input"

In the [AWS Profiles extension](../guides/aws.md), refresh runs without a terminal, so it can't answer questions such as an MFA code. When the tool asks for input, refresh stops and shows a **Log In** button. Click it to finish the login in a terminal, where you can type the answer.

For SSO profiles, refresh waits up to 5 minutes for you to approve the login in your browser.

## Postgres: TLS certificate error

With **TLS** on, Flint verifies the server certificate and host name. Connections to servers with self-signed certificates or a private certificate authority fail this check.

If you trust the network path to the server, edit the connection and tick **Don't verify certificate (insecure)**. The connection stays encrypted but is no longer protected against someone in between reading the traffic.

## The debugger doesn't start

- Install Delve: `go install github.com/go-delve/delve/cmd/dlv@latest`.
- "Version of Delve is too old for Go version …": each Delve release supports Go versions up to its own; after upgrading Go, upgrade Delve with the same command.
- Enable developer mode once: `sudo DevToolsSecurity -enable`.
- Debugging works for `go` run configurations and Go tests only.

## Profiling a configuration opens the configuration editor

The configuration has no `profileURL`. Add your program's `net/http/pprof` endpoint, such as `http://localhost:6060/debug/pprof/profile?seconds=10` (localhost only). Profiling tests needs no setup.

## Pull Requests view is empty or shows a hint

- Sign in: **Settings ▸ Accounts ▸ Sign in with GitHub**, or **Use the GitHub CLI's Token** if you use `gh`. "No OAuth App is configured" means the client ID is empty: use the CLI's token, or register an OAuth App with Device Flow enabled ([Signing in](../guides/git-and-github.md#signing-in)).
- "GitHub did not accept the token": sign out and sign in again (the token was revoked or expired); for an organization with SAML single sign-on, authorize the token for it on GitHub.
- Make sure the repository has a remote on the host in **Settings ▸ Accounts ▸ Host** (an SSH host alias such as `github-work` is not recognized: add a remote with the real host).
- "GitHub asked Flint to slow down" or "rate limit is used up": wait until the time shown; CI polling uses conditional requests that don't count against the limit.

## Remote images don't show in Markdown

That's intentional. Click **Load remote images** in the preview.

## Where the logs are

Flint's log is `~/Library/Logs/Flint/flint.log`. **Help ▸ Show Logs in Finder** opens it. Secrets and your home path are redacted in it.
