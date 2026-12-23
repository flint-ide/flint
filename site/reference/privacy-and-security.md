# Privacy and security

Flint runs on your Mac and talks to the outside world only through tools you have installed and actions you take. This page explains what leaves your machine and when, how secrets are handled, and how to report a vulnerability.

## No telemetry

Flint has no telemetry, analytics or crash reporting service, and it has no account or server of its own. The only request it makes on its own is the [update check](#update-check), which you can turn off.

## What leaves your machine, and when

Apart from the update check, data leaves your Mac only when you do something that needs it:

| Action | What is sent | Where |
|---|---|---|
| Agent chat, Generate message, Review Changes with Agent, Resolve with agent, Diagnose with AI | Your messages, the context you attach, and whatever the agent reads | Your AI provider, through the `claude` or `codex` CLI or a custom ACP agent you added, and your own account |
| Pull requests, reviews and CI (while a view needs them, and while a check of your pull request runs) | API requests with your GitHub token; your comments, reviews, pull requests and re-runs when you post them (for an agent task's pull request, also [what Flint recorded](../guides/ai-agents.md#what-a-pull-request-says)) | GitHub's API of the configured host (`api.github.com`, or your Enterprise server) |
| Sign in with GitHub | The OAuth App's client ID and scopes, then a poll for the token | The configured GitHub host (`github.com/login/…`) |
| Downloading a failed job's log | A request to the short-lived URL GitHub redirects to, **without** your token | The host GitHub names (for example `*.actions.githubusercontent.com` or `*.blob.core.windows.net`) |
| Settings ▸ Accounts | Your avatar, loaded by the window | `avatars.githubusercontent.com` |
| Help ▸ Report an Issue… | A prefilled issue that you review in your browser before submitting | GitHub, only when you submit |
| HTTP client | The request you send | The server in the request |
| Databases, and the Kubernetes, AWS and Docker extensions | The commands and queries you run | Your servers and cloud accounts, through your own credentials |
| Settings ▸ Extensions (when first opened, and **Refresh Repository**) | A `git` clone or fetch of the extensions repository, with your own git credentials | GitHub (`github.com/flint-ide/extensions`), or the URL in `FLINT_EXTENSIONS_REPO` |
| The [extension index](../extensions/index-format.md) (only **Browse Extensions**, **Check for Updates**, and **Install…** / **Update…** of an extension in it) | Anonymous requests for the index, its signature and the archive you chose, described under [Extensions](#extensions) | GitHub (`github.com/flint-ide/extensions` release files, served from GitHub's download hosts), or the address in `extensions.indexUrl` |
| A [source](../guides/extensions.md#from-another-source) you added in Settings ▸ Extensions (only **Fetch Extensions**, **Refresh**, **Refresh Extension Sources** and **Install…** on it) | For a repository source, a `git` clone or fetch of `https://github.com/<owner>/<repo>.git` with your own git credentials; for an index source, anonymous requests for its index, its signature and the archive you chose | GitHub, or the `https` address you gave |
| [Clone…](../guides/projects.md#clone-a-repository) on a project's repository, after you confirm the URL and the folder | A `git clone` of an https or ssh URL from the project, with your own git credentials | The git host in that URL |
| Markdown preview | Requests for remote images, only after you click **Load remote images** | The image hosts |
| Application updates | One anonymous request for the latest release. Supported macOS builds also request the signed update when a newer version is available. | GitHub's API (`api.github.com`) and GitHub release downloads |

**Images you attach** to a chat go to your AI provider without their metadata (EXIF, GPS), but what they show is not redacted. Claude Code and Codex keep the conversation, images included, in their own folders, as they do in the terminal; Claude Code also writes a copy to its temporary folder. Closing the chat deletes Flint's copies, not theirs.

Agents decide what they read and send to their provider. The [approval policy](../guides/ai-agents.md#what-the-agent-may-do-without-asking) controls what they may do without asking.

Flint's own tools for agents only read, unless you turn on [tools that act](../guides/ai-agents.md#letting-agents-act-in-flint) (run tests, run a configuration, send a request from a `.http` file, query a read-only database connection, add an item to a Flint project). Those are off by default, and each call needs your yes, in the chat or in a dialog Flint shows itself: no approval policy and no "always allow" covers them. What they return goes to the agent's provider like anything else the agent reads, so a response body or query result you approve is shared with it (bounded, with recognized credentials removed).

## Update check

Flint looks for a newer release and can download signed updates on supported macOS installs.

- **What is requested**: `GET https://api.github.com/repos/flint-ide/flint/releases/latest`, GitHub's public endpoint for the latest published release (drafts and pre-releases are left out).
- **What is sent**: only the request itself, with the headers `Accept: application/vnd.github+json`, `X-GitHub-Api-Version` and `User-Agent: Flint/<version>` (for example `Flint/v1.3.0`). No account, token, cookie, machine identifier or information about your code. Like any web request, it shows your IP address to GitHub.
- **When**: a few seconds after Flint starts and then once a day while it runs, at most once every 24 hours. The time of the last check, the release it found and a version you skipped are kept in `state.json`. Development builds (version `dev`) never check on their own.
- Flint downloads the macOS ZIP and its Ed25519 signature from the public GitHub release, following GitHub's release asset redirect. These requests send `User-Agent: Flint/<version>` with no account, token, cookie, machine identifier or project data. Flint verifies the signature using the key built into the app. Choose **Install and Restart** to apply the verified update.
- The status bar shows the available version, **Skip This Version** and **✕** (hide until the next launch). When in-app updates are unavailable, **Download** opens the release page. Background check failures go to the log.
- **Turning it off**: untick **Settings ▸ Updates ▸ Check for new releases**, or set `"checkForUpdates": false` in [`settings.json`](settings.md). Flint then makes no request on its own; **Help ▸ Check for Updates…** (also in the command palette) still checks when you ask.

## Secrets

- **Database passwords** are stored only in the macOS Keychain (service `flint-db`), never in files.
- **GitHub tokens** (from Sign in with GitHub, or imported once from the GitHub CLI after you confirm) are stored only in the Keychain (service `flint-accounts`, account `github:<host>`). The token is used by Flint's native process only: it never reaches the user interface, the log or an error message, and it is sent only to the GitHub API of the configured host, never to a redirect on another host (job logs are downloaded from their redirect without it). `state.json` keeps the account's login, avatar, host and scopes, no token. **Sign Out** deletes the token; revoke it on GitHub's authorized apps page.
- **`GH_TOKEN` / `GITHUB_TOKEN`** (or `GH_ENTERPRISE_TOKEN` for an Enterprise Server) in Flint's environment is used while no account is signed in and is never stored.
- **HTTP client** headers and variable values are never written to the log. Responses and cookies stay in memory.
- **Terminal sessions** are saved with recognized credentials removed from the output.
- Settings, connections, query history, sessions, local file history and the log are readable only by your user.
- **Prompts** Flint keeps to show [which agent made a commit](../guides/git-and-github.md#which-agent-made-a-commit) have recognized secrets removed, stay on this computer, and Flint gives them to no agent.
- **Local file history** leaves out files whose names say they hold credentials and files git ignores. A credential in an ordinary source file is in its earlier versions until they expire or you clear them ([Local history](../guides/local-history.md)).
- **Going back in a chat** keeps copies of changed files the same way, and leaves out the same files. They stay on this computer until they expire or you clear them in Settings ▸ Going Back.

## Redaction

Before text reaches the log file, a bug report, the diagnostics report, or context Flint prepares for an agent (such as Diagnose with AI), Flint removes credentials it recognizes and replaces your home folder path with `~`. Recognized credentials include private keys, AWS access key IDs, GitHub and Slack tokens, API keys, JWTs, bearer and basic auth headers, credentials in URLs, and `password=`-style assignments.

Query history masks passwords in `CREATE/ALTER ROLE … PASSWORD`, `SET PASSWORD` and `IDENTIFIED … BY` (ClickHouse, MySQL) statements.

> **Note:** Redaction is pattern-based. Always review a bug report or an agent draft before sending it.

## Running without a sandbox on Windows

Flint has no sandbox for Windows. Agents, workflow script steps and extension programs run there only after you turn on the switch of that kind in Settings ▸ Windows and confirm it in a dialog of Flint's own, and they then run with all your rights: they can read and change any file you can (your other projects, your SSH keys, browser profiles), run any program and reach any address on the network, and the sandbox settings are not enforced. An agent can also change Flint's settings. The switches are off by default; an agent, a workflow file, an extension or a copied `settings.json` cannot turn one on, and turning one off works at once. A chat that runs this way says "Not sandboxed (Windows)". See [settings](settings.md#windows).

## Extensions

[Extensions](../guides/extensions.md) are programs you install yourself, from the [flint-ide/extensions](https://github.com/flint-ide/extensions) repository in Settings ▸ Extensions (its signed index of prebuilt extensions, or its sources) or from a folder, after a confirmation that shows the program, its permissions and the tools it offers agents. Flint never installs, updates or enables one on its own, and sends nothing about them anywhere.

The signed [extension index](../extensions/index-format.md):

- Flint contacts the index when you click **Browse Extensions** or **Check for Updates** in Settings ▸ Extensions, run the palette commands of the same names, or click **Install…** / **Update to x.y.z…** on an extension of the index.
- **What is requested**: `GET` of the index (`https://github.com/flint-ide/extensions/releases/latest/download/index.json`, or `extensions.indexUrl`) and of its signature (the same address plus `.sig`); for an install, `GET` of that extension's archive at the address the signed index gives. GitHub redirects release files to its download hosts; Flint follows redirects to `https` addresses only.
- **What is sent**: only the requests, with `User-Agent: Flint/<version>`. No account, token, cookie or machine identifier, and nothing about your code or the extensions you have installed. The server sees your IP address and which archive you downloaded.
- **What is trusted**: nothing before the index's Ed25519 signature verified against the public key built into Flint (or `extensions.indexPublicKey`). A download must have the size and SHA-256 the signed index gives, is unpacked with limits (no links, no paths outside its folder, bounded size and file count), must hold the extension and version the index lists, and is installed only after the same native confirmation as a folder. For an update, the confirmation lists the permissions and agent tools it adds.
- **What is kept**: the verified index and its signature in `extension-index/` in Flint's configuration folder, checked again when read. Downloads are unpacked in a temporary folder that is deleted afterwards.
- **Sources you add** (`extensions.sources`): nothing is requested when you add one, only when you ask (see the table above). A repository source is cloned into `extension-sources/` in Flint's cache folder, an index source's verified index is kept in `extension-sources/` in the configuration folder. Nothing from a source is installed before you answer a dialog that Flint's page can't answer for you: the first install from a source asks whether you trust it (remembered in `state.json`, which only Flint writes, until you click **Forget Trust**, change the source's key or remove it), and every install asks for the usual confirmation. An address with a user name, password, query string or fragment, or that isn't `https`, is refused. Flint refuses an extension from a source that has the id of one in Flint's catalog.
- While no public key is configured (the official one is not built in yet), Flint requests nothing for the index.

- An extension whose manifest declares a [sandbox](../guides/extensions.md#the-sandbox) is confined by the operating system (Landlock and seccomp on Linux, `sandbox-exec` on macOS): it reads its own folder, the system's files and, with `workspace.read`, your trusted workspace folders; writes only its own data and temporary folders; and has no network and starts no other program unless it declares that. Your keys, cloud credentials, browser profiles, keyrings, shell history, Flint's settings and other extensions' files are unreadable to it unless its manifest names them, which the confirmation shows.
- An extension without a sandbox (none declared, declared off, or none available on your system) runs with your user's permissions, and Flint can't confine it. The confirmation and Settings ▸ Extensions say which case it is, and **Only run sandboxed extensions** (`extensions.requireSandbox`) refuses to start those. Install only extensions you trust either way: the sandbox limits what a program can reach, not what it does with it, and it does not limit memory or CPU.
- Flint checks what an extension asks of it against the permissions in its manifest: reading files (`workspace.read`), keychain secrets (`secrets`), agent chat drafts (`agent.ask`), terminal tabs (`terminal`). It never passes folders in Restricted Mode, never returns files inside `.git` or credential files such as `.env`, and asks before the first link an extension opens to each site. An extension that marks lines in editors is told which matching files are open under the same rules (trusted folders only, never `.git` or credential files), and gets unsaved text only if its manifest asks for it, which the install confirmation shows.
- Declared network hosts (`network:<host>`) are shown, not enforced: a sandbox allows the network as a whole or not at all.
- With **Run agent tasks in a sandbox** (`agentTasks.sandbox`, on by default on a new Linux installation, off elsewhere and on an installation that existed before, which is offered it once), the agent of every chat in an agent task's worktree (workflow agent and review steps included) runs in the same sandbox: it writes only its worktree, git's objects and its task's branches, temporary folders, its login file, a private copy of its configuration for the task and the folders you add, and cannot read your keys, credentials, shell history, keychains, browser profiles or Flint's folder. It can read your environment variables and its own login, and its network stays open by default (it must reach its model provider), so it can still send what it reads; with `agentTasks.sandboxNetwork` set to `"allowlist"` (Linux only; refused on macOS and with local sockets allowed) it reaches only its model provider and the hosts you list, through a proxy Flint runs. That narrows where data can go but is not data-loss prevention: every allowed host, the model provider included under any account's key, still receives what it sends. Its build tools get cache folders of their own by default (not yours, which could carry code into a build you run unconfined), and its commits on the task's branch are not signed. Flint runs none of the worktree's code outside the sandbox; see [what it does not protect](../guides/ai-agents.md#the-sandbox-for-agent-tasks).
- With **Confine chats in workspace folders** (`agentTasks.sandboxWorkspaceChats`, off by default), the agent of every chat in a workspace folder is confined the same way, with its folder writable and its `.git` read-only: it cannot add a hook or change git's configuration, so your next git command cannot be made to run its code, and you commit. What it writes in the folder is still code your own tools run with your rights; see [what is not protected](../guides/ai-agents.md#confined-chats-in-workspace-folders).
- An extension's secrets are in the keychain (service `flint-extensions`, account `<id>:<key>`), never in `settings.json`, and one extension can't read another's.
- Its process gets a minimal environment, plus only the variables its manifest names in `run.env` (the confirmation lists them), so no tokens or keys from Flint's own environment unless named there, and runs in its own process group, which Flint kills when it stops it or quits.
- Its tools for agents are offered only in trusted folders while Flint's MCP server is on, and can be turned off per extension. A tool the extension declares as acting (`"acts": true`, shown when you install it and in Settings ▸ Extensions) needs your yes before each call.
- Everything it shows is drawn by Flint from plain data; it can't run code in Flint's window.

## Untrusted content

- Folders you open for the first time are in [Restricted Mode](../guides/restricted-mode.md) until you trust them, so opening a repository doesn't run its code.
- Markdown, pull request descriptions and comments are rendered without raw HTML, and `javascript:` links are dropped.
- HTTP response bodies are shown as text in a read-only editor, never rendered as HTML.
- A [dev container](../guides/dev-containers.md) starts only in a trusted folder, when you ask for it, and after a native dialog that lists what its configuration runs on your computer and the options that weaken its isolation. Flint asks again when those files change. Nothing of Flint's, and none of your environment variables except the ones the dialog names and those Docker needs, is passed on; `FLINT_*` never is.
- Names that come from the UI or from tool output (containers, contexts, namespaces, pods) are validated before Flint passes them to a command.
- Extensions are installed only when you choose to, from the signed extension index, the extensions repository or a folder you pick (also with `flint --install-extension <folder>`, which shows the same dialog), after a dialog that Flint's native code shows (code in the window can't answer it) with the extension's program and permissions. What an extension adds is data that Flint draws with its own components: it can't run code in the window. Its theme colors pass the same check as an imported theme (known color names, hex values only). Symlinks inside an extension's folder are refused when it is installed.

## The command line

The [`flint` command](cli.md) talks to the running Flint over a Unix socket in Flint's run directory. Only your user can reach it: the directory and the socket are private, Flint checks the connecting process's user, and the command must present a token from a private file next to the socket, which extensions running in a sandbox cannot read. Each command that changes something is refused when it comes from an agent Flint started. An agent you run outside Flint (a known agent CLI in your own terminal, or in a Flint terminal tab) can run such a command only after you allow that one call in a dialog of Flint's own, with the rules of the agents' tools (their switches, trusted folders only, never from inside an agent task's worktree). Approving a gate and continuing past a failed step stay yours: they are refused to every agent. A program that detached itself from an agent, or an agent Flint does not recognise running outside Flint, looks like you; the check is not a sandbox. On Windows the socket is a named pipe whose security descriptor admits only your user and the system, rejects remote clients and processes of a lower integrity level, and Flint checks the connecting process's user and integrity level before reading a byte; the client checks the pipe's server the same way before it sends the token. Commands that change something are accepted only from Flint's own terminal tabs there. Nothing about the socket leaves your machine.

## Reporting a vulnerability

Don't open a public issue for security problems. Use GitHub's private reporting instead:

1. Go to the [Security tab](https://github.com/flint-ide/flint/security) of the repository.
2. Click **Report a vulnerability** and fill in the form.

Include the Flint and macOS versions (**Help ▸ Copy Diagnostics** gives you a redacted report), a description of the issue and its impact, and steps to reproduce. Don't include real secrets.

You can expect an acknowledgement within 3 days and a fix, or a plan with a timeline, within 30 days. Only the latest release receives security fixes, so check that the issue reproduces there first.

The full policy, including what is in scope, is in [SECURITY.md](https://github.com/flint-ide/flint/blob/main/SECURITY.md).
