# Settings file

Flint stores your preferences in `settings.json`. The [Settings tab](../guides/settings.md) (`⌘,`) edits this file for you, so you rarely need to open it. This page documents every key for when you want to read, copy or edit it by hand.

## Location

```text
~/Library/Application Support/flint/settings.json
```

The file is readable only by your user. It never contains secrets: database passwords and the completion endpoint's API key live in the macOS Keychain, and other credentials stay with the tools that own them.

> **Note:** Flint watches `settings.json`. An edit made by hand, in Flint's own editor or any other, takes effect right away, like a change in the Settings tab; an edit with an error is not applied, and Settings says which key is wrong and why (see [Editing settings.json directly](../guides/settings.md#editing-settingsjson-directly)). Agent settings apply to agent sessions started afterwards, `sessions.background` at the next start and `watchExclude` to folders opened afterwards.

## How the file is read

- Missing keys get their default value.
- Unknown keys are ignored. This includes `docker`, `refresh` and `mcpServer.tools.kubernetes` from versions with built-in Docker, Kubernetes and AWS panels: those panels are [extensions](../guides/extensions.md) now, with their settings under `extensions.flint.docker`, `extensions.flint.kubernetes` and `extensions.flint.aws`. The old keys are dropped the next time Flint saves the file.
- At startup, a value of the wrong type or out of range is replaced with its default. Invalid extra arguments of an agent or language server are dropped as a whole. A hand-edited file never stops Flint from starting, but Settings shows its first error until you fix it.
- While Flint runs, an edit is checked strictly: malformed JSON, a value of the wrong type or out of range keeps the settings Flint has, and the error names the line and column or the key.
- When Flint saves the file, it checks every value strictly and writes the whole document. It doesn't save over a file that was changed outside Flint since Settings last read it, or that has an error.

## Example

```json
{
  "version": 1,
  "theme": "system",
  "editor": {
    "fontFamily": "'JetBrains Mono', 'SF Mono', Menlo, Consolas, monospace",
    "fontSize": 14,
    "lineHeight": 1.55,
    "vimMode": false,
    "formatOnSave": false,
    "organizeImportsOnSave": false,
    "inlayHints": false,
    "semanticHighlighting": true,
    "codeLens": true,
    "breadcrumbs": true,
    "stickyHeaders": true
  },
  "terminal": {
    "fontFamily": "\"JetBrains Mono\", \"SF Mono\", Menlo, monospace",
    "fontSize": 13,
    "lineHeight": 1.2
  },
  "defaultAgent": "claude",
  "autoSave": true,
  "notifyInBackground": true,
  "notifyOnApproval": true,
  "noticeStuck": true,
  "checkForUpdates": true,
  "keymap": {
    "terminal.new": "Mod+Alt+T",
    "git.push": ""
  },
  "todoExclude": ["docs/legacy", "*.min.js"],
  "agents": {
    "claude": {
      "path": "/opt/homebrew/bin/claude",
      "model": "opus",
      "args": ["--add-dir", "/Users/me/notes"],
      "tiers": { "strong": "claude-opus-4-1", "fast": "" }
    },
    "codex": { "path": "", "model": "", "args": ["-c", "model_reasoning_effort=high"], "tiers": { "strong": "gpt-5-codex" } }
  },
  "customAgents": [
    { "id": "gemini", "name": "Gemini CLI", "command": "gemini", "args": ["--acp"] }
  ],
  "languageServers": {
    "python": { "disabled": false, "command": "pylsp", "args": [] },
    "rust": { "disabled": true, "command": "", "args": [] }
  },
  "mcpServer": {
    "enabled": true,
    "tools": { "diagnostics": true, "editor": true, "terminals": true, "tests": true },
    "actions": { "tests": true, "run": false, "http": false, "sql": false, "projects": false },
    "terminalLines": 200,
    "testWaitSeconds": 120
  },
  "completions": {
    "enabled": true,
    "provider": "ollama",
    "endpoint": "http://localhost:11434",
    "model": "qwen2.5-coder:1.5b-base",
    "debounceMs": 300,
    "maxTokens": 64,
    "contextLines": 100
  },
  "predictions": { "enabled": true, "provider": "ollama", "endpoint": "http://localhost:11434", "model": "zeta2", "debounceMs": 300 },
  "inlineEdit": { "contextLines": 60 },
  "agentTasks": { "worktreeDir": "~/worktrees", "branchPrefix": "agent/", "maxParallel": 3, "sandbox": "auto", "sandboxCaches": "separate", "sandboxWorkspaceChats": "off", "sandboxWritable": ["~/data/agent-output"], "sandboxLocalSockets": false, "sandboxNetwork": "open", "sandboxAllowedHosts": [], "sensitivePaths": ["src/billing"], "pullRequestEvidence": true, "prepareMinutes": 10 },
  "windows": { "allowUnconfined": { "agents": false, "scriptSteps": false, "extensions": false } },
  "orchestration": { "enabled": false, "maxChildren": 4, "maxDepth": 2, "maxWaitSeconds": 600, "notifyParent": true, "outputLines": 200, "maxAutoTurns": 40 },
  "usage": {
    "retentionDays": 90,
    "dailyBudgetUsd": 20,
    "taskBudgetTokens": 5000000,
    "pauseOverBudget": false,
    "prices": { "gpt-5-codex": { "in": 1.25, "out": 10, "cacheRead": 0.125 } }
  },
  "agentReview": { "scope": "selected", "maxDiffKB": 128, "agent": "", "timeoutSeconds": 300 },
  "ci": { "pollSeconds": 60, "logTailLines": 80, "logErrorLines": 40, "repairAttempts": 3, "notify": true },
  "prReview": { "maxThreads": 20, "contextLines": 8 },
  "github": { "host": "github.com", "clientId": "", "scopes": ["repo", "read:org", "workflow"], "maxRetryWaitSeconds": 60 },
  "sessions": { "background": false, "replayKiB": 1024 },
  "machines": [
    { "id": "dev-box", "name": "Dev box", "target": "me@dev.example.com", "port": 22, "command": "flint" }
  ]
}
```

## Keys

