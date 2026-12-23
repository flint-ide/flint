# Editor and navigation

This guide explains how the tab area, the file tree, search and the language servers work, and how to keep several folders in one window.

![The editor with a Go file; the green bar in the gutter marks lines added since the last commit](../images/editor.png)

## Tabs

Files, terminals, agent chats, SQL consoles and diffs share one tab area. Each tab has an icon for its file type or kind.

- The `+` button at the end of the tab bar opens a terminal, an agent chat, a SQL console or a Markdown note.
- `⌘W` closes the active tab.
- A file you open from a terminal (for example by `⌘`-clicking `path:line`) opens next to that terminal.

### Back and forward

`⌘[` and `⌘]` move through your navigation history, like in IntelliJ. After you jump from a terminal into a file, `⌘[` takes you straight back to the terminal.

`⌘J` toggles between the terminal and the last file you worked in.

### Recent functions

`⌘E` lists the functions you have been in, newest first: the ones you jumped from or to (a definition, a usage, a search result) and the ones you edited. Press `↵` to go back to where you were in one; opened inside a function, the list starts at the one before it, so `⌘E` `↵` goes back and forth. Type to filter by name or file. Edits above a function don't matter, because Flint finds it again by its name. The list is empty when Flint starts.

## File tree

The Files view (`▤` on the activity bar) shows a tree of the open folders.

- Select with click, `⌘`-click and `⇧`-click, or move with the arrow keys.
- `F2` or `↵` renames the selected item in place.
- `⌘⌫` moves the selection to the Trash, after a confirmation. Use Finder's **Put Back** to restore it, or [local history](local-history.md#get-a-deleted-file-back) for a text file.

Right-click an item for the context menu:

| Item | What it does |
|---|---|
| New File / New Folder | Creates the item in place, ready to be named |
| Rename | Edits the name in place |
| Move to Trash | Moves the selected items to the macOS Trash |
| Copy Path / Copy Relative Path | Copies the path to the clipboard |
| Reveal in Finder | Shows the item in Finder |
| Open in Terminal | Opens a terminal in that folder |
| Show Local History | The file's [earlier versions](local-history.md); for a folder, its deleted files |
| Find in Folder | Searches only inside that folder |
| Add to Agent Chat | Attaches the file to the agent chat |
| Run Tests / Debug Tests | On test files (Debug Tests for Go) |
| Show History | Inside a Git repository: the file's commit history |
| Show Diff / Rollback | On changed files |

Open tabs and breakpoints follow a renamed file. Tabs of deleted files close.

## Changes made by agents

Flint watches the open folders. When an agent (or any other program) changes files, the tree refreshes and open files reload in place, keeping your position. If you have unsaved changes in a file that changed on disk, Flint warns you instead of overwriting them.

## Go to file

`⌘P` opens a fuzzy file finder over every folder in the window. It uses `ripgrep` to list files, so it respects `.gitignore`, and there is no up-front indexing. When several folders are open, results are prefixed with the folder's name.

## Search and replace

`⇧⌘F` opens the Search panel; `⇧⌘R` opens it with replace turned on.

- Options: **Match case**, **Whole word**, **Regular expression** and **File filters** (include and exclude globs such as `*.go, src/**` or `*_test.go, vendor/**`).
- Results stream in as they are found. Without `ripgrep`, a slower built-in search is used.
- Replace shows a preview at every match, with the old text struck through and the new text next to it. Tick or untick whole files or single lines. In regular expressions you can use groups such as `$1` or `${name}`.
- What you see in the preview is exactly what is written.
- When you apply, each file is read again. Files changed since the search, binary files, very large files and files with unsaved changes in the editor are skipped.
- Writes keep file permissions and line endings. You can undo the last replace with **Undo** in the panel or "Undo Last Replace in Files" in the command palette.

See [Search and replace](../how-to/search-and-replace.md) for step-by-step instructions.

## Language servers

Flint has language servers of its own for four languages, and starts one in the background when you open the first file of its language:

