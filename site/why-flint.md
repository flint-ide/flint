# Why Flint

There are already good editors. This page explains why Flint exists, what it does differently, and when another tool is the better choice. In short: Flint is a place to get work done with AI agents under your control. The editor and the other tools are there to check and correct what the agents did.

## The problem

Coding agents now write a large share of the code. Claude Code, Codex and others edit files, run commands and fix their own mistakes. Most of the work around them is no longer typing code. It is:

- deciding what to hand to an agent, and giving it the context it needs;
- making sure it follows a process: a plan, the tests, an independent review, your approval;
- keeping several agents busy at once without them stepping on each other;
- reading and reviewing what they changed;
- running, testing and debugging the result;
- looking at what broke in the database, the API, the cluster or CI, and handing it back.

Today's editors were built for the person typing. AI was added later as a side panel, an extension or a separate product. So working with an agent usually means juggling a terminal for the agent, an editor to read the code, a git client to review, a database client, a Kubernetes dashboard and a browser tab for CI. You copy context between them by hand, and the process (did it plan, did it test, who approved) lives in your head.

Flint is built the other way round. The agents do the work, under rules you write down and decisions only you take. Flint is also the rest of what you need to check that work, in one window.

## What Flint does differently

### Workflows: a process the agent cannot skip

A [workflow](guides/workflows.md) is one Markdown file of steps that agents, scripts and you take in order: plan, implement, run the tests, have a second agent review, wait for your approval. A failed test or review sends the work back to the step that can fix it, with the reason, a bounded number of times. A step that waits for you is a gate, and only you can pass it: an agent can start and steer a run if you allow it, but it cannot approve a gate or continue past a failed step, in the app or from the `flint` command. Each run is an agent task with its own branch and worktree, and every step is an ordinary chat or run tab you can open and take over.

### A board for the work you will hand over

A [project](guides/projects.md) is a folder of work items, plain files you share through git, for one or more repositories. **Delegate** starts an agent task, or a workflow run, in each repository an item names. The item's status follows the work, and items can wait for others to be done. The same things are available from a terminal or a script through the [`flint` command](reference/cli.md).

### Bring your own agent, no lock-in