| Key | Type | Default | Meaning |
|---|---|---|---|
| `version` | number | `1` | Schema version. Written by Flint; you don't need to change it. |
| `theme` | string | `"dark"` | `"dark"`, `"light"`, `"system"` (follows the macOS appearance) or `"custom"` (uses `customTheme`). |
| `editor` | object | see below | Font for all editors (files, diffs and scratchpads), `vimMode`: Vim key bindings in every editor (default `false`), and `formatOnSave` / `organizeImportsOnSave` (default `false`). |
| `terminal` | object | see below | Font for terminals and run consoles, and the shell new terminals start (see [terminal shell](#terminal-shell)). |
| `customTheme` | object | see below | The palette of the `"custom"` theme, usually imported from VS Code. See [customTheme](#customtheme). |
| `defaultAgent` | string | `""` | Agent for new chats, commit messages and conflict resolution: `"claude"`, `"codex"`, the `id` of a custom agent or the name of a [defined agent](../guides/ai-agents.md#defined-agents). Empty means the first installed agent. A name that isn't available (no such file, an untrusted folder, a program that isn't installed) falls back to the first installed agent. Conflict resolution always uses Claude Code or Codex: for a defined agent, the one it runs on. |
| `autoSave` | boolean | `false` | Save modified files when the Flint window loses focus. |
| `notifyInBackground` | boolean | `true` | Show a desktop notification, and count it on the badge (the Dock icon on macOS; Linux has none), when work finishes or fails while Flint is in the background: an agent's turn (not one of an agent another agent started: its parent is told), an agent CLI Flint knows in a terminal, a run or test run, CI (with `ci.notify`), a budget, an agent task that did not start, a project's automatic start, review or clone. Off: no notifications and no badge at all; a budget warning is shown when you are back. See [Notifications](../guides/ai-agents.md#notifications). |
| `notifyOnApproval` | boolean | `true` | Also notify for what waits for your answer, and count it on the badge until it is answered: an agent chat's approval request (any chat, whoever started its turn), an agent CLI Flint knows (`claude`, `codex`, `gemini`, `opencode`) that waits in a terminal, a question Flint asks in a dialog (it stays open until you answer). Announced at once in the background, or when Flint goes to the background while it still waits. Also needs `notifyInBackground`. |
| `noticeStuck` | boolean | `true` | Say in the chat, on the agent task and on the workflow step when [an agent may be stuck](../guides/ai-agents.md#an-agent-that-may-be-stuck): the same command with the same result again and again, or no file changed for long. With Flint in the background, one notification for each (needs `notifyInBackground`). Nothing is stopped. Applies from the next turn. |
| `keymap` | object | `{}` | Shortcut overrides: command id → shortcut. See [keymap](#keymap). |
| `agents` | object | `{}` | Agent CLIs by name (`"claude"`, `"codex"`). See [agents](#agents). |
| `customAgents` | array | `[]` | Other agents, spoken to over the Agent Client Protocol. See [customAgents](#customagents). |
| `languageServers` | object | `{}` | Language servers by language (`"go"`, `"typescript"`, `"python"`, `"rust"`). Other languages come from [extensions](../guides/extensions.md). See [languageServers](#languageservers). |
| `customLanguageServers` | array | `[]` | Language servers you add for languages no extension covers, or to replace an extension's. See [customLanguageServers](#customlanguageservers). |
| `mcpServer` | object | see below | What Flint's own MCP server tells the agents Flint starts. See [mcpServer](#mcpserver). |
| `completions` | object | see below | Inline suggestions from a code model (off by default). See [completions](#completions). |
| `predictions` | object | see below | Next-edit predictions from a code model (off by default). See [predictions](#predictions). |
| `inlineEdit` | object | see below | Edit with Agent (`⌘I`). See [inlineEdit](#inlineedit). |
| `agentTasks` | object | see below | Where agent task worktrees go, how their branches are named and how many tasks work at the same time. See [agentTasks](#agenttasks). |
| `windows` | object | see below | Windows only: whether agents, workflow script steps and extension programs may run without a sandbox. See [windows](#windows). |
| `orchestration` | object | see below | Agents that start and direct other agents (off by default). See [orchestration](#orchestration). |
| `usage` | object | see below | How long agent usage is kept, budgets, and prices for estimates. See [usage](#usage). |
| `prompts` | object | see below | The prompt library of the agent chat (`/`). See [prompts](#prompts). |
| `agentReview` | object | see below | Review Changes with Agent. See [agentReview](#agentreview). |
| `ci` | object | see below | Following your pull requests' CI: poll interval, Fix with agent's log excerpt, notifications. See [ci](#ci). |
| `prReview` | object | see below | Handing a pull request's review comments to the agent: threads per draft, code lines around a comment. See [prReview](#prreview). |
| `github` | object | see below | The GitHub host, the OAuth App Sign in with GitHub uses, scopes and the retry wait. See [github](#github). |
| `sessions` | object | see below | Background terminals: shells that keep running when Flint closes (off by default). See [sessions](#sessions). |
| `debug` | object | see below | The programs that debug Python and Node: interpreter, js-debug, node. See [debug](#debug). |
| `machines` | array | `[]` | Remote machines for terminals over SSH. See [machines](#machines). |
<!-- include-rows _settings/*.md -->

### Font objects

`editor` and `terminal` have the same three keys:

| Key | Type | Range | Editor default | Terminal default |
|---|---|---|---|---|
| `fontFamily` | string | up to 200 characters | `'JetBrains Mono', 'SF Mono', Menlo, Consolas, monospace` | `"JetBrains Mono", "SF Mono", Menlo, monospace` |
| `fontSize` | integer (px) | 8–32 | `13` | `13` |
| `lineHeight` | number (multiple of the font size) | 1.0–2.5 | `1.55` | `1.2` |

`fontFamily` is a CSS font list; the first installed font is used. It may not contain `;`, `{`, `}`, `<`, `>` or `\`.

`editor` also has `vimMode` (boolean, default `false`): Vim key bindings in every editor. See [Use Vim key bindings](../how-to/customize-flint.md#use-vim-key-bindings).

`editor.formatOnSave` and `editor.organizeImportsOnSave` (booleans, default `false`) make the file's language server format it, or put its imports in order, before every save. Files whose server has no formatter are saved as they are, and a save never waits more than 3 seconds for the server. See [Language servers](../guides/editor-and-navigation.md#language-servers).

`editor.breadcrumbs` (the type and function the cursor is in, in a line above the file) and `editor.stickyHeaders` (the first lines of the function and types you scroll through stay at the top) are booleans, default `true`. See [Find your way in a file](../guides/editor-and-navigation.md#find-your-way-in-a-file).

What the file's language server draws in the text (booleans; see [Language servers](../guides/editor-and-navigation.md#language-servers)):

| Key | Default | Meaning |
|---|---|---|
| `editor.inlayHints` | `false` | Hints inside the lines: parameter names at arguments, the types of variables that don't state one. |
| `editor.semanticHighlighting` | `true` | The server refines the syntax colors, so a type, a function or a package is colored as one wherever it is used. |
| `editor.codeLens` | `true` | What the server offers for a line, shown after it, for example `run go generate`. |

### terminal shell

`terminal.shell` and `terminal.shellArgs` choose the program new terminals start. Edited in **Settings ▸ Terminal**; they apply to terminals opened from then on, also in the background host.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `shell` | string | `""` | An absolute path (`/usr/bin/fish`, `C:\Program Files\Git\bin\bash.exe`) or a program name looked up on `PATH` (`pwsh`), at most 1,024 bytes. Empty: your login shell (`$SHELL -l`) on macOS and Linux; on Windows PowerShell 7 (`pwsh.exe`), else Windows PowerShell, else `cmd.exe`. |
| `shellArgs` | array of strings | `[]` | Its arguments: at most 16 words of 256 bytes, single-line. Empty: the usual ones for that shell (`-l` for `bash`, `zsh`, `fish` and other POSIX shells, `-NoLogo` for PowerShell, none for `cmd.exe`). Needs `shell`. |

A value that is not valid is reported like any settings problem and the default is used. A program that is not there is an error in the terminal's tab. The setting does not apply to run configurations or tests: on Windows they run with `cmd.exe /d /s /c`, as `npm` runs scripts there, and on macOS and Linux with `$SHELL -c`.

### customTheme

The palette used when `theme` is `"custom"`. [Import from VS Code](../how-to/customize-flint.md#import-your-settings-from-vs-code) and [a theme from an extension](../how-to/customize-flint.md#use-a-theme-from-an-extension) write it; you can also edit it by hand.

```json
"customTheme": {
  "name": "One Dark Pro",
  "base": "dark",
  "colors": { "--bg-editor": "#282c34", "--fg": "#abb2bf", "--syn-keyword": "#c678dd" },
  "terminal": { "red": "#e06c75", "brightBlue": "#61afef" }
}
```

| Key | Type | Meaning |
|---|---|---|
| `name` | string | Shown in Settings ▸ Appearance; up to 100 characters. |
| `base` | string | `"dark"` or `"light"`: the palette the colors are laid over. It also sets the window appearance and the terminal colors that `terminal` leaves out. |
| `colors` | object | CSS variable → hex color (`#rgb`, `#rgba`, `#rrggbb` or `#rrggbbaa`). Variables not listed keep the base palette's color. |
| `terminal` | object | Optional. Terminal color → hex color: `background`, `foreground`, `cursor`, `cursorAccent`, `selectionBackground`, the ANSI colors `black`, `red`, `green`, `yellow`, `blue`, `magenta`, `cyan`, `white` and their `bright…` forms (`brightBlack` … `brightWhite`). Without it, terminals take the background, text, accent and selection from `colors` and the ANSI colors from `base`. |
| `source` | string | Optional. The id of the extension theme it was taken from (`"acme.nord.dark"`), so Settings ▸ Appearance can show which one is in use. |

Accepted variables: `--bg`, `--bg-sidebar`, `--bg-editor`, `--bg-raised`, `--bg-hover`, `--bg-active`, `--border`, `--fg`, `--fg-muted`, `--fg-faint`, `--fg-name`, `--accent`, `--accent-dim`, `--accent-fg`, `--danger`, `--warn`, `--info`, `--ok`, `--selection`, `--selection-match`, `--search-match`, `--active-line`, `--git-added`, `--git-modified`, `--git-deleted`, `--diff-ins-bg`, `--diff-del-bg`, and the syntax colors `--syn-keyword`, `--syn-string`, `--syn-number`, `--syn-comment`, `--syn-function`, `--syn-type`, `--syn-property`, `--syn-definition` and `--syn-punct`. Other names and other color formats, in `colors` and in `terminal`, are dropped when the file is read and refused when it is saved.

### keymap

Each entry maps a command id to a shortcut:

- The shortcut is written as modifiers joined with `+`, followed by one key, for example `"Mod+Shift+P"`, `"Alt+F7"` or `"Ctrl+R"`. `Mod` is `⌘`. Accepted modifier names are `Mod`, `Cmd`, `Meta`, `Ctrl`, `Control`, `Alt`, `Option` and `Shift`.
- An empty string removes the command's shortcut.
- Commands that aren't listed keep their default shortcuts.

The easiest way to find a command id is Settings ▸ Keymap: hover a command's name to see its id. Some common ids:

| Command | Id |
|---|---|
| Command palette | `app.commandPalette` |
| Go to File | `nav.goToFile` |
| Find in Files | `nav.findInFiles` |
| Commit | `git.commit` |
| Push | `git.push` |
| Toggle Terminal | `terminal.toggle` |
| New Terminal | `terminal.new` |
| Send Selection to Agent | `agent.sendSelection` |
| Edit Selection with Agent | `agent.inlineEdit` |
| Run | `run.selected` |
| Debug | `debug.selected` |

### agents

Each entry configures one agent CLI. A missing entry or key uses the default.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `path` | string | `""` | The executable. Empty looks up `claude` or `codex` on your login shell's `PATH`. Otherwise a command name (looked up on the `PATH`) or an absolute path; a path relative to the folder is refused. |
| `model` | string | `""` | The model, passed as `--model` (Claude Code, Codex commit messages) or as the chat thread's model (Codex). Empty uses the CLI's default. Letters, digits and `. _ : / @ [ ] -`, up to 128 characters, not starting with `-`. |
| `args` | array of strings | `[]` | Extra command-line arguments for chats, commit messages and conflict resolution. |
| `tiers` | object | see below | The model each [model tier](../guides/ai-agents.md#model-tiers) means on this agent CLI, for defined agents whose `model` is `fast`, `balanced` or `strong`: `{ "fast": "…", "balanced": "…", "strong": "…" }`. A missing tier uses the default: `haiku`, `sonnet` and `opus` for Claude Code, none for Codex. `""` means none, not even the default. A tier without a model runs on `model` above. Each value follows the rules of `model`. |

Extra arguments are placed before Flint's own flags, so where a CLI lets a repeated flag override an earlier one, Flint's flag wins. They also may not:

- name a flag Flint sets (your own `--mcp-config` for Claude Code and `-c mcp_servers.<name>…` for Codex are fine: Flint adds its server next to yours). For Claude Code: `-p`/`--print`, `--input-format`, `--output-format`, `--include-partial-messages`, `--replay-user-messages`, `--permission-prompt-tool`, `--permission-mode`, `--dangerously-skip-permissions`, `--allow-dangerously-skip-permissions`, `--session-id`, `-r`/`--resume`, `-c`/`--continue`, `--fork-session`, `--setting-sources`, `--settings`, `--allowedTools`/`--allowed-tools`, `--disallowedTools`/`--disallowed-tools`, `--tools` and `--model` (use `model`). Commit messages and inline edits from Claude Code always run with only the `Read`, `Grep` and `Glob` tools and without MCP servers (`--tools Read,Grep,Glob --strict-mcp-config`). For Codex: `-m`/`--model`, `-a`/`--ask-for-approval`, `-s`/`--sandbox`, `--full-auto`, `--dangerously-bypass-approvals-and-sandbox`, `--yolo`, `-C`/`--cd`, `--listen`, `-p`/`--profile`, and `-c` overrides of `approval_policy`, `sandbox*`, `projects*`, `profile*`, `dangerously*`, `mcp_servers.flint*` or the whole `mcp_servers` table (quoted keys such as `mcp_servers."flint"` count too). Commit messages from Codex always run with `--sandbox read-only`. Short flags are checked in any combination (`-dp` counts as `-p`);
- be `--`, empty, or contain a newline or another control character;
- be more than 32 arguments or longer than 512 characters each.

In [Restricted Mode](../guides/restricted-mode.md) the extra arguments are left out, because a flag such as `--mcp-config` or `--add-dir` with a relative path would load the folder's files.

In `tiers`, other keys than `fast`, `balanced` and `strong` are refused, and so is a value that isn't a valid model. When the file is loaded, such a tier is dropped and uses its default again. To clear one of Claude Code's defaults, set the tier to `""` here: Settings ▸ Agents can set a tier's model or return it to the default (an empty field), but not clear it.

### customAgents

Each entry is an agent Flint starts and talks to over the [Agent Client Protocol](https://agentclientprotocol.com). See [Other agents (ACP)](../guides/ai-agents.md#other-agents-acp).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `id` | string | required | Names the agent in menus and in `defaultAgent`. Lowercase letters, digits and dashes, starting with a letter, up to 32 characters; not `claude` or `codex`; unique. |
| `name` | string | `""` | Shown in Settings. Empty shows the id. Up to 64 characters, no control characters or surrounding spaces. |
| `command` | string | required | The executable: a command name looked up on your login shell's `PATH`, or an absolute path. A path relative to the folder, or one starting with `-`, is refused. |
| `args` | array of strings | `[]` | Arguments that start the CLI in its ACP mode, for example `["--acp"]` for `gemini` or `["acp"]` for `opencode`. At most 32, each non-empty, single-line and up to 512 characters. |

At most 16 custom agents. When the file is loaded, an invalid entry is dropped as a whole (half an entry could start the wrong command), as is a second entry with the same id; a `defaultAgent` that pointed at a dropped entry falls back to the first installed agent.

There is no key for environment variables: `settings.json` is plain text, so it must not hold API keys. Log in with the agent's own command instead. Custom agents start only in trusted folders.

### languageServers

Each entry configures the server of one language. A missing entry or key uses the default.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `disabled` | boolean | `false` | Keep the language's server off. |
| `command` | string | `""` | The server. Empty tries the known servers in order: `gopls`; `vtsls`, then `typescript-language-server`; `basedpyright-langserver`, `pyright-langserver`, then `pylsp`; `rust-analyzer`. A known server's name, or an absolute path whose file name is a known server, gets that server's own arguments (`--stdio`). Any other command is started as is and, because Flint can't know what it runs, only in trusted folders. A path relative to the folder is refused. |
| `args` | array of strings | `[]` | Extra arguments, added after the server's own. Ignored in Restricted Mode. Same limits as agent arguments; `--tsserver-path` is refused, because typescript-language-server always uses its own TypeScript. |

A change made in the Settings tab restarts that language's servers. Servers that run the folder's code (rust-analyzer, the Python servers) still start only in trusted folders, whatever this setting says.

### customLanguageServers

A list of at most 16 language servers for languages Flint has no server for: any language that isn't Go, TypeScript/JavaScript, Python or Rust and has no [extension](../guides/extensions.md) you want to use, or an extension's language with a server of your own. Flint's own languages (the keys of `languageServers`) are changed there; an entry that names one of their ids or file types is ignored for it, and Settings says so.

```json
"customLanguageServers": [
  { "language": "elixir", "label": "Elixir", "extensions": [".ex", ".exs"], "filenames": ["mix.lock"], "command": "elixir-ls", "args": [] }
]
```

| Key | Type | Default | Meaning |
|---|---|---|---|
| `language` | string | required | The id: lowercase letters, digits and dashes, starting with a letter, at most 32. Unique in the list. |
| `label` | string | `""` | The name in messages, at most 64 characters. Empty uses the id with a capital. |
| `languageId` | string | `""` | The LSP languageId sent to the server. Empty uses `language`. |
| `extensions` | array of strings | `[]` | File types with the dot (`".ex"`), at most 16 characters after it, matched without regard to case. |
| `filenames` | array of strings | `[]` | Exact file names without a slash (`"mix.lock"`). At least one extension or file name is needed, at most 32 together, and none may be in two entries. |
| `command` | string | required | A name looked up on your login shell's `PATH`, or an absolute path. Never a relative path, never starting with `-`; it is started directly, not through a shell. |
| `args` | array of strings | `[]` | Arguments after the command: at most 32, each one line and at most 512 characters. |

A custom server starts only in trusted folders. A custom server wins over an extension's language for the same id or file type; Flint's own languages win over both. An invalid entry in a hand-edited file is reported in the Settings banner; at startup an invalid entry is dropped whole.

### mcpServer

Flint's own MCP server for agent chats: read-only tools, and tools that act when you switch them on. See [What agents can see in Flint](../guides/ai-agents.md#what-agents-can-see-in-flint).

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `enabled` | boolean | | `true` | Offer the server to new agent chats. When `false`, the server closes and running chats lose access. |
| `tools.diagnostics` | boolean | | `true` | `get_diagnostics`: language-server errors and warnings. |
| `tools.editor` | boolean | | `true` | `get_editor_state`: open files, the active file and the selection. When `false`, Flint also stops sending the editor state to its backend. |
| `tools.terminals` | boolean | | `false` | `get_terminal_output`: recent output terminals and run consoles printed in the chat's folder. The agent asks before each call. |
| `tools.tests` | boolean | | `true` | `get_test_results`: the last test run. |
| `tools.code` | boolean | | `true` | `query_code` and `find_call_path`: definitions, usages, implementations, callers, calls, symbols and call paths from the language servers. Offered only where a server could answer, and never to a sandboxed agent. |
| `actions.tests` | boolean | | `false` | `run_tests`: run tests in Flint's test runner. Like every `actions` tool, it isn't offered while `false`, and you are asked before each call. |
| `actions.run` | boolean | | `false` | `run_configuration` (start a run configuration by name) and `get_run_output` (read a run's output and state). |
| `actions.http` | boolean | | `false` | `send_http_request`: send a named request of a `.http` file in the chat's folder. |
| `actions.sql` | boolean | | `false` | `run_sql_query`: one reading statement on a saved connection that is read-only. Needs the Database feature. |
| `actions.projects` | boolean | | `false` | `add_project_item`: add one `todo` item to a [project](../guides/projects.md#what-agents-can-add) whose folder is trusted. Shown in Settings as **Add project items**. Needs the Projects feature. |
| `actions.workflows` | boolean | | `false` | `list_workflows`, `get_workflow_runs`, `wait_for_workflow_run` (read) and `start_workflow`, `steer_workflow_run` (act): an agent starts runs of the [workflows](#workflows) of its folder and pauses, resumes, retries, sends back or stops them; you are asked before each start or change. An agent can never approve a gate or continue past a failed step, and a workflow's own steps get none of these tools. Shown in Settings as **Run and steer workflows**. Needs the Workflows feature. |
| `actions.delegate` | boolean | | `false` | `delegate_project_item`: an agent in a trusted folder that is in a [project](../guides/projects.md#what-agents-can-delegate) hands one of its ready items to the item's agents or workflow, as your Delegate click does; you are asked before each call. Never an item that waits, never from a project whose folder is untrusted, never from an agent task's chat or worktree or a workflow step; at most 10 per chat. Shown in Settings as **Delegate project items**. Needs the Projects feature. |
| `terminalLines` | integer | 10–2000 | `200` | The most lines of one terminal's or run's output an agent gets (clamped into the range). |
| `testWaitSeconds` | integer | 10–540 | `120` | How long `run_tests` waits for a test run before it answers with the results so far (clamped into the range). |

Tool switches apply right away, also to running chats.

`get_project` (the [project](../guides/projects.md#what-agents-can-see)) has no key here: it is offered while the Projects feature is on (see [features](#features)). `add_project_item`, which adds items, is switched on with `actions.projects`; `delegate_project_item`, which delegates ready items, with `actions.delegate`.
### completions

Ghost-text suggestions in file editors from a fill-in-the-middle code model. See [AI in the editor](../guides/editor-and-navigation.md#ai-in-the-editor).

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `enabled` | boolean | | `false` | Ask for suggestions while you type. Off by default, because it sends the code around the cursor to `endpoint`. |
| `provider` | string | `"ollama"`, `"openai"` | `"ollama"` | `"ollama"` uses Ollama's `/api/generate` with a suffix; `"openai"` uses an OpenAI-compatible `/v1/completions` with `prompt` and `suffix`. |
| `endpoint` | string | up to 256 characters | `"http://localhost:11434"` | The server's base URL. `http` only for `localhost`, `127.0.0.1` and `::1`; anything else needs `https`. No credentials, query or fragment. For `"openai"`, `/v1/completions` is added (or `/completions` when the URL already ends in `/v1`). |
| `model` | string | up to 200 characters | `"qwen2.5-coder:1.5b-base"` | The model name. Letters, digits and `. _ : / @ + -`. |
| `debounceMs` | integer (ms) | 50–5000 | `300` | Typing pause before a suggestion is asked for. |
| `maxTokens` | integer | 1–512 | `64` | Longest suggestion. |
| `contextLines` | integer | 1–1000 | `100` | Lines before and after the cursor that are sent (at most about 20,000 characters each way). |

An API key, if the endpoint needs one, is set in Settings ▸ AI in the Editor and stored in the macOS Keychain (service `flint-completions`, one entry per endpoint origin), never in this file. It is sent as a bearer token, and only to the endpoint it was stored for: after you change `endpoint` to another server, set its key again. Completions are never asked for in files that hold credentials (`.env*`, `*.pem`, `*.key`, SSH keys, `credentials`, `.npmrc`, `.netrc`, kubeconfig). Code sent to an endpoint that isn't on this machine has secrets redacted first. Each request has a 30-second timeout and a 1 MB answer limit, and redirects are not followed. Each new request cancels the editor's previous one.

### predictions

Predictions of your next edit, shown as an inline diff in file editors. See [AI in the editor](../guides/editor-and-navigation.md#ai-in-the-editor).

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `enabled` | boolean | | `false` | Ask for a prediction after your edits. Off by default, because it sends the code around the cursor and your recent edits to `endpoint`. |
| `provider` | string | `"ollama"`, `"openai"` | `"ollama"` | As in [completions](#completions). Ollama gets the prompt as it is (`raw`). |
| `endpoint` | string | up to 256 characters | `"http://localhost:11434"` | As in [completions](#completions). |
| `model` | string | up to 200 characters | `"zeta2"` | A model trained on the Zeta 2 prompt format, under the name your server has it. |
| `debounceMs` | integer (ms) | 50–5000 | `300` | Pause after an edit before a prediction is asked for. |

The rules for files that hold credentials, the API key, timeouts, redirects and cancelling are those of [completions](#completions); two endpoints on one server share one key. Sent are about 1,000 characters of lines around the cursor (the ones the model may change), about 450 around those, and at most 6 recent edits (6 KB) of files in the same workspace folder, with paths relative to it. For an endpoint that isn't on this machine secrets in them are redacted; when the lines the model may change hold a secret, nothing is sent.

### inlineEdit

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `contextLines` | integer | 0–500 | `60` | Lines above and below the selection the agent sees with your instruction (at most about 10,000 characters each way). |

See [Edit with Agent in the editor](../guides/ai-agents.md#edit-with-agent-in-the-editor).
### agentTasks

Used by [agent tasks](../guides/ai-agents.md#agent-tasks-agents-in-parallel).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `worktreeDir` | string | `""` | Folder for task worktrees, which go to `<worktreeDir>/<repository>/<branch>`. An absolute path or one starting with `~/`, up to 1024 characters. Empty puts them in `<repository>.worktrees/<branch>` next to the main checkout, like **New Worktree…** in the branch widget. |
| `branchPrefix` | string | `"agent/"` | Starts every task branch, followed by a name made from the task's first line. Letters, digits, `.`, `_`, `-` and `/`, up to 40 characters; may be empty. It may not start with `-`, `/` or `.`, or contain `..`, `//` or `/.`. |
| `maxParallel` | integer | `3` | How many agent tasks may work at the same time, from 0 to 32. A task started beyond it waits in [the queue](../guides/ai-agents.md#the-queue) until a working task settles. `0` means no limit. A [joint group](../guides/ai-agents.md#joint-groups-one-agent-in-several-repositories) (one agent in several repositories) counts as one task. |
| `sandbox` | string | `""` | `"on"` starts the agent of every chat in an agent task's worktree in the operating system's sandbox, and keeps those worktrees in Restricted Mode for what Flint runs outside it: see [The sandbox for agent tasks](../guides/ai-agents.md#the-sandbox-for-agent-tasks). `"auto"` is on where this system can do it properly (Linux with Landlock and seccomp) and off elsewhere. `"off"` is off. A missing or empty value is this installation's default, recorded in `state.json`: `"auto"` for a new installation, `"off"` for one that existed before the default (which is offered once to turn it on). Needs a `branchPrefix` with a folder (`agent/`). An unknown value (from a newer Flint) reads as on and cannot be saved. |
| `sandboxCaches` | string | `"separate"` | Where a confined agent's build tools (Go, npm, pnpm, yarn, pip, cargo) keep their caches: `"separate"` is folders only confined agents use (builds work, the first one is cold, nothing you run unconfined reads them); `"yours"` grants your own cache folders from a fixed list (only caches, never configuration or credentials), so the agent can change what your own builds load. An unknown value reads as `"separate"`. |
| `sandboxWorkspaceChats` | string | `"off"` | `"on"` also confines the agent of every chat in a workspace folder (not in an agent task's worktree): the folder is writable and its `.git` is not, so the agent edits files and you commit. The chat starts only where its folder is the top of a git working tree, and on Linux only where unprivileged user namespaces are allowed; otherwise it does not start. Writable folders, local sockets, build caches and the network setting apply to these chats too. An unknown value reads as `"on"` and cannot be saved. See [Confined chats in workspace folders](../guides/ai-agents.md#confined-chats-in-workspace-folders). |
| `sandboxWritable` | string[] | `[]` | More folders a confined agent may write (a build cache, a custom agent's data folder), at most 10, each absolute or starting with `~/`, and existing when you save. A folder that is, holds or sits inside a protected place or an agent's or tool's configuration (`~/.claude`, `~/.claude.json`, `~/.codex`, `~/.config`, `~/.local/bin`, shell profiles) is not granted, and the chat's tooltip says so. |
| `sandboxLocalSockets` | boolean | `false` | Lets a confined agent open Unix sockets (the Docker socket, `ssh-agent`). Linux only: on macOS they stay open while the network is. |
| `sandboxNetwork` | string | `"open"` | What a confined agent may reach: `"open"` (any host) or `"allowlist"`, only its engine's model provider and login hosts and `sandboxAllowedHosts`, through a proxy Flint runs (HTTPS only). Linux only: the agent also runs in a network namespace of its own with local sockets closed. A chat with `"allowlist"` does not start on macOS, with `sandboxLocalSockets` on, or on a Linux without the seccomp socket filter or unprivileged user namespaces. It narrows where the agent can connect; it is not data-loss prevention, since the allowed hosts (the model provider included, under any account's key) still receive what it sends. No effect while neither `sandbox` nor `sandboxWorkspaceChats` confines a chat. An unknown value reads as `"allowlist"`. See [The sandbox for agent tasks](../guides/ai-agents.md#the-sandbox-for-agent-tasks). |
| `sandboxAllowedHosts` | string[] | `[]` | With `"allowlist"`, the hosts a confined agent may reach besides its engine's: `host`, `*.suffix` (every host below it, not the suffix itself) or either with `:port` (443 without), at most 50. IP addresses, `localhost`, `*.com` and non-ASCII names are refused (write `xn--…`), and a listed name that resolves to a loopback, private, link-local or cloud metadata address is not connected. Each one can receive what the agent reads. |
| `sensitivePaths` | string[] | `[]` | More paths the [review of a task's changes](../guides/ai-agents.md#what-to-look-at-first) puts first, at most 50: globs relative to the worktree (`src/billing` a folder, `*.sql` a name at any depth). `!` in front takes a path out, also one Flint lists itself (`!vendor`). |
| `pullRequestEvidence` | boolean | `true` | **Create PR** adds [what Flint recorded](../guides/ai-agents.md#what-a-pull-request-says) about the task to the description. `false`: only the task's text. |
| `prepareMinutes` | integer | `10` | How many minutes, from 1 to 120, the run configuration that [prepares a task's worktree](../guides/ai-agents.md#ports-and-preparing-the-worktree) may take. Then Flint stops it and starts the agent anyway. |

Slashes in a branch name become dashes in the folder name. The tasks themselves are kept in `state.json`.

### windows

Flint has no sandbox for Windows. These switches say, per kind of process, that you want it to run without one there. The object is read and kept on every system, so one `settings.json` can be shared between machines, and is honoured on Windows only. Use **Settings ▸ Windows ▸ Run without a sandbox** to change them: turning one on asks you in a dialog of Flint's own and records your answer on this computer (`unconfined.json`, see [Files and data](files-and-data.md)). A `true` written into the file or saved by anything else does nothing until you confirm it there; a `false` takes effect at once. Whatever a switch lets run has all your rights, so it can also change Flint's settings and turn on the other switches without asking you.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `allowUnconfined.agents` | boolean | `false` | Agent chats, agent tasks, Delegate, reviewers, defined and custom agents, headless agents (commit messages, inline edits, PR review) and the agent and review steps of workflows run with all your rights. While on, `agentTasks.sandbox` "on", `sandboxWorkspaceChats` "on" and `sandboxNetwork` "allowlist" are not enforced on this computer. |
| `allowUnconfined.scriptSteps` | boolean | `false` | Workflow script steps that other systems run in the sandbox (`workflows.sandbox` "on", the default) run without one, after the once-per-checkout question. |
| `allowUnconfined.extensions` | boolean | `false` | Extension programs start without a sandbox, whatever their manifest asks for and even with `extensions.requireSandbox` on. Declarative extensions load either way. |

With a switch off, the feature refuses to start and says which switch to turn on.

### orchestration

Lets an agent chat start other agents in the same folder, send them messages, wait for them and read their output, through Flint's MCP server (which must be on, see [mcpServer](#mcpserver)). **Off by default**: while `enabled` is `false` the tools are not even listed.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `enabled` | boolean | | `false` | Offer the tools `list_agents`, `start_agent`, `send_prompt`, `wait_for_agent`, `read_agent_output` and `stop_agent` to agents. Even then, each chat needs your yes once (a native dialog) before its first call. |
| `maxChildren` | integer | 1–16 | `4` | Agents one chat may have started at a time. |
| `maxDepth` | integer | 1–4 | `2` | Levels of agents that may start agents. `1`: your chat can start agents, which cannot start any. |
| `maxWaitSeconds` | integer | 1–600 | `600` | The longest one `wait_for_agent` call. |
| `notifyParent` | boolean | | `true` | When an agent a chat started waits for approval, fails or finishes, Flint sends that chat one short message (`[Flint] child … is …`) with the agent's last 20 lines, so it need not poll. |
| `outputLines` | integer | 1–2000 | `200` | The most lines `read_agent_output` returns (redacted). |
| `maxAutoTurns` | integer | 1–400 | `40` | The most turns agents may start in each other (a `send_prompt`, a started agent's first prompt, a delivered `[Flint]` notice) in one group of chats, counted from the last message you typed in any chat of that group. Past it, agents are told to stop and report to you, and no notices are delivered; typing a message in any of the chats starts the count again. |

Out-of-range numbers are clamped; `0` or a missing number is the default. What is not a setting, on purpose: the grant covers one folder only, never an untrusted folder (Restricted Mode), lives in memory and ends with the chat, and an agent that was refused is not asked about again. Messages an agent sends to another are redacted and appear in the target's chat, but are not previewed first. See [ARCHITECTURE.md](https://github.com/flint-ide/flint/blob/main/docs/ARCHITECTURE.md#security-model).

### usage

Used by the [Usage panel and budgets](../guides/ai-agents.md#usage-and-budgets). A budget of `0` is off.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `retentionDays` | integer | 7–3650 | `90` | Days of daily totals kept in `usage.json`; older days are dropped. |
| `dailyBudgetUsd` | number | 0–1,000,000 | `0` | Money all agent chats of a day may use: reported costs plus estimates. |
| `dailyBudgetTokens` | integer | 0–10¹² | `0` | Tokens (input plus output; cached input only with `countCacheReads`) all chats of a day may use. |
| `taskBudgetUsd` | number | 0–1,000,000 | `0` | Money one agent task's chats may use, over the days kept. |
| `taskBudgetTokens` | integer | 0–10¹² | `0` | Tokens one agent task's chats may use. |
| `countCacheReads` | boolean | | `false` | Token budgets also count input read from the prompt cache. |
| `pauseOverBudget` | boolean | | `false` | Refuse new turns while a budget is reached, until **Continue anyway** in the chat's warning. |
| `planWarnPercent` | integer | 0–100 | `80` | Tell once per window when so much of a [plan's window](../guides/ai-agents.md#what-is-left-of-the-plan) is used, and say so before a task or workflow starts. `0` never does. |
| `prices` | object | up to 200 models | `{}` | Model name (exactly as the Usage panel shows it, case ignored) → `{ "in": …, "out": …, "cacheRead": …, "cacheWrite": … }` in USD per million tokens, 0–10,000; `cacheRead` and `cacheWrite` are optional (without `cacheRead`, cached input is left out of estimates; without `cacheWrite`, cache writes cost as input). Used only for turns whose agent reported no cost (stopped or cut-off turns, Codex); the result is shown as an estimate. A price here overrides the built-in list price of a Claude model (matched by the exact model id, ignoring a provider prefix, a `[1m]` suffix and a date; a point release the built-in list doesn't name is unpriced until you give it a price); a Claude model you give no price uses the built-in one, any other model is unpriced. `cacheWrite` is used for both cache lifetimes. |

### prompts

Used by the [prompt library](../guides/ai-agents.md#prompt-library).

| Key | Type | Default | Meaning |
|---|---|---|---|
| `builtins` | boolean | `true` | Offer the prompts that ship with Flint (`/review`, `/test`, `/explain`, `/fix`). |

The prompts themselves are Markdown files, not settings: personal ones in the `prompts` folder next to `settings.json`, repository ones in the repository's `.flint/prompts`.
### agentReview

Used by [Review Changes with Agent](../guides/ai-agents.md#review-changes-with-agent). Settings ▸ Agents ▸ Review.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `scope` | string | `"selected"`, `"all"` | `"selected"` | What a review covers: the changes ticked in the Commit panel, or every change. A review started from a diff tab always includes that tab's file. |
| `maxDiffKB` | integer | 8–512 | `128` | Largest diff sent to the agent, in KB; never exceeded. Above it, small files still go in whole and the larger ones share the rest: each keeps its first hunks, or is summarized in one line, with a note that tells the agent to read the file. Files with no room left at all are left out and listed in a note. Untracked files are read only as far as their share. |
| `agent` | string | | `""` | The reviewing agent: `"claude"`, `"codex"`, the `id` of a custom agent or the name of a [defined agent](../guides/ai-agents.md#defined-agents). Empty uses `defaultAgent`. An agent that isn't configured falls back to empty. What each agent can read on its own is described in [Review Changes with Agent](../guides/ai-agents.md#review-changes-with-agent): Codex can read any file you can, and a custom agent started with an auto-approve flag is not read-only. |
| `timeoutSeconds` | integer | 30–1800 | `300` | A review that takes longer is stopped, with the agent and everything it started. |
### ci

Used by [When CI fails](../guides/git-and-github.md#when-ci-fails).

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `pollSeconds` | integer (s) | 10–3600 | `30` | How often a pull request's checks are re-read while some are still running; the wait grows by half each time nothing changed (up to 8×, at most 30 minutes) and doubles while Flint is in the background. Nothing is polled while no check runs. |
| `logTailLines` | integer | 5–1000 | `60` | Lines from the end of the failed step that **Fix with agent** puts in the draft. |
| `logErrorLines` | integer | 0–500 | `40` | Error lines (test failures, compiler errors, `file:line` references) picked from the rest of the failed step. |
| `repairAttempts` | integer | 1–5 | `3` | How often Keep CI green, switched on per pull request, hands a failure to the task's agent before it stops. Read when you switch it on. |
| `notify` | boolean | | `true` | A notification when your pull request's CI fails or turns green while Flint is in the background. Also needs `notifyInBackground`. |

Flint keeps at most the last 8 MB of each failed job's log (and says when it cut one), describes at most 4 failed jobs per run, cuts log lines at 2,000 characters and workflow, job and step names at 120, and the Log tab keeps the last 20,000 lines; these limits are not settings.

### prReview

Used by [Handing review comments to the agent](../guides/git-and-github.md#handing-review-comments-to-the-agent). Edited in **Settings ▸ CI ▸ Review comments**.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `maxThreads` | integer | 1–50 | `20` | Unresolved threads one **Address review comments** draft carries, in the pull request's file order. The rest are listed at the end of the draft. |
| `contextLines` | integer | 0–50 | `8` | Lines of code before and after a commented line in the draft: from the working tree when the pull request's branch is checked out, else from the pull request's diff. `0` leaves the code out. |

Flint cuts a comment and a suggestion at 4,000 bytes, quotes the first and the latest 7 comments of a thread and the latest 5 reviews that request changes, cuts code lines at 400 characters and keeps a draft under 64 kB; these limits are not settings.

### github

Used by [Pull requests](../guides/git-and-github.md#pull-requests) and [When CI fails](../guides/git-and-github.md#when-ci-fails). Edited in **Settings ▸ Accounts**. The token is never here: it is in the system keyring.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `host` | string | a host name, optional `:port` | `"github.com"` | `github.com`, a GitHub Enterprise Server (`ghe.example.com`: API at `https://<host>/api/v3` and `/api/graphql`) or `<name>.ghe.com`. Remotes are matched against it, and each host has its own account. |
| `clientId` | string | letters, digits, `.`, `_`, `-` | `""` | Client ID of the OAuth App (with Device Flow enabled) that **Sign in with GitHub** uses. Empty: sign-in is unavailable, and the GitHub CLI's token or `GH_TOKEN` still work. |
| `scopes` | array of strings | up to 20 | `["repo", "read:org", "workflow"]` | OAuth scopes asked for when signing in. |
| `maxRetryWaitSeconds` | integer (s) | 0–300 | `60` | When GitHub answers "retry after" (a secondary rate limit), a read waits that long and tries once more if the wait is at most this; otherwise, and for writes, the limit is reported. |

Flint caps a GitHub answer at 32 MB, a file side of a diff at 4 MB and the pages one listing follows at 30; these limits are not settings.

### sessions

Background terminals: terminals run in a separate Flint process, so closing the window or quitting leaves them running and the next start reattaches their tabs. **Off by default.** Edited in **Settings ▸ Terminal ▸ Background terminals**. Agent chats are not covered yet: they end when Flint quits, whatever `background` says.

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `background` | boolean | | `false` | Run terminals in the background host. Read when Flint starts: a change applies at the next start, also from the Settings tab. Off, terminals run inside Flint and end when it quits. |
| `replayKiB` | integer (KiB) | 64–8192 | `1024` | How much recent output the host keeps per terminal for the window that reattaches. Applies to terminals started afterwards. |

Out-of-range numbers are clamped; `0` or a missing number is the default. **Quit and Stop Background Sessions** (next to Quit in the menu) ends the background shells and the host. See [Background terminals](https://github.com/flint-ide/flint/blob/main/docs/FEATURES.md#background-terminals).

### debug

The programs Flint debugs Python and JavaScript/TypeScript with. Edited in **Settings ▸ Debugger**, which shows what Flint would use now. These are your settings only: a repository's files can't choose them. Each value is a name looked up on your `PATH`, an absolute path, or a path starting with `~/`; a path relative to the folder, or one starting with `-`, is refused.

| Key | Type | Default | Meaning |
|---|---|---|---|
| `python` | string | `""` | The interpreter for `python` run configurations and for debugpy (which must be installed for it). Empty: the folder's `.venv/bin/python`, then `venv/bin/python`, then `python3` and `python` on your `PATH`. |
| `jsDebug` | string | `""` | js-debug's DAP server: the path of `js-debug/src/dapDebugServer.js` from a [js-debug-dap release](https://github.com/microsoft/vscode-js-debug/releases), or of a program that starts it (Mason's `js-debug-adapter`). Empty: `js-debug-adapter` on your `PATH`, then Mason's default folder. |
| `node` | string | `""` | The `node` that runs `dapDebugServer.js` and your program. Empty: `node` on your `PATH`. |

```json
"debug": { "python": "~/.pyenv/versions/3.12.4/bin/python", "jsDebug": "~/tools/js-debug/src/dapDebugServer.js" }
```

### machines

Remote machines whose terminals run over your own `ssh` (for terminals, and for [remote workspaces](../how-to/work-on-a-remote-machine.md), which drive Flint's headless daemon there; files, editor, git, language servers and search stay local). Edited in **Settings ▸ Machines**, which also has a Check button per machine and shows entries that were left out with the reason. See [Remote terminals](https://github.com/flint-ide/flint/blob/main/docs/FEATURES.md#remote-terminals). Flint starts `ssh` with `BatchMode`, so it never asks for a password: authenticate with a key or the SSH agent, and put hosts that need more (jump hosts, other keys) in `~/.ssh/config` under an alias used as the `target`. Flint stores no secret.

```json
"machines": [{ "id": "dev-box", "name": "Dev box", "target": "me@dev.example.com", "port": 22, "command": "flint" }]
```

| Key | Type | Range | Default | Meaning |
|---|---|---|---|---|
| `id` | string | `^[a-z0-9][a-z0-9-]{0,31}$`, unique | required | Names the machine in tabs. |
| `name` | string | up to 64 characters, no control characters | `""` | Shown in the UI; empty shows the `id`. |
| `target` | string | `host` or `user@host`: letters, digits, `.`, `_`, `-`; may not start with `-` | required | What `ssh` connects to: a host name, an address or an alias from `~/.ssh/config`. |
| `port` | integer | 0 or 1–65535 | `0` | SSH port; `0` leaves it to `ssh`. |
| `command` | string | `^[A-Za-z0-9_./~-]{1,256}$`, may not start with `-` | `"flint"` | The Flint executable on the remote machine. It is a name or a path, never a command line. |

At most 32 machines. An entry that breaks a rule is dropped whole (Flint never connects with half of one) and the reason is kept for the Settings tab; the rest of the file is read as usual. Saving refuses invalid entries.

<!-- Keys of feature modules: one file per key in _settings/ (first line: the table row; the rest: its section), pulled in by cmd/docsite. -->
<!-- include-sections _settings/*.md -->

## Related settings stored elsewhere

Some preferences are not in `settings.json`:

- Recent folders, the agent approval policy, trusted folders, agent tasks, the signed-in accounts (login, avatar, host, scopes; no token) and the update check's last result (including a skipped version) are in `state.json`.
- Account tokens are in the system keyring (service `flint-accounts`).
- The sidebar width is kept by the app's web view.
- The selected HTTP environment is remembered only until Flint quits.

See [Files and data](files-and-data.md).
