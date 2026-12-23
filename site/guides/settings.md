# Settings

Flint's settings open in a tab. Every change applies immediately, without a restart, and saves itself. This guide describes each section. For the file format and every key, see the [settings reference](../reference/settings.md).

## Opening Settings

- `⌘,`
- **flint ▸ Settings…** in the menu bar
- "Settings…" in the command palette

The tab has these sections: Appearance, Editor, Terminal, Accounts, Agents, Agent Context, Usage, AI in the Editor, Language Servers, File Watching (Linux only), Local History, Going Back, CI, TODO List, Keymap, Updates, Extensions and Import, followed by a page for each installed extension that has settings (for example Docker, Kubernetes or AWS Profiles).

## Appearance

**Theme**: Dark, Light or System, and Custom once you have [imported a theme from VS Code](../how-to/customize-flint.md#import-your-settings-from-vs-code) or [chosen one from an extension](../how-to/customize-flint.md#use-a-theme-from-an-extension). **Color theme**, shown when an installed extension has themes, picks one of them. System follows the macOS appearance and switches when macOS does. Custom lays the imported colors over the dark or light palette; the hint under the label names the theme. The title bar and window buttons follow the theme, and Flint starts in the theme you used last, so a light theme never flashes dark on launch.

## Editor

- **Font family**: a CSS font list; the first installed font is used. The default is JetBrains Mono, then SF Mono, Menlo and Consolas.
- **Font size**: 8 to 32 px (default 13).
- **Line height**: 1.0 to 2.5 times the font size (default 1.55).
- **Save files when Flint loses focus**: writes modified files when you switch to another app. Off by default.
- **Vim mode**: Vim key bindings in every editor, with the mode in the status bar; `:w` saves and `:q` closes the tab. A focused Vim editor keeps the `⌃` keys Vim uses (`⌃R` redo instead of Run, `⌃D` instead of Debug); other Flint shortcuts keep working. Off by default. See [Use Vim key bindings](../how-to/customize-flint.md#use-vim-key-bindings).

The font settings apply to all editors: files, diffs and scratchpads. **Reset to Defaults** restores the font settings.

## Terminal

Font family, size (default 13) and line height (default 1.2) for terminals and run consoles. Run consoles use a size one point smaller. Terminals resize immediately when you change these.

## Accounts

The GitHub account pull requests and CI use ([Signing in](git-and-github.md#signing-in)):

- The signed-in account (avatar, login, host, scopes, and whether it came from Sign in with GitHub or the GitHub CLI), with **Sign Out**, which deletes the token from the keyring. Revoking it at GitHub is done on GitHub's authorized apps page (linked).
- **Sign in with GitHub** and **Use the GitHub CLI's Token** when no account is signed in; a token from `GH_TOKEN` / `GITHUB_TOKEN` in Flint's environment is shown as such.
- **Host**: `github.com` or your GitHub Enterprise Server.
- **OAuth App client ID**: the app Sign in with GitHub uses (see the section's instructions for registering one with Device Flow enabled).
- **Scopes** (default `repo, read:org, workflow`) and **Wait for GitHub's retry-after up to** (default 60 seconds).

## Agents

- **Default agent**: the agent used for new chats, generated commit messages and conflict resolution. Agents that aren't installed are marked. When none is chosen, Flint uses the first installed agent.
- **Remember which agent made a commit**: git blame marks [commits Flint saw an agent make](git-and-github.md#which-agent-made-a-commit). **Forget all…** deletes the records.
- **Claude Code** and **Codex**, each with:
  - **Path**: the executable. Empty looks the agent up on your login shell's `PATH`; otherwise a command name or an absolute path.
  - **Model**: empty uses the CLI's default; for Claude Code an alias such as `sonnet` or `opus`, or a full model name.
  - **Extra arguments**: one per line, for example `--add-dir` and `/Users/me/notes` on two lines. They come before Flint's own flags, and arguments that would change a flag Flint sets (output format, permission prompt, setting sources, sandbox, approvals, model) are refused with the reason shown under the field. They are ignored in [Restricted Mode](restricted-mode.md).
  - **Reset to Defaults** appears once something is set.

  Agent settings apply to chats, commit messages and conflict resolution started afterwards; running chats keep theirs.
- **Agent tasks** (see [Agent tasks](ai-agents.md#agent-tasks-agents-in-parallel)):
  - **Worktree folder**: where new task worktrees go, as `<folder>/<repository>/<branch>`. An absolute path or `~/…`; empty puts them in `<repository>.worktrees` next to the main checkout.
  - **Branch prefix**: starts every task branch (default `agent/`); may be empty.
- **Notifications** (see [Notifications](ai-agents.md#notifications)):
  - **Tell me when work finishes in the background**: a desktop notification and a count on the badge (the Dock icon on macOS) when an agent turn, a run, a test run, CI or a project's automatic start finishes or fails while Flint isn't the active app. On by default; off, there are no notifications and no badge at all.
  - **Tell me when an agent waits for my approval**: also a notification when an agent asks for approval (in a chat or a terminal) or Flint asks you a question in a dialog, counted on the badge until you answer. On by default; needs the first one.
  - **Desktop notifications**: whether the system lets Flint notify (allowed, not allowed with what to do, the last one not delivered, not available in this build), and **Send Test Notification**.

## Agent Context

What agent chats can read from Flint through its own MCP server (see [What agents can see in Flint](ai-agents.md#what-agents-can-see-in-flint)):

- **Share Flint's context with agents**: offer the server to agent chats. On by default. Turning it off closes the server and cuts running chats off at once.
- **Tools**: diagnostics, open editors and selection, and test results (on by default); terminal output (off by default, and the agent asks before each call). Changes apply to running chats too.
- **Terminal lines**: the most lines of one terminal's output an agent gets, 10 to 2000 (default 200).
## Usage

Agent usage and budgets (see [Usage and budgets](ai-agents.md#usage-and-budgets)):

- **Keep daily totals for**: how many days `usage.json` keeps, 7 to 3650 (default 90).
- **Daily budget** and **Daily token budget**: for all agent chats of the day; 0 turns a budget off.
- **Budget per agent task** and **Token budget per agent task**: for everything one agent task's chats used.
- **Count cached input in token budgets**: off by default, so token budgets leave out input read from the prompt cache.
- **Pause new turns over budget**: a chat over budget sends no new messages until you choose **Continue anyway** in its warning. Off by default.
- **Model prices**: one `model input output [cacheRead [cacheWrite]]` per line, in USD per million tokens. Claude models have built-in list prices that a line here overrides; add a line for agents that report no cost (Codex). Without a cache-read price, cached tokens are left out of estimates; without a cache-write price, cache writes cost as input. Costs computed from prices are marked as estimates.

## AI in the Editor

- **Edit with Agent (⌘I) ▸ Context lines**: lines above and below the selection the agent sees (0 to 500, default 60).
- **Suggest code as I type**: inline completions from a code model. Off by default.
- **Provider**: Ollama, or an OpenAI-compatible server with `/v1/completions`.
- **Endpoint**: the server's base URL; plain `http` only for `localhost`.
- **Model**: a fill-in-the-middle code model (default `qwen2.5-coder:1.5b-base`).
- **Typing pause** (default 300 ms), **Longest suggestion** (default 64 tokens) and **Context lines** (default 100).
- **Predict my next edit**: [edit predictions](editor-and-navigation.md#ai-in-the-editor) from a next-edit model, with a **Provider**, **Endpoint**, **Model** (default `zeta2`) and **Typing pause** of their own. Off by default.
- **API key** (one for each of the two): only if the endpoint needs one. It is stored in the macOS Keychain, never in `settings.json`; **Remove** deletes it.

See [AI in the editor](editor-and-navigation.md#ai-in-the-editor).

## Language Servers

For Go, TypeScript / JavaScript, Python and Rust (Flint's own languages; every other language comes from an [extension](extensions.md)), one row with its name and a switch, and a disclosure that is open when you changed something:

- **Enabled**: turn the language's server off or on.
- **Server**: empty tries the known servers in the order shown. Pick one by name (the field suggests them), give an absolute path to one, or name another server. A server Flint doesn't know starts only in trusted folders.
- **Extra arguments**: one per line, added after the server's own arguments. Ignored in Restricted Mode.

A change restarts that language's servers for the open files. Rust and Python servers run the folder's code and start only in trusted folders, whatever you choose here.

**Custom language servers** adds a server for any other language, or one you prefer to an extension's: its id, a name, the file extensions and file names it serves, a command and its arguments. Each field is checked as you type, and an invalid entry shows its error under it. A note says when Flint's own language or an extension's language takes some of an entry's file types. Custom servers start only in trusted folders. See [A language Flint doesn't know](editor-and-navigation.md#a-language-flint-doesnt-know).

## File Watching

On Linux, the folders the file watcher skips (`watchExclude`), one name per line. macOS watches a whole tree at once and has nothing to set, so the page isn't shown there.

## Local History

Whether Flint keeps [earlier versions of files](local-history.md), for how long, how many and how much, and what is stored now. **Clear…** deletes every version, in all folders.

## Going Back

Whether Flint notes the files before each message to an agent, so you can [go back in a chat](ai-agents.md#go-back-to-an-earlier-message), for how long, how much and up to which file size, and what is stored now. **Clear…** forgets it for every chat; your files are not touched.

## CI

How Flint follows the checks of your pull requests ([When CI fails](git-and-github.md#when-ci-fails)):

- **Check again every**: how often running checks are re-read, 10 to 3600 seconds (default 30). Nothing is read while no check is running.
- **Log lines from the end**: lines from the end of the failed step that Fix with agent puts in the draft, 5 to 1000 (default 60).
- **Error lines before them**: error lines picked from the rest of the step, 0 to 500 (default 40).
- **Tell me when CI fails or passes**: a desktop notification while Flint is in the background (default on). It also needs "Tell me when work finishes in the background" in Agents.

## TODO List

- **Excluded folders**: extra folders or globs the [TODO list](preview-and-todo.md#todo-list) skips, one per line, as in `.gitignore`. Saved when you leave the field. Patterns can't start with `!` or contain commas.
- **Always skipped**: the folders Flint skips on its own.

## Keymap

A searchable list of all commands. Search by name or by shortcut (for example `⌘K`).

- Click a shortcut and press a new key combination to change it; `Esc` cancels. If the keys are already bound to another command, Flint tells you which.
- `↺` restores the default shortcut; `✕` removes it. **Reset All** restores every default.
- Shortcuts that belong to the editor itself (such as `⌘F`, `⌘S` or `⌘↵`) are marked "editor" and can't be changed.
- Keys of the macOS menu (`⌘Q`, `⌘C`, `⌘V`, `⌘O`, `⌘,`) stay with the menu.

The command palette uses your shortcuts too.

## Updates

- **Check for new releases** asks GitHub once a day and shows a notice in the status bar when there is a newer release. On supported macOS installs, Flint also downloads the signed update and offers **Install and Restart**. Turning this off disables automatic checks and downloads. [Update check](../reference/privacy-and-security.md#update-check)
- **Check Now**: checks right away, even when the daily check is off, and tells you if you are up to date. **Help ▸ Check for Updates…** does the same.

## Extensions

The extensions of the [flint-ide/extensions](https://github.com/flint-ide/extensions) repository with **Install…**, **Update…** and **Refresh Repository**, and the installed extensions, their state, permissions and log, with **Install from Folder…**, an on/off switch, **Use …** for each color theme and **Uninstall…**. See [Extensions](extensions.md) and [Use a theme from an extension](../how-to/customize-flint.md#use-a-theme-from-an-extension).

## Editing settings.json directly

You can also edit `settings.json` itself: in a Flint editor tab, in another editor, with a script, or through a dotfiles sync. The file is in Flint's config folder (`~/Library/Application Support/flint/settings.json` on macOS, `~/.config/flint/settings.json` on Linux, or the folder `FLINT_CONFIG_DIR` names). See the [settings reference](../reference/settings.md) for every key.

- **Changes apply as soon as you save.** Within about half a second the theme and fonts change, an open Settings tab shows the new values, and agents, workflows and features use them from then on.
- **An edit with an error is not applied.** Flint keeps the settings it had and says what is wrong once, in a message and in a banner at the top of the Settings tab, with an **Open settings.json** button. For example: *settings.json was not applied: editor: font size 40 out of range 8–32. Flint keeps the previous settings.* Malformed JSON is reported by line and column, a wrong value by its key. When you fix the file, it applies and the banner goes away. Flint never rewrites a file it could not apply. Comments and trailing commas are errors: the file is plain JSON.
- **Deleting the file** gives the default settings, once it has stayed deleted for a second (editors that delete and recreate the file are fine).
- **The Settings tab doesn't overwrite your edit.** If the file changed since the Settings tab last read it, a change made in the tab is not saved: the tab shows the file, and a message names what was not saved, so you can make that change again. While the file has an error, changes in the tab are not saved: fix the file first.
- **Some values need a restart.** `sessions.background` takes effect the next time Flint starts, and `watchExclude` applies to folders opened afterwards. When one of them differs from what Flint uses, Settings shows *Takes effect after restart* (or *when a folder is opened again*) next to it.
- **A symlinked file is followed**: if `settings.json` links into a dotfiles repository, an edit or a `git pull` there applies too, and saving from the Settings tab writes to the linked file, so the link stays.
- Only this file is ever read as your settings. Files in a repository, such as `.vscode/settings.json` or `.flint/`, are never applied as settings.

## Import

**Import from VS Code…** takes your fonts, auto-save, keyboard shortcuts, color theme and Vim extension from Visual Studio Code, Cursor or VSCodium, after showing what would change and what is skipped. See [Import your settings from VS Code](../how-to/customize-flint.md#import-your-settings-from-vs-code).

## Trusted folders

Folder trust isn't managed in the Settings tab. Use the Restricted Mode banner and the "Trust Folder" / "Revoke Folder Trust (Restricted Mode)" commands. See [Restricted Mode](restricted-mode.md).

## Related

- [Customize Flint](../how-to/customize-flint.md)
- [Settings file reference](../reference/settings.md)