| Language | Server | Install |
|---|---|---|
| Go | `gopls` | `go install golang.org/x/tools/gopls@latest` |
| TypeScript / JavaScript | `vtsls` or `typescript-language-server` | `npm i -g @vtsls/language-server` |
| Python | `basedpyright`, `pyright` or `pylsp` | `pipx install basedpyright` |
| Rust | `rust-analyzer` | `rustup component add rust-analyzer` |

Every other language comes as an [extension](extensions.md) from the catalog: C and C++, Java, Ruby, PHP and others, each with its syntax highlighting, language server, and often a test runner and debugger. You don't need to know which one: when you open a file that no language serves, the language server item in the status bar says which extension adds it, for example "Install the C and C++ extension (flint.cpp) for completion and go to definition". Click it to open that extension in **Settings ▸ Extensions**, and press **Install…** there: the install shows the extension's permissions and asks you first, as for any extension, and nothing is installed without it. Flint decides this from the extensions catalog it has already downloaded (Settings ▸ Extensions ▸ Repository); it makes no request for it, so without that catalog the message only says to install an extension that adds a language server, or to add a server yourself (below).

### Find your way in a file

These work in Go, TypeScript, JavaScript and Python as soon as a file opens, also without a language server and in [Restricted Mode](restricted-mode.md). Other languages have them once their server is up.

- **Breadcrumbs**, the line above the file, show the type and function the cursor is in. Click one to go to another next to it, or press `⌥` with Home for the innermost; type to filter. The file's name lists the other files of its folder.
- **Sticky headers**: while you scroll through a long function or type, its first line stays at the top. Click it to go there.
- `⌥` with Page Down or Page Up goes to the **next or previous function**.

Breadcrumbs and sticky headers each have a switch in Settings ▸ Editor.

### What the language server adds

You get completion, hover information, go to declaration (`⌘`-click, `⌘B` or `F12`), find usages (`⌥F7` or `⇧F12`) and live diagnostics. `⇧⌘M` opens the problems list and `F8` jumps to the next problem.

**Go to Declaration** works in both directions. On a use of a name it goes to its definition. On the definition itself it goes to the only usage or lists all of them, and says so when there are none. On an interface or one of its methods, the list starts with the implementations.

**Peek** (`⌥F12`; on macOS also `⌥Space`) opens the definition under the current line instead of leaving the file. It is a real editor of that file: you can scroll, edit and save it with `⌘S`, and it shows the same text as the file's tab, unsaved changes included. If the file wasn't open, your first edit gives it a tab. `⇧⌥F12` peeks at the usages and `⇧⌘F12` at the implementations, with a list next to the code when there are several. Peek or go to a declaration inside the peek to follow the code further; the header shows the way you came, and `⌘[` goes back. `⌘↵` opens the place in a tab, `Esc` closes the peek and puts you back where you were.

The language server also does the work behind these:

| What | Keys | Notes |
|---|---|---|
| Go to implementation, to the type's declaration | `⌥⌘B`, `⇧⌘B` | Several results open as a list. |
| Go to symbol in this file | `⌘F12` | The file's outline; type to filter. |
| Go to symbol in the workspace | `⌥⌘O` | Searches the servers that are running, so open a file of the language first. |
| Rename a symbol everywhere | `⇧F6` or `F2` | Type the new name and press `↵`. |
| Quick fixes and refactorings | `⌥↵` or `⌘.` | Also **Quick fix…** in a problem's tooltip. |
| Reformat the file, organize imports | `⌥⌘L` (or `⇧⌥F`), `⇧⌥O` | |
| Parameter info | appears after `(` and `,`; `⇧⌘Space` | `Esc` closes it. |

A rename or a fix can touch several files. Files you have open are changed in the editor, where `⌘Z` takes the change back, and stay unsaved until you save them; the others are written to disk, so review them in the Commit panel. Flint only applies text edits: a change that would create, move or delete files is refused with a message.

