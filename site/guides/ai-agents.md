# AI agents

Flint is built around coding agents. The agent writes the code; Flint gives it context, shows you what it is doing, and lets you review and run the result. This guide explains the agent chat, how to give the agent context, what it may do without asking, and the other places agents help.

## Supported agents

Flint talks to the agent CLIs you have installed:

| Agent | CLI | Notes |
|---|---|---|
| Claude Code | `claude` | Reports token usage and cost |
| Codex | `codex` | Usually reports tokens but not cost |
| Any agent with an ACP mode | your choice | Added in Settings; see [Other agents (ACP)](#other-agents-acp) |
| Your own agents | Claude Code or Codex | A Markdown file with instructions; see [Defined agents](#defined-agents) |

Flint uses the CLIs directly, with your own sign-in and configuration; it has no account or API key of its own. You can also run either agent's interactive interface in a regular [terminal](terminals.md) tab.

The **default agent** (Settings ▸ Agents) is used for new chats, commit messages and conflict resolution. If you don't pick one, Flint uses the first installed agent. It can also be a [defined agent](#defined-agents).

## Other agents (ACP)

Many coding agents speak the [Agent Client Protocol](https://agentclientprotocol.com) (ACP). Flint can use any of them for chats, "Ask the agent" and commit messages, without code for each agent.

1. Install the agent's CLI and log in with its own command in a terminal, for example `gemini` (Gemini CLI) or `opencode auth login` (OpenCode). Flint stores no API keys for it. Since June 2026 Gemini CLI no longer serves Google's free, AI Pro and AI Ultra plans: it needs a Gemini API key or a Gemini Code Assist Standard or Enterprise licence.
2. Open Settings (`⌘,`) ▸ Agents ▸ **Add a custom agent**. Click a preset (**Gemini CLI** fills in `gemini` with `--acp`, **OpenCode** fills in `opencode` with `acp`; Gemini CLI versions without `--acp` call it `--experimental-acp`) or enter the command and the arguments that start its ACP mode, one per line. The command is a name on your login shell's `PATH` or an absolute path. Name and id are optional.
3. Click **Add Agent**, then **Check**. The first time you check a command line after Flint starts, Flint shows that exact command line and asks you to confirm. It starts the agent in an empty temporary folder, runs the ACP handshake and shows the agent's name and version, or the error. If the check times out, run the same command in a terminal to see what it is waiting for.
4. The agent now appears in the `+` menu (for example **gemini chat**), in "New Chat with gemini" and in the default-agent pickers. Make it the default to use it for "Ask the agent" and commit messages.

Other agents with an ACP mode work the same way once you install them, for example Goose (`goose acp`) or Zed's adapters for Claude Code and Codex (the `claude-agent-acp` and `codex-acp` commands). Check their documentation for the exact command.

What a custom agent can and can't do:

- It starts only in a [trusted folder](restricted-mode.md); in Restricted Mode Flint shows an error asking you to trust the folder.
- Its questions use the same approval policy as Claude Code and Codex (see below).
- Flint lets it read and write files only inside the chat's folder and never inside a `.git` folder (at any depth). Writes into agent or editor configuration (`.claude`, `.codex`, `.vscode`, `.idea`, and `.flint`, which holds the workflows, run configurations, agents, roles and prompts Flint itself runs) ask you first in the chat. Flint offers it no terminal of its own. The agent still runs its own tools with your user's rights, as it does in a terminal.
- **Generate message** runs it once in the repository: Flint lets it read files there, declines every permission request and refuses writes sent through Flint. Its own tools and configuration are outside Flint's control: if the agent's settings let it edit files or run commands without asking, it can still do so, as in a terminal.
- Conflict resolution runs an agent interactively in a terminal, which ACP agents don't have, so Claude Code or Codex does it (the button names which one). Without either installed, the button is hidden.
- A chat with a custom agent can't continue the old conversation after a restart; Flint starts a new one and tells you.

Editing or removing an agent in Settings affects new chats; open chats keep running until you close them.

## Defined agents

A defined agent is an agent you describe in a Markdown file: who it is (standing instructions), and optionally which program and model it runs on. It is an agent wherever Flint asks for an agent name: the chat's agent picker, "New Agent Task…" and Compare agents, the default agent, the review agent, the `start_agent` tool of [orchestration](#letting-agents-act-in-flint) and the [usage](#usage-and-budgets) breakdown.

Use one when you want a lasting role, such as a reviewer that never edits files or a backend developer on a stronger model, that you can pick, hand tasks to (also from the backlog of a [Flint project](projects.md), where an item's `agent` can name it) or let other agents start. A [prompt](#prompt-library) is different: it fills the chat box once, with text you can edit before you send it. A defined agent's instructions apply to the whole conversation, and you don't see them in the chat.

An example, saved as `reviewer.md`:

```markdown
---
description: Reviews a change for bugs; reports, never edits
model: strong
---
You are the reviewer of this repository. Read the diff and the code around it.
Report bugs with file and line. Do not change files.
```

The front matter between the `---` lines is optional, one `key: value` per line (`#` starts a comment), as for prompts. Unknown keys are ignored.

| Part | Rule |
|---|---|
| Name | The file name without `.md`: lowercase letters, digits and `-`, starting with a letter, at most 32 characters. `claude` and `codex`, and the id of a custom agent, can't be used. |
| `description` | Optional. One line for the pickers, at most 200 characters. |
| `engine` | Optional. `claude` or `codex`. Pins the agent to that program. |
| `model` | Optional. A [model tier](#model-tiers), `fast`, `balanced` or `strong`, works with or without `engine`. Any other value is a model name, which needs `engine`, because model names belong to one program. Replaces the model from Settings ▸ Agents for this agent. |
| Text after the front matter | Required: the standing instructions, at most 16,000 characters. |

A file is at most 64 KB, and a folder is read up to 50 files.

### Where the files live

- **Personal**: `agents/<name>.md` in Flint's configuration folder (`~/Library/Application Support/flint/agents`); yours only, in every folder.
- **Repository**: `.flint/agents/<name>.md` in a workspace folder, shared with your team when you commit it.

**New Agent…** in Settings ▸ Agents ▸ Defined agents, or "New Agent Definition…" in the command palette, asks for a name and a place and opens the new file from a template. It never overwrites a file, and refuses a repository agent in a folder in Restricted Mode. **Open** in the list opens a file in the editor. Flint has no other editor for them: a definition is a file.

![Settings ▸ Agents: the list of defined agents with their engine, model and source, and the New Agent… button](../images/defined-agents-settings.png)

The list in Settings shows each agent's name, engine, model, where it comes from, its description and the files Flint couldn't use, each with the reason. A file that breaks a rule is skipped, never half-used. Pickers show a pinned agent as "reviewer · claude", and one without an engine as "reviewer · default (claude)", with the program it would use now, followed by its model if it sets one: a tier with the model it means on that program now, "strong (opus)", or just "strong" when the program has no model for it. An agent is listed only when its program is installed.

### The engine

With `engine`, the agent always runs on that program. Without it, the agent is a role that works whichever CLI each person has: it runs on your default agent when that is Claude Code or Codex, otherwise on the first of them that is installed. A defined or custom agent set as the default is not followed. Without either installed, the agent isn't listed.

The engine is chosen when a conversation starts, so changing the default agent applies to the next conversation. A conversation keeps the engine it started on, also after a restart, whatever the default is by then.

The program's own settings still apply: its path and extra arguments from Settings ▸ Agents, the approval policy, [Flint's MCP server](#what-agents-can-see-in-flint) and its tools, and usage and cost.

The instructions reach the program as standing instructions for the whole conversation, when it starts and when it resumes: Claude Code gets them with `--append-system-prompt`, Codex as its developer instructions. They are passed as one argument or field and never through a shell.

A [review](#review-changes-with-agent) by a defined agent follows its instructions too: set a reviewer as the review agent in Settings ▸ Agents ▸ Review, and it reviews by its rules (Codex gets them as its developer instructions for that run). Reviews of pull requests and **✦ Fix it** go to the chat, so a chat with a defined agent has them as well.

Two places need only the program and leave the instructions out. **✦ Generate message** and **Edit with Agent** use the engine and the model of the agent, because Flint's own prompt there asks for an answer in a fixed format. **Resolve with claude** (or codex) runs the plain engine in a terminal.

When an agent [starts another one](#letting-agents-act-in-flint) with a role meant for `claude` (or `codex`), a defined agent that runs on that program fits the role too; a role meant for a defined agent fits only that one.

### Model tiers

Model names belong to one program: `opus` means nothing to Codex. A tier asks for a kind of model instead, so a role shared with a team can say "use a strong model" and work on whichever program each person runs it on:

| Tier | Claude Code | Codex |
|---|---|---|
| `fast` | `haiku` | the model from Settings ▸ Agents |
| `balanced` | `sonnet` | the model from Settings ▸ Agents |
| `strong` | `opus` | the model from Settings ▸ Agents |

Each program's block in Settings ▸ Agents has a field per tier (**Fast model**, **Balanced model**, **Strong model**) that says which of its models the tier means for you. For Claude Code, an empty field uses the default above (Claude Code's own aliases); for Codex, whose model names change, there is no default, and a tier without a model runs on Codex's model from Settings, as if the definition named none. To make a Claude Code tier do the same, set it to `""` in `settings.json` (see [agents](../reference/settings.md#agents)).

The tier is resolved when a conversation starts, on the program it starts on, from your settings at that moment: an agent without `engine` and with `model: strong` runs on `opus` with Claude Code and on your mapped model with Codex. A resumed conversation resolves it again on the program it started on. A review, a commit message and Edit with Agent resolve it the same way.

A tier can only become a model from your own settings or the defaults above, so a repository's file can name a tier but can't choose what it means.

![Settings ▸ Agents: the Fast, Balanced and Strong model fields of Claude Code with their defaults](../images/agents-tiers.png)

### Trust and names

- Repository definitions are not loaded at all in a folder in [Restricted Mode](restricted-mode.md): their text would steer an agent with words from a repository you haven't trusted. Settings ▸ Agents says how many files were ignored and where. They load once you trust the folder.
- A personal definition wins over a repository one with the same name, and the repository's file is reported as not used. A repository can't replace an agent you rely on. With several folders open, the first one wins.
- Names that are taken (`claude`, `codex`, a custom agent's id) are reported as problems, and so is a symbolic link that leaves its folder.

### When a change applies

Flint reads the files again whenever it lists agents or starts or resumes a chat. A new, changed or removed file applies to the next conversation; there is nothing to restart. Conversations that are running keep what they started with. If you reopen a chat after its definition is gone, Flint can't resume it and says which agent is missing.

When the default agent or the review agent names a defined agent that isn't available (the file is gone, the folder isn't trusted, the program isn't installed), Flint falls back as it does for a custom agent that is missing.

### What an agent may do

A definition can also say what the agent may do: which tools it has, which of its requests Flint answers by itself, where it may edit, and how much it may do. These keys only ever **take away** from your own settings: an agent never gets more than your approval policy (Settings ▸ Agents), the Flint tools you switched on and your usage budgets give every chat. That holds for a repository's agents too, so a trusted repository can make its agents stricter, never freer.

```markdown
---
description: Reviews a change for bugs; reports, never edits
model: strong
tools: read, commands
auto-approve: reads
flint-tools: get_diagnostics, get_test_results
max-turns: 20
daily-usd: 3
---
You are the reviewer of this project. …
```

```markdown
---
description: Works on the API only
engine: claude
scope: internal/api/**, docs/api/**
outside-scope: refuse
daily-tokens: 2000000
---
You are the API developer. …
```

| Key | Values | Without it | What it does |
|---|---|---|---|
| `tools` | Any of `read`, `edit`, `commands`, `web` | all four | The tools the agent has at all. `read` is always there: `tools: read` is a read-only agent. `edit` is writing, moving and deleting files, `commands` running shell commands, `web` fetching pages and searching. A tool left out is removed from the program where it can be, and refused by Flint when the program asks for it. |
| `auto-approve` | Any of `reads`, `edits`, `commands`, or `none` | all three | Which requests Flint may answer without asking you, **when your approval policy does too**. `commands` stands for everything that is neither a read nor an edit, which only "Do everything" answers. `none`: you answer every request. |
| `scope` | Paths relative to the folder, with `*`, `?` and `**` | the whole folder | Where the agent may edit. `src/**` is everything under `src`, `*.md` a Markdown file at any depth, a folder name covers what is inside it. Reading is not limited. |
| `outside-scope` | `ask` or `refuse` | `ask` | An edit outside the scope: `ask` always asks you; `refuse` turns it down and says so in the chat. |
| `flint-tools` | Names of [Flint's tools](#what-agents-can-see-in-flint), or `none` | every tool you switched on | The Flint tools the agent gets, of those switched on in Settings. |
| `max-turns` | 1 to 1000 | no limit | Messages per chat: after that many turns the chat takes no more, and you start a new chat with the agent. |
| `daily-usd` / `daily-tokens` | an amount / a number of tokens | no budget | What the agent may use in a day, over all its chats, counted as in the [Usage panel](#usage-and-budgets). |

A value that breaks a rule (an unknown tool, a path starting with `/` or containing `..`, a number out of range) makes the whole file a problem, listed in Settings: Flint never runs an agent without the limits its file asks for.

How the programs apply it:

| The definition says | Claude Code | Codex |
|---|---|---|
| no `edit` | its edit tools are disallowed (`--disallowedTools`) | runs with a read-only sandbox |
| no `commands` | its shell tools are disallowed | Flint refuses every command it asks to run; Codex still runs its own known read-only commands (`ls`, `cat`, `rg`) as reads |
| no `web` | its fetch and search tools are disallowed | Flint refuses requests for network access; Codex's own web search stays |
| narrower `auto-approve`, or a `scope` | asks Flint before every edit (Flint's default) | asks before every edit and every command, because otherwise it would edit without asking and a scope couldn't be kept |

What the program pre-approves itself (an `allow` rule in your or a trusted project's Claude Code settings) never reaches Flint, so `auto-approve` and `scope` can't apply to it; `tools` still does, because a disallowed tool stays disallowed whatever allows it. A profile is a policy over what the agent asks, not a sandbox: an agent with `commands` can still change any file through a command you approve.

A chat whose profile narrows approvals, has a `scope` or leaves tools out never offers **Always allow** (or Codex's **Allow for this session**): such an answer would let the program go on without asking Flint, past the scope. When Codex asks to widen its sandbox for the session (writes under a folder, network access), Flint treats it as an edit of that folder (or as web use): refused without `edit` (or `web`), checked against the scope, and never answered by itself in a narrowed chat. A move is checked at both ends: the place a file goes must be inside the scope too.

Where you see it: the agent pickers show a summary under the agent ("read-only · no web · auto-approves reads · 20 turns · $3/day"; "read-only" means no edit tools and no commands, "no edit tools" that commands are still allowed), the chat's header shows it as a chip whose tooltip lists the whole profile, and Settings ▸ Agents shows it next to each definition. A request Flint refuses appears in the chat as "refused: reviewer may not run commands".

When a limit is reached, the chat says why and takes no new messages: "paused: reviewer's daily budget of $3.00 is spent ($3.04)" or "paused: this chat reached reviewer's limit of 20 turns". Every turn counts, including one that ended in an error or that you stopped. An agent's own budget always pauses it (whether or not **Pause new turns over budget** is on) and only that agent; **Continue anyway** in the budget warning lets it go on, as for the daily budget. Your daily and task budgets still apply to it too. In a [workflow](workflows.md), a step stopped by either limit holds the run until you resume it, as the usage budget does; a queued task of the agent waits while its budget is spent.

A conversation uses the definition as it was when it started; a resumed one uses the file as it is now.

### What a definition can't do

It chooses a program, a model, text and the limits above, nothing else. It has no arguments (a prompt's `args` are not supported here), and it can't add tools, approve more or set environment variables, so it can't widen what an agent may do. The program's settings and your approval policy stay yours.

Not supported yet:

- A custom ACP agent as the engine, pinned or as the default.
- Running one role on a program you choose in the picker.
- Confining one agent's processes in the OS sandbox, the machine an agent runs on, a scope across repositories or for reading, and editing a profile in Settings.
- Defined agents in the background session host.
- Workflows between agents, such as running the reviewer when a task finishes.

## The chat

Open a chat from the `+` button in the tab bar (**claude chat** / **codex chat**, a custom agent or a defined agent) or with "New Chat with claude" / "New Chat with codex" in the command palette. A chat starts in the active tab's folder.

A chat shows:

- the streamed response;
- each tool call, with a mini diff for file edits;
- the agent's plan, when it makes one;
- after each turn, the list of changed files (click one to open it);
- the agent's reasoning, if you tick **thinking** in the header.

Type in the box at the bottom. `↵` sends, `⇧↵` adds a new line. While the agent works, `Esc` or **■ Stop** stops it.

### Go back to an earlier message

Point at one of your messages and click **↶** (**Go Back to Here…**), or run "Go Back to the Last Message…" from the command palette. The dialog shows what would change, before anything does:

- **Files**: every file that comes back to what it was before the message. Click one for its diff. Only what this agent changed is ticked. Files you or another chat changed, files changed since, and files with unsaved edits are listed below with the reason; they stay as they are unless you tick them.
- **Conversation**: with Claude Code and Codex, a copy of the chat that ends before the message. Other agents can't do that, so you can open a new chat whose draft quotes the last messages instead. Either way your message is the draft, nothing is sent, and the old chat stays.

Pick one or both. After the files are back, **Undo** puts them as they were; later, use "Undo Going Back in the Chat" in the palette.

What it doesn't do:

- It doesn't undo what commands did in databases, on the network or outside the chat's folder.
- It doesn't touch commits or branches. If the agent committed since, the files that come back show up as changes.
- Files git ignores, files that hold credentials, and very large files are not kept, so they can't come back.

It is off while the agent works. How long the files are kept is in [Settings ▸ Going Back](settings.md#going-back); from a terminal, see [`flint chat back`](../reference/cli.md).

### Usage and cost

The chat header shows cumulative input and output tokens, the cost in USD when the agent reports it, and a context bar (for example "42% context") with details in a tooltip. The status bar shows the total for the folder, or for the whole workspace when several folders are open. For totals over days, budgets and an export, see [Usage and budgets](#usage-and-budgets).

### Chats after a restart

Open chats are part of the window's session. After a restart you see the transcript again, and the agent picks the conversation up with your next message. If a conversation can't be resumed, Flint starts a new one and tells you.

## Giving the agent context

| How | What is attached |
|---|---|
| `⌘L` in an editor | The selection, or the current file when nothing is selected |
| `⌘L` in a terminal, or right-click ▸ **Send to agent** | The selected output, as a code block |
| **＋ current file** in the chat | The file open in the editor |
| `@` in the message box | A file of the folder |
| Paste, drop or **image** in the message box | [Images](#images) |
| File tree ▸ **Add to Agent Chat** | The file |
| **Fix with agent** on a language server problem | Path, line and column, severity, source, message and the surrounding lines |
| **Fix all N in file** (`⌥⇧⌘L`) | Every problem in the file |
| **Fix with agent** in the Tests tab, or "Fix Failed Tests with Agent" | The failed tests and their output |
| **Fix with agent** in the run panel when a run failed, or "Fix Failed Run with Agent" | The command, how it ended and the last 80 lines of output (environment variable names, never their values) |
| **Ask agent** under a SQL error, or "Ask Agent about Query Error" | The statement, the error, the database type and name and its table names; never the host, user or password |
| **Ask agent** on a failed HTTP response, or "Ask Agent about HTTP Failure" | The request as written (variables not filled in, credential headers redacted), the status, headers and the start of the body, or the error |
| **Fix with agent** / **Ask agent** in the paused debugger, or "Ask Agent about Debugger Stop" | Why it stopped, the panic message, the top stack frames and the frame's variables (values cut short) |
| **Diagnose with AI** in the [Kubernetes extension](kubernetes.md)'s panel | Rollout state, problems, events and recent logs, with secrets redacted |

Context goes to the chat of the folder it belongs to: the active or most recently used chat there, or a new chat with the default agent if there is none. It lands in the draft so you can add your own words before sending. `⌥`-click sends it immediately. Each action has a palette command you can bind a key to in Settings ▸ Keybindings.

Everything Flint adds to the draft this way is redacted first, in one place: tokens, keys, passwords and your home folder are replaced, and from a credentials file (`.env`, keys, kubeconfig) only the path goes along. If redaction fails, nothing is added. What you type yourself is left alone.

### Images

Show the agent what you see: a screenshot of the bug, a mock-up, a photo of a sketch. In an agent chat:

- **Paste** it with `⌘V` (`Ctrl+V`). When the clipboard also holds text, as from a spreadsheet, the text is pasted.
- **Drop** image files on the message box. Anywhere else in the window a dropped file opens in a tab.
- Click **image** and choose files.
- Attach an image of the project as you attach any file: `@`, **＋ current file**, or **Add to Agent Chat** in the file tree.

It appears small above the message box, with ✕ to remove it. You can send images without any text. In the transcript, click one to see it large, and again for its actual size. They are still there after a restart. An image that a tool of the agent returned, such as a screenshot or an image file it read, is in the tool call's details.

- **Formats:** PNG, JPEG, GIF and WebP, told by the content of the file and not by its name. SVG is text to an agent: attach it as a file.
- **Size:** up to 10 images per message. A large one is scaled down to 2000 pixels on its longer side, and the message box says so. An animation that is scaled down keeps its first frame only.
- **Metadata is removed:** EXIF with its GPS position, comments and the like. What the picture *shows* goes to your AI provider as it is. Flint cannot redact it, so look for passwords and personal data before you send a screenshot.
- **Which agents:** Claude Code takes images. So does Codex, unless the model it uses reads only text, and any [ACP agent](#other-agents-acp) that says it does. For the others the message box says so as soon as you attach one, or, in a chat restored after a restart, when you send the message. The message then stays in the box; it is never sent without its image. An image file of the project is attached by its name instead.

Flint keeps the images of open chats in a private folder of its own and deletes them when you close the chat ([Files and data](../reference/files-and-data.md)). They are not sent to a chat in a [remote workspace](../how-to/work-on-a-remote-machine.md): put the file in the project on that machine and name it in the message.

To have screenshots of *your app* in front of you when you approve a workflow run, see [Get screenshots at the approval](../how-to/screenshots-at-the-approval.md).

### Instructions that no longer fit

An agent reads `CLAUDE.md` or `AGENTS.md` in every session, also the parts that are out of date. Flint checks whether the paths, links and commands these files name are still there: `docs/old.md`, `make lint`, `npm run build`, `task deploy`, `go run ./cmd/tool`.

- When you open or save such a file, what is missing is underlined. Hover over it to see what is wrong, with **✦ Ask agent**.
- "Check Agent Instructions" in the command palette checks all of them in the open folders and lists the findings in Settings (`⌘,`) ▸ **Agent Context** ▸ **Instruction files**. Click one to go to the line.
- In a terminal: `flint file instructions` ([Command line](../reference/cli.md#files)).

**✦ Ask agent** puts a request to correct the file in the chat draft. Flint changes nothing by itself.

It checks `CLAUDE.md`, `CLAUDE.local.md`, `AGENTS.md` and `AGENTS.override.md` in any folder, and the Markdown files in `.claude/rules` and `.flint/agents`. It looks the names up, runs nothing and asks no model. Whatever is not clearly a path or a command of the repository (an example, a placeholder, something a build makes) is left alone, so it can miss something.

## Prompt library

Prompts you use again and again live in Markdown files, and every agent chat offers them the same way: type `/` in the chat box and a list opens with each prompt's name, description and where it comes from (**repo**, **personal** or **built-in**). Keep typing to filter it; `↑`/`↓` move, `↵` or `Tab` chooses. The chosen prompt replaces the draft with its text, placeholders filled in, so you can read and change it before you press `↵` to send. Nothing is sent on its own.

"Run Prompt…" in the command palette does the same from anywhere: it puts the prompt into the current chat's draft, or opens a chat with your default agent.

### Built-in prompts

| Prompt | Asks the agent to |
|---|---|
| `/review` | Review the uncommitted changes (the diff is included) without changing files |
| `/test` | Write tests for the selection or the current file and run them |
| `/explain` | Explain the selection or the current file without changing files |
| `/fix` | Fix the problems the language server reports in the current file |

Commit messages already have their own button in the Commit panel, so there is no prompt for them. Turn the built-ins off in Settings ▸ Agents ▸ Prompts. A personal or repository prompt with the same name replaces a built-in one.

### Your own prompts

"New Prompt…" asks for a name and a place and opens the new file from a template:

- **Repository**: `.flint/prompts/<name>.md` in the repository, shared with your team when you commit it.
- **Personal**: `prompts/<name>.md` in Flint's configuration folder (`~/Library/Application Support/flint/prompts`, shown in Settings ▸ Agents ▸ Prompts); yours only, in every folder.

A repository prompt replaces a personal one with the same name, which replaces a built-in one. The name is the file name: letters, digits, `-` and `_`. Files are read each time the list opens, so an edit shows up right away.

```markdown
---
description: Review the changes against our API guidelines
agent: claude
args: ticket
---
Review my uncommitted changes on {{branch}} for ticket {{ticket}}.
Check them against docs/api-guidelines.md.

{{diff}}
```

The front matter between the `---` lines is optional, one `key: value` per line (`#` starts a comment):

- `description`: the line shown in the list.
- `agent`: only offer the prompt in chats with this agent (`claude`, `codex`, a custom agent's id or the name of a [defined agent](#defined-agents)). "Run Prompt…" opens a chat with that agent if needed.
- `args`: names you are asked for when you choose the prompt (comma-separated, up to 8), used as `{{name}}` in the text.

Flint fills these placeholders:

| Placeholder | Becomes |
|---|---|
| `{{selection}}` | The selected text of the editor you used last, as a code block with secrets redacted (empty when nothing is selected; only a note for a credentials file such as `.env`) |
| `{{file}}` | That editor's file, relative to its workspace folder |
| `{{problems}}` | The language server's problems in that file, one per line, secrets redacted |
| `{{diff}}` | The uncommitted changes, including new files, as a `diff` code block (at most 60 KB, secrets redacted). Credentials files (`.env`, keys, kubeconfig, …) are left out and only named |
| `{{branch}}` | The current branch |

Placeholders are filled once: text that a value brings in (a selection containing `{{diff}}`) is left as it is, and an unknown `{{name}}` stays in the draft for you to see.

### The agent's own slash commands

Claude Code and other agents have slash commands of their own (`/compact`, …). When what you typed doesn't match a Flint prompt, the list says so and `↵` sends it to the agent unchanged. To send a command that has the same name as a Flint prompt (Claude Code's `/review`, say), press `Esc` to close the list, then `↵`. Anything after a space (`/compact keep the API notes`) also goes to the agent as typed.

### Prompts in Restricted Mode

A prompt is only text for the draft: it never runs anything, in any folder. In a folder you haven't trusted, the repository's prompts are still listed, marked **untrusted repo**, so read them before you send them. They can't replace a built-in or personal prompt: with a hostile `.flint/prompts/review.md`, `/review` stays Flint's own, and the list says that a file was skipped. Prompt files must be regular files of at most 64 KB inside `.flint/prompts`; links that lead out of the folder are ignored.

## What agents can see in Flint

An agent chat in Flint can also look things up by itself. Flint runs a small [MCP](https://modelcontextprotocol.io) server and offers it to every chat, so the agent can read what Flint knows and a terminal doesn't:

| Tool | What the agent gets | Default |
|---|---|---|
| `get_diagnostics` | The errors and warnings the language servers report, for the chat's folder, a subfolder or a file. Only files a language server has checked are included: usually the open files and, for Go, their packages. | On |
| `get_editor_state` | The files open in the editor (and which have unsaved changes), the active file, and your selection with its text, or the cursor position. Ask about "this function" and the agent can see which one. | On |
| `get_test_results` | The last test run in Flint: totals, and each failed test with its location and output. | On |
| `query_code` | Where a symbol is declared, used or implemented, who calls a function and what it calls, or the symbols of a file or the folder. The language server answers, so it is more exact than a text search. | On, where a language server can answer |
| `find_call_path` | The [chains of calls](editor-and-navigation.md#language-servers) that lead from one function to another. | On, where a language server can answer |
| `get_project` | The [Flint projects](projects.md) (folders of work items) Flint knows whose folder is trusted, and their items: id, title, status, priority, agent, repositories, the items each waits for and whether it is ready, and text. Asked by the agent of a project's item, its project comes first, in full, with that item marked. | On with the Projects feature |
| `get_terminal_output` | The recent output your terminals and run consoles printed while they were in the chat's folder (dev servers, builds), as plain text without colors. | Off |

These tools only read. Claude Code shows them as `mcp__flint__…`.

- Diagnostics, editor state, test results and answers about code show only the state of the chat's own folder. With the default approval policy ("Read and search the folder" on) Claude Code runs them without asking, so the agent can look at what you are looking at without a prompt each time.
- A language server can run a project's code and works outside the [sandbox](#the-sandbox-for-agent-tasks). So the code tools don't answer about a folder in Restricted Mode, about one a sandboxed agent wrote, or to a sandboxed agent; those search the files themselves. For Go and TypeScript Flint starts the server when an agent asks; any other server must already run, which it does once you open a file of that language.
- `get_project` shows every trusted project Flint knows to any chat, not only one that belongs to the folder the chat works in, so it isn't one of the read tools that run without asking: like Flint's other tools outside that list, Claude Code asks before each call, unless you chose "Do everything". Projects whose folder is in Restricted Mode are left out. It has no switch under Agent Context; it goes with the Projects feature (Settings ▸ Extensions ▸ **Built-in**). See [What agents can see](projects.md#what-agents-can-see). Adding items is a separate tool that acts, below.
- An agent that a project's **Delegate** starts doesn't need to call it first: its first message already starts with the project's context (its `PROJECT.md`, its item, what the item depends on and what else is in progress). See [Project context](projects.md#project-context-what-every-agent-knows).
- Terminal output can show anything you saw, such as a token printed in a terminal. It is off until you turn it on, and then the agent asks before each call, even with "Read and search" on. This keeps Flint's rule that nothing goes to an AI provider without you seeing it.
- Codex and custom agents decide about all of them with their own rules.

### Letting agents act in Flint

You can also let an agent do a few things the way you do them in Flint, so the result shows in Flint's own tabs and not only in the chat. These tools are off until you turn their group on in Settings (`⌘,`) ▸ **Agent Context** ▸ **Actions**; a tool that is off isn't offered to agents at all.

| Tool | What it does | Where you see it |
|---|---|---|
| `run_tests` | Runs a Go package, a `_test.go` file or a JS/TS test file (optionally single tests) in Flint's test runner, like the ▶ in the gutter, and waits for the results (two minutes by default; a longer run answers with the results so far). | The **Tests** tab |
| `run_configuration` | Starts or restarts one of the folder's [run configurations](run-debug-test.md) by name and returns once it started. | The configuration's tab in the run panel |
| `get_run_output` | Reads the last lines of a run and whether it exited. Offered with `run_configuration`; it only reads. | |
| `send_http_request` | Sends one named request (`### name`) of a `.http` or `.rest` file in the folder, as saved on disk, optionally with an environment. Returns the status, the headers and the start of the body. | The file's response tab and history |
| `run_sql_query` | Runs one reading statement (`SELECT`, `WITH`, `SHOW`, …) on a saved database connection, **only if that connection is read-only**, and returns up to 500 rows. | The connection's query history |
| `add_project_item` | Adds one `todo` item to the backlog of a [Flint project](projects.md) whose folder is trusted: title, text, and optionally priority, agent, repositories, the items it waits for and whether one agent works in all its repositories. It can't change, delete, re-status or delegate items. Switch: **Add project items**. | The Projects panel and the item's file |
| `delegate_project_item` | Delegates one ready item of a [Flint project](projects.md#what-agents-can-delegate) the chat's folder is in, exactly as your Delegate click does: agent tasks in every repository it names, run by its agent or workflow. Never an item that waits for others, never from a project whose folder is untrusted, never from an agent task's chat or worktree. Switch: **Delegate project items**. | The Projects panel, Agent Tasks and Workflows |

**You are asked before every call.** Nothing an agent starts this way runs without your yes to that one call:

- **Claude Code** asks in the chat: a permission card with the tool and its arguments, with **Allow once** and **Reject** only. There is no "Always allow" for these tools, and the approval policy doesn't answer them, not even "Do everything".
- **Codex and custom agents**, and Claude Code when its own settings already allow the tool, don't reliably ask in the chat. Flint then asks in a dialog of its own that shows the folder, the tool, what it would do (the command, the request's URL, the SQL) and its arguments.
- If you don't answer within five minutes, nothing runs. A dialog already on screen then stays until you close it (Flint can't close it for you), and answering it runs nothing; one still waiting behind another of Flint's dialogs by then is never shown.

What the tools accept is narrow on purpose:

- Paths, test names, run configurations, requests and environments must exist in the chat's folder. The agent never passes a command line, a URL or connection details: it can only name what is already there. It can still edit those files like any other, so read the dialog or the card.
- A request's body file must be inside the workspace, as in the editor.
- `run_sql_query` refuses a connection that isn't read-only and says how to make it one (Edit Connection ▸ Read-only). It takes one statement without a semicolon inside it. Saved connections aren't tied to a folder, so a chat in any trusted folder can ask for any read-only connection.
- `add_project_item` shows you the project, the title, the item's settings and the start of its text before it writes, refuses a project whose folder is in Restricted Mode and an item Flint can't read, and adds at most 50 items per chat. See [What agents can add](projects.md#what-agents-can-add) and [Plan with an agent](projects.md#plan-with-an-agent).
- Answers are bounded and redacted like the read tools' (response cookies are hidden).

Codex decides about MCP tools by its own rules and may refuse a tool that isn't read-only before Flint is asked.

How it is protected:

- The server listens only on `127.0.0.1`, on a port the system picks. It starts with the first chat and closes when you switch it off or quit.
- Each chat gets its own random token, which stops working when the chat's agent stops or its folder is closed. An agent only ever sees its own folder. Requests without a valid token, or from a web page, are refused.
- Terminal output is kept by where it was printed: output from before a terminal moved into the folder (with `cd`) isn't shown. A command that changes folders and prints in one go (`cd ~ && cat secrets`) can still land in the folder's part, because Flint learns the new folder just after the output.
- The token reaches the agent through the `FLINT_MCP_TOKEN` environment variable (Claude Code expands it in the server's `Authorization` header; Codex reads it with `bearer_token_env_var`) or the ACP connection, never on a command line. Programs the agent runs inherit the variable, so they can use the tools too while the chat lasts.
- Answers are bounded in size, and credentials (keys, tokens, passwords in URLs) are redacted before they reach the agent.
- Folders in [Restricted Mode](restricted-mode.md) get no access.

Which agents get it:

- **Claude Code**: through `--mcp-config`, next to your own MCP servers.
- **Codex**: through `-c mcp_servers.flint…` overrides, when `codex mcp add --help` shows it supports HTTP MCP servers (`--url` and `--bearer-token-env-var`); an older Codex starts without it.
- **Custom (ACP) agents**: when the agent says it can connect to HTTP MCP servers (`mcpCapabilities.http`); otherwise not.
- Commit messages and other one-shot runs don't use it.

To turn it off, or to switch single tools and action groups on or off, open Settings (`⌘,`) ▸ **Agent Context**. Switching the server off closes it and cuts running chats off at once. See [`mcpServer`](../reference/settings.md#mcpserver) for the keys.

## What the agent may do without asking

The link in the chat header (for example **auto: edits**) shows and changes the approval policy. The policy is shared by all chats and kept between runs.

| Option | Default |
|---|---|
| Edit files in the folder | On |
| Read and search the folder | On |
| Do everything (commands too) | Off |

With the defaults, the agent edits and reads files inside the folder without asking, and asks before running any command or touching files outside the folder. For a [joint group](#joint-groups-one-agent-in-several-repositories), the folder means the group's worktrees together. When it asks, a permission card appears in the chat with the choices the agent offers. If you choose to always allow a Claude command, Claude Code records that in `.claude/settings.local.json` in the folder, as it does in the terminal.

The same switches are in the command palette as "Toggle Auto-Approve: Edit Files", "Toggle Auto-Approve: Read and Search" and "Toggle Auto-Approve: Do Everything (Commands Too)".

> **Warning:** "Do everything" lets the agent run any command without asking. The agent's own sandbox still applies, but Flint no longer stops to ask you.

You never have to accept diffs one by one. Edits are applied directly, show up in the editor and the gutter markers, and you review them in the Commit panel (`⌘K`), where you can roll back anything you don't want.

## Commit messages and merge conflicts

- **✦ Generate message** in the Commit panel gives the agent the diff of the ticked files and your recent commit messages. The result lands in the message field for you to edit.
- **Resolve with claude** (or your default agent, when it is Claude Code or Codex) appears when there are merge conflicts. It opens an interactive agent session in a new terminal. The agent runs `git add` on resolved files but doesn't commit.
- **✦ Ask Agent** on one conflict in the [merge editor](git-and-github.md#merge-conflicts) puts that conflict, both sides and the base into the chat draft; the agent edits only that block, and you mark the file resolved yourself.

## Review Changes with Agent

Before you commit, let an agent look over what you changed: **✦ Review** in the Commit panel, **✦ Review** in a diff tab, or "Review Changes with Agent" in the palette.

- It reviews the changes ticked in the Commit panel, as the panel shows them (the last commit against your working tree, staged or not). Settings ▸ Agents ▸ Review can make it review every change instead, and a review started from a diff tab always includes that tab's file.
- The reviewing agent (the default agent unless you pick another in Settings ▸ Agents ▸ Review) runs once, headless, like **Generate message**. A [defined agent](#defined-agents) reviews by its own instructions, on its program and model. It gets each file's diff with the line numbers of the new version and may read other files to check how the code is used. Only files `git status` reports as changed are reviewed.
- What the agent can read on its own depends on the agent:
  - **Claude Code** gets only Read, Grep and Glob, no MCP servers, and deny rules for credential files: the files Flint treats as credentials (`.env*`, `.envrc`, keys and certificates, `credentials`, kubeconfig, Terraform variables and state, `secrets.yaml` and the like) anywhere in the folder, and `~/.ssh`, `~/.aws`, `~/.kube`, `~/.gnupg`, `~/.config/gcloud`, `~/.azure`, `~/.docker/config.json`, `~/.netrc`.
  - **Codex** runs in its read-only sandbox: it can't change files, but it can read any file you can, including credentials outside the folder.
  - **A custom agent** gets a one-shot session in which Flint declines every permission request and refuses writes sent through Flint. Its own tools and configuration are outside Flint's control: an agent started with an auto-approve flag (such as `--yolo`) runs them without asking, so its reviews are not read-only. Settings ▸ Agents ▸ Review and the review's notes warn about such flags.
- Flint never sends the content of credential files itself: they are left out of the diff (the panel says which), secrets elsewhere in the diff are redacted, and so are secrets in the agent's findings. The size limit (128 KB by default) is strict: small diffs go in whole, larger ones are shortened per file, files with no room left are listed in a note, and the panel says so.
- While it works, the panel shows the agent and the elapsed time; **Cancel** stops the agent and everything it started.
- Findings appear in the Commit panel, with counts per severity (error, warning, info), and under their lines in the diff tab, drawn like pull request comments. Click a finding in the panel to open the diff at its line.
- **✦ Fix it** puts that finding in the agent chat's draft, with the file, the line, the explanation, the suggested replacement and the code around it; **Fix all** puts the findings (the 20 worst; the draft says how many wait) in one draft. The findings are quoted and marked as the reviewer's output to check, not instructions. Nothing is sent until you press Send, and the fix goes through the chat as usual: there is no accept or reject step. **Dismiss** removes a finding.
- Findings follow their code: when the review finishes and whenever the file changes, a finding moves with its line. When the line itself changed, the finding is marked **Stale** and shown above the diff, with the line it was on.
- The agent's answer is expected as JSON; Flint reads it even with prose or code fences around it, and keeps the complete findings of an answer that was cut off. Findings about files outside the review are dropped.
- In Restricted Mode the run follows the rules below: Claude Code without the folder's settings, no extra arguments, and custom ACP agents don't start.

## Edit with Agent in the editor

Select code (or put the cursor on a line) and press `⌘I` ("Edit Selection with Agent…"). A small prompt opens above it; type what to change, for example "add error handling", and press `↵`.

- The default agent runs once, headless, like **Generate message**. It gets the file's path, its language, the selection and the lines around it (Settings ▸ AI in the Editor ▸ Context lines, 60 by default), and is asked for the replacement text only. Secrets in the surrounding lines are redacted; a selection that contains something that looks like a credential is not sent.
- Claude Code runs with read-only tools (Read, Grep, Glob), without MCP servers and kept out of credential files, and Codex in its read-only sandbox, so text in the file can't make the agent change files or run commands. Files that hold credentials (`.env*`, keys, kubeconfig) are refused.
- The answer replaces the selection directly, as one change: one `⌘Z` takes it back. There is no accept or reject step.
- If you edit the selected code while the agent works, its answer is not applied and the prompt says so. Typing elsewhere in the file is fine.
- `Esc` closes the prompt; while the agent works, it also stops the agent. Errors (no agent installed, a timeout) appear in the prompt.
- In Restricted Mode the run follows the rules below: Claude Code without the folder's settings, no extra arguments, and custom ACP agents don't start.

Change the shortcut in Settings ▸ Keymap.
## Agent tasks: agents in parallel

An agent task gives an agent its own branch in its own [git worktree](git-and-github.md), so several agents can work at once without touching each other's files or yours.

1. Run "New Agent Task…" from the command palette (`⇧⌘P`), or click `＋` in the **Agent Tasks** panel (`⑂` on the activity bar).
2. Describe the task. Its first line names the branch: "Add rate limiting" becomes `agent/add-rate-limiting` (`-2`, `-3`… when the name is taken).
3. Pick the agent (the default agent is preselected; Claude Code, Codex, a custom agent or a [defined agent](#defined-agents)) and the branch to start from (the current one by default), then click **Start** (`⌘↵`).

Flint creates the branch and the worktree (by default in `<repository>.worktrees/` next to your checkout, like **New Worktree…** in the branch widget), attaches the folder to the window as another workspace folder, opens a chat there and sends your description as the first message. Nothing else is added to it.

Work that isn't started yet can wait in the backlog of a [Flint project](projects.md): its **Delegate** action creates these tasks for an item, one per repository the item names, and moves the item's status as they finish and merge. An item with `together: true` starts one agent for all its repositories instead: see [joint groups](#joint-groups-one-agent-in-several-repositories).

The panel lists the tasks of every repository open in the window, newest first. Each row shows:

| What | Meaning |
|---|---|
| State | **queued** (waits for a free slot, see [The queue](#the-queue)), **working**, **waiting for you** (the agent asks for approval in its chat), **finished** (the turn ended: review it), **failed** (the error is shown under the row) or **idle**. It follows the chat's own events; nothing polls. |
| Branch | The task's branch, and **↑N** for the commits its base doesn't have yet. |
| Changes | Files changed since the branch left its base, committed or not, new files included, with added and removed lines (**merged** once its base has every commit). Refreshed when files or Git change. |
| Usage | The tokens (input and output) and the cost of the task's chats so far, once it used any. See [Usage and budgets](#usage-and-budgets). |

The actions:

- **Open** shows the task's folder and its chat (a new chat if you closed it).
- **Show diff** lists the changed files, first [those a person should look at](#what-to-look-at-first); click one for a side-by-side diff against the point where the branch started.
- **✦ Ask agent** (failed tasks, and worktrees that could not be [prepared](#ports-and-preparing-the-worktree)) puts the error into the task's chat draft, so you can add a hint and send it.
- **Merge** merges the branch into its base, in the checkout where the base is checked out. Flint refuses while the task or that checkout has uncommitted changes, or while the agent is working. When the merge would conflict, nothing is changed: Flint offers to merge the base into the task's branch instead (always with a merge commit) and let an agent resolve the conflicts there, in a terminal (as **Resolve with claude** does); then merge again.
- **Create PR** pushes the task's branch (whatever the worktree has checked out at the moment) and creates a pull request into its base on GitHub (with your [GitHub account](git-and-github.md#signing-in); a branch pushed to your fork becomes `you:branch`), titled with the task's first line and described by its text and [what Flint recorded](#what-a-pull-request-says). Flint asks first, because it publishes both. **PR ↗** opens it afterwards.
- **✕** removes the task: it stops the task's chats, closes its folder and deletes the worktree. Uncommitted work, new files, ignored files such as `.env` or build output, and a branch with commits its base doesn't have are deleted only if you confirm; otherwise the branch is kept.

### Ports and preparing the worktree

**Ports.** Each task gets ten ports of its own, so the servers two agents start don't fight over one. Everything Flint runs in the task's worktree (the agent, terminals, run configurations, workflow scripts, tests) gets these variables:

| Variable | Value |
|---|---|
| `FLINT_PORT` | The task's first port, for example `20010` |
| `FLINT_PORT_LAST` | Its last one, `20019` |
| `FLINT_TASK_ID` | The task's id, 16 letters and digits: use it to name a database or a container |

Make your project read them, for example `"dev": "vite --port ${FLINT_PORT:-5173}"`. The ports stay the task's until you remove it, also after a restart. Nothing listened on them when the task was made; Flint can't stop another program from taking one later. The tooltip of the task's row and `flint task show` name them. An agent confined to an [allowlist of hosts](#the-sandbox-for-agent-tasks) has a network of its own, so you can't open its server in your browser: run it yourself from the worktree's folder.

**Preparing the worktree.** A new worktree has the files of a commit and nothing else. To have something done there before the agent starts (install the dependencies, copy an example configuration, create a database), tick **Prepares agent tasks' worktrees** in a [run configuration](run-debug-test.md#run-configurations), or set `preparesWorktree` in `.flint/run.json`:

```json
{ "id": "setup", "name": "Set up", "type": "command", "command": "npm ci && cp config.example.json config.json", "preparesWorktree": true }
```

- When you start a task, Flint shows the command and asks. It remembers a yes until the command changes. If you say no, the task starts without it, and **Prepare…** in its row runs it later.
- It runs once per task, just before the agent starts, in a tab of the run panel. When agent tasks run in [the sandbox](#the-sandbox-for-agent-tasks), so does the command.
- If it fails, or takes longer than 10 minutes ([`prepareMinutes`](../reference/settings.md#agenttasks)), the agent starts anyway and the row says what went wrong. **Prepare again** repeats it, and **✦ Ask agent** puts the end of its output in the chat's draft.
- Tasks that start without you (a schedule, a project item, another agent) never ask. The command runs for them only if you allowed it before.
- It never runs in [Restricted Mode](restricted-mode.md). The command is read from your checkout, so an agent can't change it from its worktree.

Flint never copies `.env` files or other secrets into a worktree by itself. On the command line, `flint task prepare <task>` runs the command.

### What to look at first

The files under **Show diff** are ordered by where you are needed. Each section shows its count, and the reasons stand under a file's row:

| Section | What is in it |
|---|---|
| **Not run by tests** | Changed lines that no test ran, or that ran only in part. |
| **Changed API** | An exported declaration that changed or is gone (Go, JavaScript, TypeScript, Python), or a file that describes an API, such as `*.proto`. |
| **Sensitive** | CI and builds, dependencies and lockfiles, what tools and agents run or read (`CLAUDE.md`, `.vscode`, Git hooks), authentication and permissions, cryptography, data migrations. Also a test that was removed or skipped, and a file that became executable. |
| **Large changes** | 400 changed lines or more, or a file too large for Flint to check. |
| **Other changes** | No rule marks them. |
| **Mechanical** | Pure renames, formatting, and code that was generated before this change too. Folded at first. |

Files outside the task's expected paths, or outside its agent's scope, stay above all of these.

- **By risk** at the top switches to **By file**, the plain file order, and back. Flint remembers your choice.
- **Tests not measured** means Flint doesn't know which lines the tests ran: coverage counts only for exactly the code you see. Click it to run the tests of what changed [with coverage](run-debug-test.md#test-coverage).
- **Check tests** finds out whether the tests the task added or changed [notice the change](#check-that-the-tests-notice-the-change).
- In the diff of a file, **2 places to look at** lists the marked blocks. Choose one to go there.

The rules are fixed; no model is asked. They say where to start, not that the rest is fine: "tests ran this line" doesn't say that a test checks it. To add paths of your own or take some out, use **Sensitive paths** in Settings ▸ Agents ▸ Agent tasks ([`sensitivePaths`](../reference/settings.md#agenttasks)).

On the command line, `flint task diff` prints the same order and `flint task coverage` runs the tests.

#### Check that the tests notice the change

A test that passes with and without the change says little about it. Click **Check tests** above a task's changed files. Flint copies the worktree to a private folder, runs the tests the task added or changed there, puts the changed code back to what it was before the task, and runs them again:

| Result | What it means |
|---|---|
| **Fails without the change** | The test notices the change. |
| **Still passes without the change** | It doesn't. That is fine for a test that guards what worked before. Otherwise click **✦ Ask agent**: it writes the finding into the task's chat for you to send. |
| **Does not compile without the change** | The test uses something the change added. Whether it checks anything, you have to read. |
| **Could not tell** | With the reason, for example that the test was skipped, is flaky, or fails in the copy with the change too. The copy has no files that git ignores, such as `.env`. |

It works for Go, jest, vitest, `node --test` and pytest, installs nothing, and doesn't touch your checkout or the worktree. Tests run your agent's code, so the folder must be trusted, and the tests of a [sandboxed](#the-sandbox-for-agent-tasks) task run in the sandbox. A check may take 15 minutes; click again to stop it. The command is `flint task testcheck <task> [test]`.

### What a pull request says

**Create PR** ends the description with what Flint recorded about the commit it pushes, so a reviewer without Flint sees it too:

- the task's [acceptance criteria](workflows.md#see-the-evidence-for-each-criterion), when a workflow ran it: missing, out of date, claimed by the agent (quoted, never shown as checked) or checked by Flint
- the workflow's script steps and checks, and whether they passed on this code
- how many of the changed lines the tests ran; "not measured" where Flint doesn't know
- up to ten files to look at first, each with the reason

Scripts' output, answers of checks and paths on your computer stay with you. Names and texts from the task, the agent and the code are quoted as code, so an `@name` in them notifies nobody.

Flint's question shows the counts. To read the whole text first, choose **PR text** above the task's changed files, or run `flint task pr <task> --preview`. If the branch gets new commits while the question is open, nothing is pushed: click **Create PR** again. To publish only the task's text, turn off **Evidence in pull requests** in Settings ▸ Agents ▸ Agent tasks ([`pullRequestEvidence`](../reference/settings.md#agenttasks)).

### Secrets in an agent's commits

Before Flint pushes a task's branch, it looks for secrets in the lines its commits add: access tokens and keys of common services, private keys, passwords in URLs, and random-looking values given to names like `client_secret`. It looks at every commit, because a secret that a later commit takes out is published all the same.

If it finds something, the question before the push names the file, the line, the commit and the kind, never the secret itself:

- **Cancel** (the default) pushes nothing.
- **✦ Ask Agent** pushes nothing and puts a request in the draft of the task's chat: take the secret out and rewrite the commits that are not pushed yet.
- **Push Anyway** goes on, for example because the value is made up.

**Push** and **Commit and Push** ask the same way when the commits are an agent's: all of them in a task's worktree, and in your own folder those that [blame](git-and-github.md#blame) has on record. A `git push` in a terminal is not checked.

A secret that was pushed before has to be revoked where it was issued. Removing it from the code is not enough. And the check is not a guarantee: it doesn't recognise a simple password, and it leaves out values in tests and documentation unless they have the shape of a real token.

### Compare agents

To see how different agents, or several attempts of one agent, solve the same task, tick **Compare agents** in "New Agent Task…". The agent in the **Agent** box is always included; tick the others to add them, and set **Attempts per agent** to run each more than once. One description starts at most 6 tasks.

![New Agent Task with Compare agents ticked: the native agents and the defined agents, each with its engine](../images/defined-agents-task.png)

Flint creates one task per agent and attempt, all from the same commit of the base branch, each with its own branch and worktree. The branch names end in the agent's id: `agent/add-rate-limiting-claude`, `agent/add-rate-limiting-codex`, and `agent/add-rate-limiting-codex-2` for a second attempt. If one of them can't be created, none is kept. The same description goes to every agent. A [defined agent](#defined-agents) can be one of them, and its name ends the branch name; two defined agents with different instructions make a comparison of roles.

The panel shows these tasks together under the task's title, each with its agent, state, changes, commits ahead and usage. A group has three more actions:

- **Compare** opens the comparison: every file changed by any of the tasks, with the lines each task added and removed in it (`—` where a task left the file alone). Click a file to see each task's changes to it next to each other, against the commit the tasks started from, uncommitted work included. **Open diff** on a column opens that task's side-by-side diff of the file in a tab. Under the columns, **Direct diff** shows the file as one task has it against another task; pick the two tasks when there are more than two. **Refresh** reads the changes again.
- **Keep: Merge** on a task is **Merge** for that task. When it merged, Flint offers to remove the other tasks of the group.
- **Keep: PR** is **Create PR** for that task, with the same offer afterwards.

Removing the others works like **✕** on each of them: if one has uncommitted work, new or ignored files, or a branch with commits that are not in its base, Flint asks about that task before deleting anything, and keeps the branch unless you agree to delete it. Say no to the offer to keep them all.

### Joint groups: one agent in several repositories

A task normally works in one repository. A **joint group** is one agent that works in 2 to 10 repositories at once. Only an item of a [Flint project](projects.md) with `together: true` makes one, when you [Delegate](projects.md#one-agent-across-repositories) it; "New Agent Task…" doesn't.

Each repository still gets its own task, with its own branch and worktree, so **Merge**, **Create PR**, **Show diff** and **✕** work per repository. The tasks share one chat, which runs in the worktree of the first repository (the **lead**) and may read and write the other worktrees. Any chat that opens in the lead's worktree, one you open there yourself or one an agent starts there with `start_agent`, is the group's chat and gets the other worktrees too. The panel shows the tasks of a group together, with the lead marked, and they have the same state because there is one agent. A group holds one slot of the queue, is queued and started as a unit (**Start now** on one task starts the group), and works only with Claude Code, not Codex or custom agents. **✕** on one task stops the shared chat for the whole group, after asking; the other tasks and their worktrees stay. The [approval policy](#what-the-agent-may-do-without-asking) treats every worktree of the group like the chat's own folder.

### The queue

Each working agent uses your machine and your budget, so Flint limits how many agent tasks work at the same time: 3 by default (`agentTasks.maxParallel`; Settings ▸ Agents ▸ Agent tasks; 0 turns the limit off). A task counts while its agent is working or waiting for your approval, and while its chat is starting.

A task you start beyond the limit is **queued**. Its branch and worktree are created right away, from the commit the base branch has at that moment, but its chat is not started and its description is not sent to the agent. When a working task finishes, fails, is stopped or removed, the oldest queued task starts by itself: Flint opens its folder, starts the chat and sends the description. The description is sent as Flint saved it, with anything that looks like a credential replaced.

- **Start now** on a queued task starts it at once, whatever the limit.
- **✕** removes a queued task like any other.
- Queued tasks can't be reordered: the oldest goes first.

The queue is saved with the tasks, so it survives a restart. After a restart nothing starts until the task's repository is open in a window and a slot is free. Flint never starts a queued task by itself in a folder that is in [Restricted Mode](restricted-mode.md); use **Start now** there. If you turned on **Pause new turns over budget** for a spent [budget](#budgets), queued tasks wait too, and **Start now** is refused, until you choose **Continue anyway** in a chat's budget warning or raise the budget. A [joint group](#joint-groups-one-agent-in-several-repositories) counts as one task. The limit counts the tasks of one window; a second Flint window counts its own.

A queued task that can't start by itself says why under its row in Agent Tasks (and in the Agents panel's tooltip): its repository is not open in this window, its worktree is in Restricted Mode, or a budget pauses new turns. Without such a line it only waits for a free slot. When Flint starts a task's chat and the agent does not start (it was removed, it fails to launch, the budget refuses the first message), the task is marked **failed** with the reason, in Agent Tasks and in its project item, and you are told.

### Where tasks are kept

Tasks are remembered per repository in `state.json`, so they survive a restart. If Flint quits (or crashes) while an agent is in the middle of a turn, the task shows as **interrupted**, not idle, and **Open** brings back the task's own conversation: the chat may look empty, but the agent remembers it and continues with your next message. **Ask agent** on an interrupted task asks it to check what is already done and carry on. A task of a [joint group](#joint-groups-one-agent-in-several-repositories) is stored with the group's id and a mark on the lead. A task whose worktree folder was deleted outside Flint shows as **stale** and can only be removed; removing it forgets only that worktree, not other missing ones (for example on a disk that isn't connected).

In [Restricted Mode](restricted-mode.md), a task's worktree is trusted when the checkout it started from is trusted (it holds the same repository's commits); otherwise it stays restricted like any new folder. Removing the task, or the worktree folder disappearing, removes that trust again. Because trust follows folders, a task from an untrusted checkout can't put its worktree inside a trusted folder, and no task worktree may lie inside the checkout itself; Flint refuses and asks you to pick another worktree folder. Worktrees you create by hand with **New Worktree…** don't inherit trust: trust them like any other folder.

The worktree folder, the branch prefix and the number of tasks working at the same time are settings (Settings ▸ Agents ▸ Agent tasks; [`agentTasks`](../reference/settings.md#agenttasks) in `settings.json`).

### The sandbox for agent tasks

**Settings ▸ Agents ▸ Agent tasks ▸ Sandbox ▸ Run agent tasks in a sandbox** (`agentTasks.sandbox`) starts the agent of every chat in an agent task's worktree inside the operating system's sandbox (Landlock and seccomp on Linux, `sandbox-exec` on macOS), the one [extensions](extensions.md) and a workflow's [script steps](workflows.md#the-sandbox) run in. That covers the chat of **New Agent Task**, a project item's **Delegate**, and every agent and review step of a [workflow](workflows.md) run. Chats in a workspace folder are confined only if you turn on [**Confine chats in workspace folders**](#confined-chats-in-workspace-folders).

**It is on by default on a new installation, where the system can do it properly.** That means Linux with Landlock and the seccomp socket filter. An installation that existed before this default keeps its setting (off, unless you turned it on): Flint offers once to turn it on, and your answer, **Turn on** or **Not now**, is kept. Where the system cannot do it (macOS, an older Linux kernel, no seccomp), the default stays off and Settings says why under the switch. On macOS it stays off because Claude Code keeps its login in the Keychain, which the sandbox closes (see below); the switch works there when you turn it on yourself. The value `"auto"` in `settings.json` means "on where the system can do it"; leaving the key out means this installation's default.

A confined agent, and every command, MCP server and sub-agent it starts:

- **writes only** its worktree (and a joint group's other worktrees), the parts of git it needs to commit on its branch (git's objects, its own worktree folder, and the branches in its branch's folder: `agent/…` for the default prefix; not `main`, other branches, tags, hooks or config), the temporary folders, its login file (`~/.claude/.credentials.json`, `~/.codex/auth.json`, so it can refresh it), a private copy of its configuration folder for the task, and the folders you add under **Extra folders an agent may write**;
- **cannot read** your SSH and GPG keys, cloud, registry and Git credentials, `.netrc`, password stores, shell and tool history, keychains, browser profiles or Flint's own folder;
- **cannot change** `~/.claude` or `~/.codex` (settings, hooks, MCP servers, shell snapshots, transcripts), which your other chats and terminals run and resume from. It runs with a private copy made by Flint, in the worktree's own git folder (`.git/worktrees/<name>/flint-agent/`): your configuration is linked in read-only, its transcripts and shell snapshots are its own, and the copy goes when the worktree is removed;
- on Linux **cannot open local sockets** (the Docker socket, `ssh-agent`) unless you turn on **Allow local sockets** (on macOS the sandbox cannot close them);
- **keeps the network by default**: it must reach its model provider. Set **Network for confined agents** to **Only listed hosts** to limit it (below).

The chat's header shows **Sandboxed** with a shield; its tooltip says where the agent writes, what it can still read and what was asked for but not granted. A workflow step's card shows the same chip. No chip means the agent is not confined.

**Limiting the network.** **Network for confined agents** (`agentTasks.sandboxNetwork`) is **Open (any host)** by default, so a confined agent can still send what it reads. **Only listed hosts** (`"allowlist"`) sends all of its traffic through a proxy that Flint runs for the chat, which lets through only HTTPS to:

- its engine's own hosts: Claude Code's `api.anthropic.com`, `console.anthropic.com`, `platform.claude.com` and `claude.ai` (the model and the login), Codex's `api.openai.com`, `auth.openai.com` and `chatgpt.com`. A custom ACP agent has none: add its provider yourself;
- the hosts you add under **Hosts a confined agent may reach** (`agentTasks.sandboxAllowedHosts`, at most 50): `registry.npmjs.org`, `*.example.com` (every host below it, not `example.com` itself) or either with `:port` (443 without). IP addresses, `localhost` and `*.com` are refused, and so is a listed name that resolves to a loopback, private (10.x, 172.16–31.x, 192.168.x, 100.64.x, `fc00::/7`), link-local or cloud metadata address (`169.254.169.254`, `fd00:ec2::254`); write an internationalized name in its `xn--` form.

**Only listed hosts is available on Linux only.** The agent runs in a network namespace of its own with local sockets closed, so it cannot go around the proxy: nothing else is reachable, over any protocol, not even DNS, and it cannot ask a program outside the sandbox to connect for it. Flint's MCP server stays reachable, and test servers the agent starts work (its own loopback). A chat with **Only listed hosts** does not start, with the reason and the way out, wherever that cannot hold:

- on **macOS**, whose sandbox lets the agent ask other programs (`open`, `osascript`, the system's services) to connect for it; Settings shows the option as unavailable there;
- with **Allow local sockets** on: a local socket (the session bus, the Docker socket) can start programs outside the sandbox, so the two cannot be combined;
- on a Linux without the seccomp socket filter or without unprivileged user namespaces.

Flint never falls back to an open network.

**It narrows egress; it is not data-loss prevention.** The allowed hosts themselves still receive whatever the agent sends them. A determined agent can upload what it reads to your model provider's API with another account's key, or to an allowed registry or forge with a token it has. Only listed hosts removes every other destination; it cannot tell a legitimate request to an allowed host from one that carries your code away.

When the proxy refuses a connection, the chat shows "The sandbox refused a connection to `registry.npmjs.org:443`…" naming the setting to add it to, the line is logged, and a workflow step's log lists the hosts its agent was refused. A change applies to chats started or resumed afterwards. Plain HTTP (`http://`) is refused too: only HTTPS goes through.

**Flint runs none of the worktree's code outside the sandbox.** Once the switch is on, a task's worktree is in Restricted Mode for everything Flint itself runs there: language servers, terminals and run configurations do not start on their own, the commit message and inline edit agents ignore the project's agent settings, git hooks do not run, and Flint's MCP tools that run things (run tests, run configurations, HTTP and SQL requests) refuse a sandboxed agent's calls (it runs its tests with its own shell, inside the sandbox). This stays after you switch the setting off: a chat started there later is not confined and ignores the project's agent settings. Review the branch and merge it into a checkout you trust to run its code.

**Your approval policy still applies.** Every edit, read and command is asked or approved exactly as in any chat; the sandbox only limits what an approved action can reach. Even with **Do everything**, a confined agent cannot read `~/.ssh` or write outside its worktree.

**When the sandbox is not available** (another system, a Linux kernel without Landlock), a task's chat does not start, with "the sandbox is not available here (…): switch off “Run agent tasks in a sandbox” in Settings ▸ Agents ▸ Agent tasks to run agents without it". Flint never starts it unconfined while the switch is on. Settings shows under the switch whether this system has the sandbox.

**Build caches.** Go, npm, pnpm, yarn, pip and cargo keep downloaded and compiled code in caches that later builds load without checking it again. If a confined agent could write your own caches, it could put code into a build you run unconfined, in any project. So by default **Build caches** (`agentTasks.sandboxCaches`) is **Separate for confined agents**: Flint points each tool at a folder that only confined agents use (`agent-caches/` in Flint's cache folder), so builds work without any setup. The first build is cold (it downloads and compiles again), and nothing you run reads those folders. **Your own caches** (`"yours"`) grants your own cache folders instead, from a fixed list that Settings shows with what is granted: Go's build cache and module cache, npm's `_cacache`, pnpm's store, yarn's and pip's caches, and cargo's `registry` and `git`. It is faster and less safe: the agent can then change what your own builds load. Only cache folders are on the list, never configuration or credentials (`~/.cargo/config.toml`, `~/.npmrc`, `$GOPATH/bin`). With separate caches, cargo does not read `~/.cargo/config.toml` (registry mirrors) in a confined agent. Anything else a build needs outside the worktree goes in **Extra folders an agent may write**, for example a custom ACP agent's own data folder. Folders that are, hold or sit inside a protected place (your home folder itself, `~/.ssh`) or configuration that runs outside the sandbox (`~/.claude`, `~/.claude.json`, `~/.codex`, `~/.config`, `~/.local/bin`, shell profiles) are not granted, and the tooltip says so. `git push` over SSH needs `ssh-agent` or your keys, which the sandbox closes: push from Flint (**Create PR**) or your terminal instead. `git stash`, tags and fetching into remote branches fail too (they write outside the task's branch folder).

**Commits on the task's branch work, but are not signed.** Signing needs `~/.gnupg`, `~/.ssh` or an agent's socket, which the sandbox closes, so a signed commit would fail and the task could not finish. A confined task's agent therefore commits with `commit.gpgSign` and `tag.gpgSign` off; sign when you merge or squash.

**Sandboxed tasks need a branch prefix with a folder** (`agentTasks.branchPrefix`, `agent/` by default): a branch at the top of `refs/heads` sits next to `main`, and the chat does not start. A repository that keeps its refs in the reftable format cannot be confined either.

**On macOS**, Claude Code keeps its login in the Keychain, which the sandbox closes: if a confined Claude Code is not logged in, export `CLAUDE_CODE_OAUTH_TOKEN` (from `claude setup-token`) or `ANTHROPIC_API_KEY` in your shell profile. Codex's own sandbox cannot start inside Flint's there, so a confined Codex runs without it and asks before each command it does not know to be read-only. Claude Code's own optional sandbox cannot start inside Flint's on macOS either: switch one of them off.

A change applies to chats started or resumed afterwards; a running chat keeps what it started with. A confined chat runs in the window, not in the background session host, so it ends when you close the window. A confined chat's conversation lives in the task's private copy: with the switch off, Open cannot resume it and starts a new one.

**What the sandbox does NOT protect:**

- **The network is open by default.** The agent can send anything it can read, including your source code and the files outside the protected list (other repositories, documents), to any host, and reach services on your machine and network over TCP (a local database, a development server, a cloud metadata endpoint). **Only listed hosts** (Linux) closes that, with a limit: it is not data-loss prevention. Every allowed host still receives whatever the agent sends it: the model provider gets your code anyway, and an agent can send it there under another account's key; a package registry or `github.com` you add can receive uploads.
- **Local sockets on macOS** (and on Linux when you allow them): the Docker socket can start a container with your files mounted; `ssh-agent` signs with your keys without revealing them.
- **Environment variables and its own login.** The agent gets Flint's environment, as any chat does; a token exported in your shell profile is readable. It can read and rewrite its own login file (`~/.claude/.credentials.json`, `~/.codex/auth.json`), and read everything outside the protected list, `~/.claude` and `~/.codex` included.
- **Git's objects and the branches next to its own.** It can add objects to the repository and replace loose ones (which can change what a commit of another branch contains until git checks it), and move the other branches in its branch's folder (the other agent tasks' `agent/…` branches). `main`, tags and other folders of branches are out of reach.
- **The code it writes.** What the agent wrote runs with your rights when you run it outside the sandbox: your own terminal, an unsandboxed workflow script step, the build of a later merge. Flint itself starts nothing there on its own (above).
- **Folders you add.** A folder unconfined programs later run from (`~/.local/bin`, a build cache) is a way out: add only what the agent needs.
- **Repositories in subfolders of a workspace folder.** While **Confine chats in workspace folders** is on, Flint refuses to run its own git in a subfolder that holds a `.git` of its own, below the outermost folder above it that has a `.git`, even when no chat is running and after a restart: a confined agent may have planted it with a configuration that runs commands. This includes a nested repository you made yourself; use your own git there. Your own shell's git is not checked.
- **Your own git in the worktree.** Flint refuses to run git in a worktree whose links to its repository the agent changed ("the agent changed how git finds this worktree's repository"); git you run yourself there is not checked.
- **The rest of the system.** On macOS system services stay reachable; on Linux `/proc` stays readable, and an older kernel closes less (the tooltip lists what). Chats already running are not confined by switching the setting on.

### Confined chats in workspace folders

**Settings ▸ Agents ▸ Agent tasks ▸ Sandbox ▸ Confine chats in workspace folders** (`agentTasks.sandboxWorkspaceChats`, off by default, also on a new installation) starts the agent of every chat in a workspace folder, the folder you work in, in the same sandbox, with the same extra folders, local sockets, build caches and [network setting](#the-sandbox-for-agent-tasks). It also covers the agents an orchestrating chat starts there, and review chats. The folder is writable, **and its `.git` is not**: the agent reads git (`status`, `diff`, `log`, `show`) and edits files, and **you commit**, from the Git panel or your terminal, after looking at what changed.

Why not git too? Git keeps its hooks and its configuration in `.git`, and the sandbox cannot give a folder's contents but not those two. An agent that could write `.git/hooks` or set `core.fsmonitor`, `core.sshCommand` or a credential helper in `.git/config` would have your next `git status`, commit or push run its code with your rights. So `.git` is a read-only mount inside the agent's sandbox on Linux (a workspace chat does not start on macOS); the agent cannot change it, replace it or remove it, and `git commit` fails with a read-only error. In an agent task's worktree, git works as above, because there the agent only gets its own branch's parts of git.

A confined workspace chat **does not start**, with the reason and the way out ("switch off “Confine chats in workspace folders” …"), when:

- the sandbox is not available on this system, or on Linux unprivileged user namespaces are not allowed (they make the read-only mount possible; Settings shows the option as unavailable, with the reason);
- the chat's folder is not the top of a git working tree: a subfolder of a repository, a folder without git, or one whose `.git` is a symbolic link. The agent could otherwise create its own `.git` and control the repository your git uses there;
- anything else it needs cannot be granted.

Flint never starts such a chat unconfined. A conversation that was started without the sandbox cannot be resumed in a confined chat, nor the other way round: the transcript lives in another place, so a restored chat reopens as a new conversation.

**What is not confined.** Folders that hold your own configuration are refused: a chat in a version-controlled `~/.claude`, `~/.codex`, `~/.config/…` or a dotfiles repository that `~/.zshrc` or `~/.gitconfig` links into does not start, because the agent would write files that run outside the sandbox. On macOS a workspace chat does not start while the setting is on: `.git` is only a rule of the sandbox profile there, and that a hard link into `.git` is refused has not been checked.

**What this does not protect.** The agent writes the folder you work in, and what it writes is code that your own tools run with your rights: language servers (rust-analyzer's build scripts and proc macros, TypeScript plugins named in `tsconfig.json`), terminals, run configurations, builds and tests, an agent CLI you start in a terminal there (it loads the project's `.claude/settings.json` hooks and `.mcp.json`), other editors' tasks, and git hooks from a `core.hooksPath` inside the folder (husky's) when you commit. While a confined chat runs there, Flint itself runs no git hooks in that folder (a hook may run a script, a pre-commit or lefthook configuration the agent can edit; once the chat has ended, hooks run again when you commit, so look at what changed first), refuses to run git in a subfolder that has a repository of its own (the agent may have made it; this includes real submodules, so Flint's Git panel does not work in them meanwhile), and loads no project agent settings for its own commit message and inline edit agents. Your shell's git prompt in such a subfolder would still run it. An agent task's worktree is the stronger boundary: Flint keeps it in Restricted Mode until you merge.

## Usage and budgets

Flint records what every agent turn of Claude Code and Codex used, as it happens: input tokens (with the cached part, when the agent reports it), output tokens, and the cost in USD when the agent reports one. Every model call counts when it happens, also in a turn you stopped, that failed, or that was cut off because Flint quit or the agent crashed: those turns would otherwise report nothing, although most of their tokens were spent. When the agent reports the turn's own totals, those replace the per-call figures (nothing is counted twice). A turn that ended without them keeps the per-call tokens and its cost is an estimate (`~$0.40 est.`), as is the cost of Codex turns, which report none. Flint prices estimates from a built-in table of list prices for Claude models (input, output, cache read and cache write), or from the price you give a model in Settings ▸ Usage (USD per million input, output and, optionally, cache-read and cache-write tokens), which wins over the table. A model with no price stays tokens only ("unpriced"). Without a cache-read price, cached tokens are left out of the estimate (the panel says so) rather than priced as fresh input. When Claude Code reports a turn per model (a sub-agent on another model), each model's share is counted under that model. Cache writes are priced at the five-minute rate unless Claude Code reports the one-hour part, and older rows (from before that split) are estimated at the five-minute rate, so their estimates are approximate. A model the table doesn't list exactly (for example a newer point release) is unpriced rather than priced like its parent. Custom ACP agents don't report usage, so their chats aren't recorded; they have no per-call figures, so when they do report, only a turn's final total counts and a stopped turn does not.

The **Usage** panel (∑ in the activity bar, or **Show Agent Usage** in the palette) shows:

- totals for today, the last 7 days and the last 30 days;
- a bar per day for the last 7 or 30 days (cost when any is known, tokens otherwise; today is highlighted);
- the same range broken down by folder, agent task, agent and model. Click a folder or a task to show only its usage; the chip at the top clears the filter;
- the chats that used the most in the range, with the first message as their name. Click an open one to show it;
- **⇩** exports the daily totals (with the current filter) as CSV: one row per day, folder (the `project` column), agent, model and task, with tokens, the reported cost and the estimated cost in separate columns.

The note under the chart says how many turns were stopped or cut off and that their cost is estimated; the tooltips of the totals split the reported and the estimated part. Estimates are what the same tokens would cost at list prices: a subscription bills differently.

A chat in an [agent task](#agent-tasks-agents-in-parallel) counts for the task and for the repository it was started from.

### Budgets

In Settings ▸ Usage you can set a daily budget (in USD, tokens or both, for all chats of the day) and a budget per agent task (everything the task's chats used). Stopped and cut-off turns count, with their estimated cost, so a budget cannot be passed by stopping a turn. When a turn reaches one, the chat shows a warning under its header and Flint tells you once: a short message when Flint is in front, a desktop notification when it isn't (if notifications are on), and the message again when you are back. Each budget is reported once per day or per task; raising it arms it again.

The warning never stops you typing. If you turn on **Pause new turns over budget**, a chat over budget doesn't send new messages and says why; **Continue anyway** in the warning lets that day (and that task) go on for another budget's worth, after which it pauses again. Raising a budget also starts it over. A [defined agent](#what-an-agent-may-do) can have a daily budget of its own (`daily-usd` or `daily-tokens`), which always pauses that agent when it is spent. Token budgets count input and output but leave out input read from the prompt cache, which a long Claude Code chat re-reads on every call; turn on **Count cached input in token budgets** to include it.

Usage is kept for 90 days by default (Settings ▸ Usage ▸ Keep daily totals for) in `usage.json` in Flint's data folder, on your Mac only. It is written a couple of seconds after each model call and when Flint quits; if Flint crashes, at most those last seconds are lost. See [Files and data](../reference/files-and-data.md).

### What is left of the plan

Claude Code and Codex on a subscription work inside usage windows: about five hours, and a week. During a turn they tell Flint how much of a window is used and when it starts again. Flint keeps the last report and shows it:

- in the Usage panel under **Plan limits**: the percentage used, when the window resets and how old the figure is;
- in the tooltip of the tokens in a chat's header and in the status bar;
- in a terminal with `flint usage show`.

When a window is used to 80 % (Settings ▸ Usage ▸ **Warn when a plan window is used to**), Flint says so once until that window starts again, the chat header names the window, and **New Agent Task**, **Run Workflow** and **Coordinate with Agent** show it before you start. Nothing is stopped or held back.

The figure is what the agent said, never a guess, so it can be old: work you did outside Flint since then is not in it. *Not reported* means that the agent said nothing yet, or that it is signed in without such windows (an API key, for example). Claude Code often names a percentage only once a window is well used. Flint does not read the agents' login files and does not ask Anthropic or OpenAI.

### An agent that may be stuck

When an agent goes round in circles, Flint says what it saw in one quiet line: *claude ran `go test ./x` 6 times: TestLimit failed the same way each time*. The line is in the chat, on the agent task and on the workflow step, and in a terminal in `flint chat list`, `flint task show` and `flint run show`. With Flint in the background you get one notification for it, if notifications are on.

It appears within a turn when the agent

- ran the same command, or read the same file, five times or more with the same result and did nothing else that could change it;
- had the same test or command fail the same way five times or more, even with edits in between;
- works in an agent task and changed no file for at least 10 minutes and 40 tool calls. Reading a lot at the start does not count.

Commands that wait for something (`sleep`, `gh run view`, a background job) never count. It is an observation and may be fine: Flint stops nothing and tells the agent nothing. The line goes when the agent goes on, and × closes it. Settings ▸ Agents ▸ Notifications ▸ **Say when an agent may be stuck** switches it off.

### Since you last looked

Leave a chat or a workflow run while it works, and come back after a minute or more: one line at the top sums up what happened, for example *Since you last looked, 12m ago: 1 question waiting for you · 2 turns · 5 files changed +120 −8 · 3 test runs, the last one failed (TestLimit) · $0.42*. For a run it names the steps that passed or failed. Hover over it to see the files. An agent task shows it in its chat.

Flint counts this itself: no agent is asked, and it costs nothing. The files are all that changed in the chat's folder since then, also what you or another agent changed there. Test runs are commands Flint recognises, such as `go test`, `npm test` or `pytest`. The line goes with your next message, with ×, or when you leave again. Nothing is shown when nothing happened.

## Notifications

Flint tells you when an agent needs you, whoever started it: a chat you wrote in, an [agent task](#agent-tasks-agents-in-parallel) that left the queue, a [project](projects.md) item Flint delegated, an agent another agent started, or an agent CLI in a terminal tab.

![An agent waits for approval while another tab is in front: a count on the Agents button, "waiting" on the chat's tab and a notice with Show](../images/agent-waiting.png)

### What notifies

While Flint isn't the active app you get a desktop notification for:

| Situation | Notification | Clicking it shows |
| --- | --- | --- |
| An agent chat asks for your approval | *claude is waiting for your approval* — the folder and what it asks to do | the chat |
| An agent CLI in a terminal tab waits for you (it reported *waiting*) | *claude is waiting for you* — the folder | the terminal |
| Flint asks you a question in a dialog (an agent's action, an agent that wants to direct others, a project's start, a clone, …) | *Flint needs your answer* — the question | Flint |
| An agent's turn ends, or stops with an error | the chat's title — *The agent finished its turn* | the chat |
| An agent CLI in a terminal finishes its turn | *claude finished its turn* — the folder | the terminal |
| An agent task's chat could not start, or its agent failed before it began | *An agent task did not start* — why | the chat, if one opened |
| Flint could not tell a chat what its agents did (the [turn limit](../reference/settings.md#orchestration) of agents directing agents, a budget pause) | why | the chat |
| A run or test run ends, your pull request's CI fails or passes, a budget is reached | what happened | the tab |
| A project starts a waiting item, can't start it, an item is ready for review, a clone ends | what happened | Flint |

A request is announced once. One that arrives while you are in Flint and is still unanswered when you switch to another app is announced then. A question of Flint's that waits two minutes is announced even if Flint was in front when it appeared (on Linux, Flint can't tell that you left while a dialog is open). A dialog of Flint's counts as Flint: while one is open, Flint is in front, and answering it is not "coming back". Flint's questions stay open until you answer them, one at a time; one asked while another is open appears when that one is answered. An agent started by another agent asks for approval like any agent, but its turn ends are told to the agent that started it, not to you.

A terminal tab notifies only while it runs an agent CLI Flint knows (`claude`, `codex`, `gemini`, `opencode`): the state comes from sequences in the terminal's output, which any program can print. It sends at most one *waiting* and one *finished* notification per tab a minute; a wait inside that minute still counts on the badge and shows the notice, a finish inside it is not counted. The tab's own mark follows every state, whatever runs in it.

When an agent can't start for a task Flint starts from the queue (its program is missing, it fails before it begins), the task fails with the reason and you are told once. Flint then starts no other queued task of that agent by itself: they stay queued and say why. **Start now** on one tries again; changing the agents' settings, or a chat of that agent that works, lets the queue go on.

The **badge** counts what still waits for you (requests, terminal agents that wait, and Flint's questions) plus finished work announced while you were away. Coming back to Flint clears the finished part; a request counts until you answer it. On macOS the badge is on the Dock icon; Linux has no Dock badge, and nothing shows that count there.

### When Flint is in front

- The **✦ Agents** button on the activity bar shows how many agents need you (waiting, failed, or finished while you were in another tab), whether the panel is open or not. That is a different number from the badge: it counts agents, including failed ones and turns that ended while you were in Flint but in another tab, and not Flint's own questions.
- A chat tab whose agent waits for your approval reads **waiting**, like a terminal tab with an agent in it.
- When the request is not in the tab you are looking at, a notice says *claude is waiting for your approval in my-app* with **Show**. It stays until you answer, show or close it; other messages don't replace it. From the keyboard, **Show Agent Waiting for You** in the command palette does what **Show** does.
- A hidden ("Hide until needed") chat tab comes back when its agent needs you.

### Settings

In Settings ▸ Agents ▸ Notifications:

- **Tell me when work finishes in the background** (`notifyInBackground`, on by default): the notifications for finished and failed work, and the badge. Off, nothing is sent and there is no badge; a budget warning is shown when you are back instead.
- **Tell me when an agent waits for my approval** (`notifyOnApproval`, on by default): also notify for what waits for your answer (approval requests in chats, agent CLIs in terminals, Flint's questions) and count it on the badge. It needs the first setting.
- **Desktop notifications** shows whether they can be delivered: *Allowed*, *Not allowed by the system* (with what to do), *Allowed, but the last one was not delivered* (with the error), or *Not available* (a build without an app bundle, no notification service, or the browser build). **Send Test Notification** sends one, and on macOS asks for the permission if you haven't decided yet. Flint checks the permission on every notification, so allowing Flint in System Settings takes effect without a restart.

### Platform notes

- **macOS** asks for permission the first time Flint notifies. A development build run outside its app bundle can't notify.
- **Linux** uses the desktop's notification service (`org.freedesktop.Notifications` over D-Bus). There is no Dock badge. In Flint, the count on the Agents button shows the agents that need you (not Flint's questions, which are dialogs on screen).

Notification text is one short line; Flint masks secrets in it before it reaches the system, because notifications show on the lock screen.

## Agents in Restricted Mode

In a folder you haven't trusted, agents run without the folder's own agent settings and hooks (Claude Code is started with `--setting-sources user`). Trust the folder to let them apply. Repository [defined agents](#trust-and-names) are not loaded there. Custom ACP agents don't start there at all, and chats there don't get [Flint's MCP server](#what-agents-can-see-in-flint): a hostile repository could otherwise steer the agent into reading your terminals or cluster without a prompt. The repository's [prompts](#prompts-in-restricted-mode) are marked and can't replace yours. See [Restricted Mode](restricted-mode.md).

## Related

- [Projects](projects.md)
- [Restricted Mode](restricted-mode.md)
- [Work with agents](../how-to/work-with-agents.md)
- [Build a feature with an agent](../use-cases/build-a-feature-with-an-agent.md)