Flint has no model and no AI subscription of its own. It drives the agents you already pay for and trust: Claude Code, Codex, or any agent with an [Agent Client Protocol](https://agentclientprotocol.com) mode (Gemini CLI, OpenCode, …), added in Settings with no code. Your logins, your models, your limits. Switching agents means picking another one in a menu, not changing editors.

### Agents see what Flint sees

An agent in a terminal doesn't know what your language server reports, what you have selected, or which test just failed. Flint gives its agents that context through its own read-only MCP server: language server problems, open files and the selection, the last test results, and, if you allow it, terminal output and cluster status. The agent stops guessing. See [AI agents](guides/ai-agents.md).

### Every failure is one step from the agent

When something fails, Flint offers a one-step hand-off to the agent with the relevant context already gathered, redacted and put in the chat draft for you to review. That covers:

- a test or a build;
- a language server error;
- a crashing pod;
- a slow or failing query;
- a merge conflict.

### Built for reviewing, not just writing

The editor and the Commit panel are there for this. The Commit panel, side-by-side diffs, blame, history and pull request review with inline threads work the way you expect from IntelliJ. [Agent tasks](guides/ai-agents.md) give each agent its own branch and worktree, so several work in parallel and you review and merge each one separately. Edits from agents show up live in the files you have open. Nothing has to be accepted chunk by chunk: you review the result as you would a colleague's.

### The tools to check the work, in one window

Beyond the agents, Flint drives the CLIs you already use, with the same `PATH` and logins as your terminal:

- **Git and GitHub**: commits, diffs and pull request review (`git`, and GitHub's API with your account).
- **Run, test, debug and profile**: run configurations, a test tree, a debugger for Go, Python and JavaScript/TypeScript, and flame graphs.
- **Databases**: PostgreSQL, MySQL/MariaDB, SQLite and ClickHouse with a visual EXPLAIN.
- **An HTTP client** for `.http` files.
- **Infrastructure**, as extensions you install: Docker and Compose, Kubernetes (apps by Flux, Argo CD and Helm, with *Diagnose with AI*), AWS profiles.
- **Real terminals.**

### Fast and light

Flint is a single native process using the system WebView, not Electron. On an Apple M4 Pro, with a fresh profile on a 12,000-file repository, its window appears after 0.29 s and it uses about 120 MB after settling. VS Code uses about 590 MB in the same test. See the [benchmark](https://github.com/flint-ide/flint/blob/main/docs/BENCHMARK.md) for the method and how to repeat it.

### Safe with code you don't trust yet

[Restricted Mode](guides/restricted-mode.md) keeps an untrusted folder from running its own code: no automatic terminal, no language servers that execute the folder's code, and agents ignore the folder's hooks and settings.

Elsewhere:

- secrets are redacted before anything reaches an agent;
- database passwords and API keys live in the system keyring (the macOS Keychain, or the Secret Service on Linux);
- there is no telemetry;
- the scripts of a workflow run in the operating system's sandbox, which stops them reading your keys or writing outside their worktree, and agent tasks' agents (workflow agent and review steps included) run in it too, on by default on a new Linux installation (off by default on macOS, and on an existing installation until you turn it on). Chats in your workspace folders can be confined as well, an opt-in setting: the agent edits files and cannot write `.git`, so you commit. The network stays open for the agent's model provider unless you limit it to a list of hosts (opt-in, and on Linux it needs unprivileged user namespaces).

### Open and simple

Flint is MIT-licensed and keeps its dependencies few: the Go standard library, the editor, the terminal and React. Every user preference is in one `settings.json`. You can import your settings, shortcuts and color theme from VS Code, Cursor or VSCodium, and there is a Vim mode.

## How it compares

A rough guide, from Flint's point of view. Every tool here is good at what it was built for.

| | Strength | Where Flint differs |
|---|---|---|
| **VS Code + an AI extension** | Huge extension ecosystem, every language, and agents such as Claude and Codex built in | Flint is agent-first rather than an extension on top, gives agents the IDE's context, and uses a fraction of the memory. |
| **Grok Build (formerly Cursor), Devin Desktop (formerly Windsurf)** | Polished AI editing and Tab completion | They come with their own AI subscription and models; Flint drives the agents you already use and adds the work around them (workflows with approval gates, the project board, review, tasks, infrastructure). |
| **Zed** | Very fast native editor with its own agent, other agents over ACP and in terminals, and parallel threads in worktrees | Flint focuses on everything around the agent: Git review the IntelliJ way, databases, HTTP, Kubernetes, AWS, debugging, failures handed to the agent. |
| **JetBrains IDEs** | Deep refactoring and language intelligence | Flint is lighter and starts in a fraction of the time, and it is built around coding agents. |
| **An agent in a terminal** | Nothing to install, works anywhere | Flint gives the same agent the IDE's context and gives you written workflows with approval gates, a project board, and the review, run and infrastructure tools around it. |

## When Flint isn't the right choice (yet)

Flint already covers the cases below in part. Each point says what works today and what is still missing, so you can tell whether the gap matters to you.

- **You rely on a particular extension.** Flint's [extensions](guides/extensions.md) come from the [flint-ide/extensions](https://github.com/flint-ide/extensions) repository, from catalogs you add yourself (a GitHub repository or a signed index, for example your company's: [write an extension](extensions/write-an-extension.md) and publish it in your own), or from a folder. There is no extension marketplace, and the catalog holds only a few extensions so far.
- **You work on Windows.** Flint runs on macOS and Linux (x86_64 and arm64, with GTK 4 and WebKitGTK 6.0). On Windows, a [preview you build from source](installation.md#windows-preview), the editor, Git, run and debug, terminals, agents and workflows work. There is no sandbox on Windows yet, so agents and workflows run only after you allow it in Settings, and then with all your rights.
- **Your language isn't Go, TypeScript/JavaScript, Python or Rust.** Flint ships language servers for those four. Other languages (C and C++, Java, Ruby, PHP and more) come as [extensions](guides/extensions.md) from the catalog, each with its grammar, server, test runner and debugger, and when you open a file Flint doesn't know, it suggests the extension that adds it. You can also set any other server in Settings ([a language Flint doesn't know](guides/editor-and-navigation.md#a-language-flint-doesnt-know)). Until one of these is set up, the language gets editing and search only.
- **You need parallel agents in one workflow run, or scheduled runs across several repositories.** A [run can work in several repositories](guides/workflows.md#run-across-several-repositories), with one plan, one review and one approval, and a branch and a pull request in each. Script and review steps can run in parallel, but agent steps still run one at a time, a review reads one repository at a time, and a schedule or an agent's `start_workflow` starts a run in one folder.
- **You need every agent confined, or its network closed by default.** The [sandbox for agent tasks](guides/ai-agents.md#the-sandbox-for-agent-tasks) is on by default for agents in an agent task's worktree (workflow steps included) on a new Linux installation. It is off by default on macOS, where Claude Code keeps its login in the Keychain, which the sandbox closes, and on an installation that existed before (which is offered it once). Chats in your workspace folders are confined only if you turn on [**Confine chats in workspace folders**](guides/ai-agents.md#confined-chats-in-workspace-folders): they then cannot write `.git` (they edit, you commit), and on macOS a workspace chat does not start while the setting is on. Agents you start in a terminal tab and Flint's own headless agents (commit messages, inline edits) are not confined. The network stays open unless you choose **Only listed hosts** (Linux only), which lets a confined agent reach only its model provider and the hosts you list, through a proxy Flint runs. That is not data-loss prevention: every host you allow, the model provider included, still receives what the agent sends it, and without that choice a confined agent can still send what it reads.
- **You want AI completion as you type, above all.** Flint has optional ghost-text completion and next-edit predictions from models you run yourself, but its focus is agents, not completion.
- **You need full remote development, or editing together in real time.** From the desktop app you can [work in a remote machine's folder](how-to/work-on-a-remote-machine.md): browse, edit, search and commit its files with the machine's own language servers, debug its run configurations there, and drive its workflow runs, agent tasks and agent chats, with gates approved in your window. Renaming and code actions, debugging without a run configuration, and running without the debugger do not work remotely yet, and there is no real-time collaboration.

## Next steps

- [Install Flint](installation.md)
- [First steps](first-steps.md): a 10-minute tour
- [Workflows](guides/workflows.md): your first run in ten minutes
- [Build a feature with an agent](use-cases/build-a-feature-with-an-agent.md)