To format every file as you save it, turn on **Format on save** (and **Organize imports on save**) in Settings ▸ Editor. Both use the file's language server, so they do nothing for files without one.

**Call hierarchy** (`⇧⌥H`, with the cursor on a function's name) shows who calls it as a tree; open a caller to see its own callers. **Calls** at the top turns it around: what the function calls. `↑` `↓` move, `→` `←` open and close, `↵` goes there.

**Call path** (`⌥⇧⌘H`, "Find Call Path…", or **Find path…** in a call hierarchy) answers how one function gets to another. Put the cursor on the first, press the shortcut and pick the second by name; **is reached from…** turns the question around. You get up to three chains of calls, the shortest first, and `↵` goes to the call of the chosen step.

- **may call** marks a step through an interface or an overridden method: which function runs is decided when the program runs.
- *No chain of calls found* doesn't mean there is none. Flint then shows where the calls it knows end, for example at a function that is stored or passed on as a value; nobody can tell from there who calls it. It also says when it stopped at a limit.
- **✦ Explain with agent** puts the chain and the code of its functions in the chat draft. Nothing is sent until you send it.

**Semantic highlighting** (Settings ▸ Editor; on by default): once the language server is up, it refines the syntax colors, so a type, a function or a package is colored as one wherever it is used. The colors are those of your theme.

**Inlay hints** (Settings ▸ Editor, or "Toggle Inlay Hints" in the palette; off by default) show the server's hints inside the lines, small and muted: the names of parameters at a call's arguments, the types of variables that don't state one, the values of constants. They are not part of the text, so they are never copied or saved. Hover one that ends in `…` to read all of it.

**Code lenses** (Settings ▸ Editor; on by default) are what the server offers for a line, small and muted after its end, for example `run go generate` after a `//go:generate` comment. Click one to have the server do it; a lens that counts references opens their list. In [Restricted Mode](restricted-mode.md) they are shown but don't run.

Files on a [remote machine](../how-to/work-on-a-remote-machine.md) have completion, hover, go to declaration, find usages, Peek for both, formatting and diagnostics; the rest of this section works in files on this computer.

The status bar shows each server's state. If a server isn't installed, it shows the command to install it.

On any error or warning, **Fix with agent** sends the problem (file, position, severity, source, message and the surrounding lines) to the agent chat. **Fix all N in file** (`⌥⇧⌘L`) sends every problem in the file at once.

> **Note:** In [Restricted Mode](restricted-mode.md), rust-analyzer, the Python servers, every custom server and every server from an extension don't start, because they may run code from the folder. They start as soon as you trust the folder. Go and TypeScript / JavaScript start anyway.

### A language Flint doesn't know

For a language that isn't in the table, or a server you prefer over an extension's, add it in **Settings ▸ Language Servers ▸ Custom language servers**, or in `settings.json`:

```json
"customLanguageServers": [
  {
    "language": "elixir",
    "label": "Elixir",
    "extensions": [".ex", ".exs"],
    "filenames": ["mix.lock"],
    "command": "elixir-ls",
    "args": []
  }
]
```

- `command` is a name on your login shell's `PATH`, or an absolute path. Flint starts it directly, never through a shell. A relative path is refused, because it would run a file of the folder.
- The language's files get completion, hover, go to definition and diagnostics once the entry is saved, without restarting Flint.
- A custom server starts **only in trusted folders**, because Flint can't know what it runs.
- Flint's own languages always win for their file types and ids; to use another server for one of them, set it under that language above. A custom server wins over a server from an extension. Settings shows a note when an entry is partly or wholly not used, and an error when an entry is invalid.
- If the command isn't found, the status bar says which command and where to fix it.

## AI in the editor

- **Edit with Agent** (`⌘I`): type an instruction for the selection or the current line; the default agent's answer replaces it in place, and one `⌘Z` undoes it. See [Edit with Agent in the editor](ai-agents.md#edit-with-agent-in-the-editor).
- **Inline completions** (off by default): after a short typing pause, a local code model suggests the code at the cursor as faint ghost text. `Tab` accepts it (without a suggestion, `Tab` indents as usual); `Esc`, moving the cursor or typing something else dismisses it, and typing its next characters keeps the rest. Suggestions are not asked for with a selection, with several cursors, or in the middle of a word.
- **Edit predictions** (off by default): after you change something, a model predicts what you will change next in the lines around the cursor, from your last edits, and shows it as a small diff: old text struck through, new text highlighted. `Tab` takes it, and `⌘Z` takes it back. When the change is a few lines away, the cursor's line says where (`⇥ to line 42`); the first `Tab` goes there and the second takes it. With several changes, `Tab` moves on to the next one. `Esc`, moving the cursor or typing something else dismisses it.

To turn completions on, install [Ollama](https://ollama.com), pull a small fill-in-the-middle model (for example `ollama pull qwen2.5-coder:1.5b-base`), and tick **Suggest code as I type** in Settings ▸ AI in the Editor (or run "Toggle Inline Completions"). An OpenAI-compatible server with `/v1/completions` (llama.cpp, vLLM, LM Studio or a hosted one) works too. Plain `http` is allowed only for `localhost`; any other endpoint needs `https`, and secrets in the code are redacted before they are sent there. An API key, if the endpoint needs one, is kept in the macOS Keychain. While completions are on, the status bar shows **✦ Completions**, or **⚠ Completions** with the last error (for example "Ollama is not running") in its tooltip. See [Settings](../reference/settings.md#completions) for the options.

To turn predictions on, you need a model made for them: Zed's open-weights Zeta 2 ([zed-industries/zeta-2](https://huggingface.co/zed-industries/zeta-2) on Hugging Face), or one trained on its prompt format, on Ollama or an OpenAI-compatible server with `/v1/completions`. It has 8 billion parameters, so it wants a GPU or a recent Mac. Set the name your server has it under and tick **Predict my next edit** in Settings ▸ AI in the Editor (or run "Toggle Edit Predictions"). Other code models, Zeta 2.1 included, use other prompts and don't work here. The model gets the lines around the cursor and your last few edits in the same workspace folder, never files that hold credentials or their edits. For a server that isn't on this machine, secrets are redacted, and where the lines it would change hold one, nothing is sent. Predictions and completions can both be on (the first answer is shown), but two models at once need the memory for both. See [Settings](../reference/settings.md#predictions).

## Several folders in one window

You can attach more folders to the window, like "Attach project" in IntelliJ. The folders open in a window are its workspace.

- Add one with "Add Folder to Workspace…" (`⇧⌘O`, the File menu, or `⌥↵` / `＋` in Recent Folders).
- The file tree shows one section per folder; each has **Remove from Workspace**.
- `⌘P` and Search cover all folders. **Find in Folder** narrows the search to one.
- The Commit panel shows the repository of the active tab's folder, with a switcher that shows the number of changes per folder.
- New terminals and chats start in the active tab's folder. The `+` menu has a section for each folder.
- The run configuration selector follows the active tab's folder, and each folder remembers its own selection.
- **Fix with agent**, `⌘L` and test results go to the chat of the folder the file belongs to.
- Language servers and file watching run per folder.

The set of folders is restored the next time you open the main folder.

## Scratchpads

Scratchpads are persistent SQL consoles and notes (Markdown or plain text) that save automatically. They live in the Scratchpads view (`✎`) and are not part of any folder. `⌘N` opens a new SQL console. See [Databases](databases.md) for running queries.

## Command palette

`⇧⌘P` fuzzy-searches every command in Flint (navigation, workspace, projects, Git, GitHub, terminal, agents, run, profiling, databases, scratchpads). Each entry shows its category and shortcut, and recently used commands are listed first.

## Related

- [Preview and TODO list](preview-and-todo.md)
- [Keyboard shortcuts](../reference/keyboard-shortcuts.md)
