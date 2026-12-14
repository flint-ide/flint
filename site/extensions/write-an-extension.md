# Write an extension

This guide builds a small extension step by step: a command, a sidebar panel, a setting, a status bar item and a tool for agents. Every message is described in the [protocol reference](protocol.md).

An extension is a folder with two things:

- `flint-extension.json`, the **manifest**: who the extension is, the program Flint runs, what it adds to Flint and which permissions it needs.
- **A program** in any language. Flint starts it when it is first needed and talks to it with [JSON-RPC 2.0](https://www.jsonrpc.org/specification), one JSON message per line, over the program's standard input and output. Whatever the program writes to standard error goes to its log in **Settings ▸ Extensions**.

A complete example in Go, using only the standard library, is in Flint's repository: [`examples/extensions/stats`](https://github.com/flint-ide/flint/tree/main/examples/extensions/stats). It counts the files of the open folders by type and shows them as a tree, a sortable table and a chart in a tab. [`examples/extensions/todos`](https://github.com/flint-ide/flint/tree/main/examples/extensions/todos) marks TODO lines in the editor, with a quick fix.

## Start from the example

The smallest useful extension is [`examples/extensions/hello`](https://github.com/flint-ide/flint/tree/main/examples/extensions/hello): a manifest and one Go file of about 60 lines, standard library only. It has a panel with a list and a command that shows a message, and it declares the strict sandbox (`"sandbox": {}`). A test in Flint's repository builds and drives it, so it keeps working.

```sh
cp -r examples/extensions/hello my-extension     # from a checkout of Flint's repository
cd my-extension
go build -o hello .                              # the program the manifest's run.command names
```

Its manifest is the one in the next section, with `"command": "hello"` and `example.hello` as the id; change `id` (publisher and name), `name` and `publisher`, and rename every id it contributes to start with your new id. The rest of this guide explains each part, using a script in Python instead of Go; any language works the same way.

## 1. The manifest

Make a folder `hello` with this `flint-extension.json`:

```json
{
  "contract": 2,
  "id": "me.hello",
  "name": "Hello",
  "version": "0.1.0",
  "publisher": "Me",
  "description": "Says hello.",
  "run": { "command": "hello.py" },
  "contributes": {
    "commands": [{ "id": "me.hello.greet", "title": "Say Hello", "category": "Hello" }],
    "panels": [{ "id": "me.hello.list", "title": "Hello", "icon": "files", "order": 10, "view": "list" }]
  }
}
```

- `contract` is the version of the extension contract; this Flint speaks `2` (contract 1, which had webviews, is refused: see [What changed in contract 2](protocol.md#what-changed-in-contract-2)).
- `id` is `publisher.name` in lower-case letters, digits and dashes. Every id the extension contributes starts with it (`me.hello.greet`), so it can't collide with Flint's own or another extension's.
- `run.command` is a path inside the folder. Flint runs it directly, never through a shell or `PATH`, so a script needs a `#!` line and the executable bit.

## 2. The program

`hello.py` (make it executable with `chmod +x hello.py`):

```python
#!/usr/bin/env python3
import json, sys

def send(msg):
    sys.stdout.write(json.dumps(msg) + "\n")
    sys.stdout.flush()

def reply(id, result):
    send({"jsonrpc": "2.0", "id": id, "result": result})

for line in sys.stdin:
    msg = json.loads(line)
    method, id = msg.get("method"), msg.get("id")
    if method == "initialize":
        reply(id, {"contract": 2, "capabilities": {}})
    elif method == "view/resolve":
        reply(id, {"kind": "list", "items": [{"id": "1", "label": "Hello from Python", "icon": "files"}]})
    elif method == "command/execute":
        send({"jsonrpc": "2.0", "method": "window/showMessage", "params": {"type": "info", "message": "Hello!"}})
        reply(id, None)
    elif method == "shutdown":
        reply(id, None)
    elif id is not None:
        send({"jsonrpc": "2.0", "id": id, "error": {"code": -32601, "message": "method not found"}})
```

Rules worth knowing from the start:

- **Standard output carries only protocol messages.** A stray `print` there is a protocol error and Flint stops the process. Log to standard error.
- Answer every request (a message with an `id`), with a `result` or an `error`. Answer methods you don't know with error `-32601`.
- After `shutdown`, Flint closes your standard input; exit when it does.

## 3. Install and try it

Run **Install Extension from Folder…** from the command palette and pick the `hello` folder. Flint shows the confirmation and copies the folder to its extensions folder. Then:

- **Say Hello** is in the command palette (under *Hello*). Running it starts the program, sends `initialize`, then `command/execute`, and shows the toast.
- The **Hello** panel is on the activity bar. Opening it sends `view/resolve`.
- **Settings ▸ Extensions ▸ Show Log** shows when Flint started the program and everything it wrote to standard error.

### Test it from a folder

You don't need any catalog to try an extension:

1. Build the program next to the manifest (`go build -o hello .`).
2. Run `go run ./cmd/flint-extcheck <folder>` from a checkout of Flint's repository: it validates the manifest with the rules Flint uses, starts the program inside its sandbox and walks through the handshake, and prints what is wrong. CI of the extensions repository runs the same command.
3. In Flint, run **Install Extension from Folder…** (or `flint --install-extension <folder>` from a terminal) and read the confirmation: it is what your users will see, with your permissions.
4. After you rebuild, install the folder again (Flint replaces the old copy and keeps its settings) or click **Reload Installed** in Settings ▸ Extensions. **Show Log** on the extension's card shows what the program wrote to standard error.

After you change the program, reinstall the folder (Flint replaces the old copy), or edit the installed copy and click **Reload Installed** in Settings ▸ Extensions. Five idle minutes after its last request, Flint stops the program; the next use starts it again.

## 4. A tree, with actions

Change the panel's `view` to `tree` and return items with `hasChildren`. Flint asks for a node's children with `view/resolve` and `parent` when the user expands it:

```json
{ "kind": "tree", "items": [
  { "id": "greetings", "label": "Greetings", "hasChildren": true },
  { "id": "readme", "label": "README.md", "icon": "files",
    "command": { "id": "me.hello.open", "args": { "path": "/path/to/README.md" } },
    "actions": [{ "id": "open", "label": "Open" }] }
] }
```

- `command` runs when the item is clicked: Flint sends `command/execute` with its `args`. It must be one of your own commands.
- `actions` are the item's context menu: Flint sends `view/action` with the item and action ids.
- `icon` is a name from Flint's icon set (`files`, `search`, `branch`, `database`, `checkbox`, `terminal`, `sum`, `puzzle`, `dot`, `star`, `plus`, `alert`, `sparkles` and a few others); an unknown name shows no icon.
- When the content changes, send the `view/refresh` notification and Flint asks again.

When you already have the whole tree (one API call returns everything), send the children inline instead of waiting for `parent`, open the nodes that matter and mark their state:

```json
{ "kind": "tree", "items": [
  { "id": "payments", "label": "payments", "severity": "error", "badge": "1 problem", "expanded": true,
    "tooltip": "payments\nCrashLoopBackOff: api-7d9f",
    "children": [{ "id": "payments/api", "label": "api", "severity": "warning", "badge": "1/2" }],
    "actions": [{ "id": "logs", "label": "Logs", "inline": true },
                { "id": "restart", "label": "Restart", "separator": true, "danger": true }] }
] }
```

- `children` are the node's children (at most 8 levels; all items at all levels count towards the 5,000 of an answer); `expanded` opens a node the first time it is shown, after that the user's choice wins.
- `severity` (`info`, `ok`, `warning`, `error`) colors the icon (a `dot` when there is none) and `badge` (≤ 40 characters) is a pill at the end of the row. Tooltips keep their line breaks.
- In `actions`, `separator` draws a line before an entry, `danger` draws it as destructive (Flint asks nothing: ask with `window/showMessageRequest` before you delete), and `inline` also shows it as a button on the row (2 at most).

### Above the content: a toolbar and banners

Any panel or tab can put controls above its content and up to 3 notices between them and the content:

```json
{ "kind": "tree", "items": [ … ],
  "toolbar": [
    { "id": "namespace", "type": "select", "label": "Namespace", "value": "default",
      "options": [{ "value": "default" }, { "value": "payments" }] },
    { "id": "new", "type": "button", "label": "New", "icon": "plus" },
    { "id": "filter", "type": "filter", "label": "Filter" }
  ],
  "banners": [{ "severity": "warning", "text": "Signed out.", "actions": [{ "id": "signin", "label": "Sign In" }] }] }
```

- A `select`, `choice` or `text` control sends `view/action` with `item: ""`, the control's id as `action` and the new `value`; Flint resolves the view again after you answer, so answer from the new value. A `button` and a banner's action send `view/action` with `item: ""` and their id.
- A `filter` never reaches you: Flint filters the loaded items by their label itself.
- If your data is slow, answer `view/resolve` from what you have with a banner `{ "text": "Loading…", "busy": true }` and send `view/refresh` when the data is there ([Slow sources](protocol.md#slow-sources)). `view/resolve` has 5 seconds.

A panel can also be a table, a form or a chart: see [Tables, forms and charts](#13-tables-forms-and-charts).

## 5. A setting

Add a settings schema to `contributes`:

```json
"settings": {
  "title": "Hello",
  "properties": {
    "name": { "type": "string", "default": "world", "maxLength": 40, "description": "Who to greet." },
    "times": { "type": "integer", "minimum": 1, "maximum": 5, "default": 1 }
  }
}
```

Flint adds a **Hello** page to Settings with a field for each property, checks values before saving them, and keeps them in `settings.json` under `extensions` → `me.hello`. Your program receives them in `initialize` (`settings`, with every default filled in) and again in the `settings/changed` notification whenever the user changes one.

## 6. A status bar item

Declare it, then set its text whenever you like:

```json
"statusItems": [{ "id": "me.hello.count", "order": 10 }]
```

```json
{ "jsonrpc": "2.0", "method": "status/update",
  "params": { "id": "me.hello.count", "text": "3 greetings", "tooltip": "Click to greet", "command": "me.hello.greet" } }
```

The item is hidden until its first `status/update`. Text is cut at 40 characters.

## 7. A tool for agents

Agents that Flint starts (Claude Code, Codex, custom ACP agents) can call your tool through Flint's MCP server:

```json
"agentTools": [{
  "name": "greeting",
  "title": "Greeting",
  "description": "A greeting for a person.",
  "inputSchema": { "type": "object", "properties": { "who": { "type": "string" } } }
}]
```

The agent sees it as `hello_greeting` (your id's name part, then the tool's name). A call arrives as `agentTool/call` with the tool's `name`, the agent's workspace folder (`root`) and the `arguments`; answer with `{ "text": "…" }`. Tools are read-only by default: return information, don't change things. A tool that does change something declares `"acts": true`, and Flint asks the user before each call.

## 8. Ask Flint for more

Requests your program can send to Flint, each needing a permission declared in the manifest's `permissions`:

| Request | Permission | What it does |
|---|---|---|
| `workspace/readFile` | `workspace.read` | Reads a file in a trusted workspace folder |
| `window/openFile` | `workspace.read` | Opens a file in Flint's editor |
| `secrets/get`, `secrets/set`, `secrets/delete` | `secrets` | Keeps a token or password in the system keychain |
| `agent/ask` | `agent.ask` | Writes a draft in the agent chat for the user to send |
| `window/openUrl` | none | Opens an `http(s)` link in the browser (Flint asks the user the first time per site) |
| `window/openTerminal` | `terminal` | Opens a terminal tab in a trusted workspace folder that runs a command you give |

Your program also gets a private folder for its own data in `FLINT_EXTENSION_DATA`, and the variables of the user's environment it names in the manifest's `run.env` (for example `["KUBECONFIG"]`). An extension can't show its own HTML: everything it shows is a view Flint draws (the [`notes`](https://github.com/flint-ide/flint/tree/main/examples/extensions/notes) example is a list with a toolbar and a form tab that saves).

A request without its permission fails with error `-32001`. The user sees the permissions when installing, so ask only for what you need. If your program talks to the network, declare `network:<host>` so users know where; Flint shows the hosts but can't limit the program to them.

## 9. Marks in the editor

A linter, a coverage tool or an issue tracker marks lines in open files. Declare a **decoration set** and the files it is for; it needs the `workspace.read` permission:

```json
"permissions": ["workspace.read"],
"contributes": {
  "decorationSets": [{ "id": "me.hello.todos", "title": "TODO Marks", "globs": ["*"], "unsavedText": true }]
}
```

`languages` (`go`, `typescript`, `python`, `rust`, or an extension's language), `extensions` (`.md`) and `globs` (patterns for the file's name) say which files; `"default": false` leaves the set off until the user turns it on in Settings ▸ Extensions.

When a matching file in a trusted folder is opened in an editor, Flint starts your program and sends `editor/opened`, then `editor/changed` (at most every 300 ms while the user types) and `editor/closed`:

```json
{ "jsonrpc": "2.0", "method": "editor/opened",
  "params": { "path": "/path/to/main.go", "language": "go", "version": 1, "sets": ["me.hello.todos"], "text": "…" } }
```

`text` is there because the set says `unsavedText` (the install dialog tells the user); without it, read the saved file with `workspace/readFile`. Answer with the set's decorations for that version of the document:

```json
{ "jsonrpc": "2.0", "method": "editor/setDecorations", "params": {
  "set": "me.hello.todos", "path": "/path/to/main.go", "version": 1, "decorations": [
    { "kind": "diagnostic", "line": 3, "from": 3, "to": 7, "severity": "info", "message": "To do: tidy up",
      "actions": [{ "id": "remove", "label": "Remove TODO marker" }] }
  ] } }
```

- Kinds are `diagnostic` (underline, gutter marker, message on hover), `gutter` (a marker with a hover), `inline` (dim text after the line, clickable with a `command`) and `highlight` (a background). Colors come from `severity` (`info`, `ok`, `warning`, `error`).
- Lines are 1-based; columns count UTF-16 code units, as in LSP.
- Always send the `version` you computed for: Flint drops a publish for a version the editor has moved past, and moves what is shown with the user's edits until your next publish.
- When the user picks an action, Flint sends the `editor/action` request with the set, path, version, action id and the decoration's current place. Answer `{ "edits": [{ "line": 3, "from": 3, "to": 9, "text": "" }] }`; Flint applies the edits as one undo step, and only if the document is still at that version. An action with a `command` runs that command instead.
- While a document you decorate is open your program is not stopped for being idle. If it stops or crashes, its decorations are removed.

The complete example is [`todos`](https://github.com/flint-ide/flint/tree/main/examples/extensions/todos); every field and limit is in the [protocol reference](protocol.md#editor-decorations).

## 10. Declare a sandbox

Add `"sandbox": {}` to `run` and Flint confines your program with the operating system's sandbox (Landlock and seccomp on Linux, `sandbox-exec` on macOS): it can read its own folder and the system's files, write only `FLINT_EXTENSION_DATA` and its own `TMPDIR`, open no socket and start no other program. Without the object the program runs unconfined, Flint tells the user "Not sandboxed" when installing and in Settings, and users who turned on **Only run sandboxed extensions** can't run it.

```json
"run": { "command": "hello.py", "sandbox": {} }
```

Then say what your program needs beyond that, and nothing more; the install dialog lists it:

| It… | Declare |
|---|---|
| reads the workspace folders' files itself | the `workspace.read` permission |
| calls a web API | `"network": true`, or the `network:<host>` permission |
| reads a tool's configuration | `"read": ["~/.config/tool", "${env:TOOL_CONFIG}"]` (the variable must be in `run.env`) |
| keeps a cache outside its data folder | `"write": ["~/.cache/tool"]` |
| talks to Docker or another local service | `"localSockets": true` |
| runs command-line tools | `"exec": true`; they run in the same sandbox, so they need the same paths and network |

For example, an extension that drives the Docker CLI and Engine API:

```json
"run": {
  "command": "docker-ext",
  "env": ["DOCKER_HOST", "DOCKER_CONFIG", "DOCKER_CERT_PATH"],
  "sandbox": {
    "read": ["~/.docker", "${env:DOCKER_CONFIG}", "${env:DOCKER_CERT_PATH}"],
    "network": true, "localSockets": true, "exec": true
  }
}
```

An extension that can't be described this way, typically one that runs tools with credential plugins that read and write all over the home folder, declares `"sandbox": { "mode": "none" }`. It runs as before, and Flint shows "Not sandboxed (declared by the extension)", which is more honest than no declaration.

Things that surprise a program in the strict profile: its own folder is read-only (write to `FLINT_EXTENSION_DATA`); `~` is unreadable, so libraries that keep caches there fail unless you point them at `TMPDIR` or the data folder; a script whose interpreter is a wrapper that starts another program (a version manager's shim) needs `exec`; an interpreter installed in the home folder needs its folder in `read`. All the rules are in the [protocol reference](protocol.md#runsandbox). `flint-extcheck` (below) runs your program inside its sandbox and prints what it was allowed.

## 11. A color theme

A theme is data, so it needs no program: an extension with only `themes` (and settings) leaves out `run` and never runs code.

```json
"themes": [{
  "id": "me.hello.dusk",
  "label": "Dusk",
  "base": "dark",
  "colors": { "--bg-editor": "#1e1f29", "--fg": "#e3e3ea", "--accent": "#ff9e64", "--syn-keyword": "#bb9af7" },
  "terminal": { "background": "#1e1f29", "red": "#f7768e", "green": "#9ece6a", "brightBlue": "#7aa2f7" }
}]
```

`colors` takes the CSS variables of a custom theme and `terminal` the terminal colors (`background`, `foreground`, `cursor`, `cursorAccent`, `selectionBackground`, the 16 ANSI colors); see [customTheme](../reference/settings.md#customtheme) for the full lists. Values are hex colors. Any other name or value refuses the whole manifest, with the reason shown in Settings ▸ Extensions. The user picks a theme under Settings ▸ Appearance ▸ Color theme, or with **Use …** on your extension; Flint copies it into their custom theme.

## 12. A programming language

An extension can teach Flint a language it doesn't know: which files are in it, its comments, its language server and its syntax highlighting. Like a theme this is data, so a language-only extension needs no program of its own.

```json
"languages": [{
  "id": "ruby",
  "label": "Ruby",
  "extensions": [".rb", ".rake"],
  "filenames": ["Gemfile", "Rakefile"],
  "lineComment": "#",
  "blockComment": ["=begin", "=end"],
  "server": {
    "candidates": [["ruby-lsp"], ["solargraph", "stdio"]],
    "install": "gem install ruby-lsp"
  },
  "grammar": { "states": {
    "start": [
      { "regex": "#.*", "token": "comment" },
      { "regex": "\"", "token": "string", "push": "string" },
      { "regex": "\\b(?:def|end|class|module|if|elsif|else|unless|do|return)\\b", "token": "keyword" },
      { "regex": "\\d+(?:\\.\\d+)?", "token": "number" }
    ],
    "string": [
      { "regex": "\\\\.", "token": "string" },
      { "regex": "\"", "token": "string", "pop": true },
      { "regex": "[^\"\\\\]+", "token": "string" }
    ]
  } }
}]
```

- **`id`** names the language (lower-case) and is the LSP `languageId` unless `languageId` says otherwise. **`extensions`** (with the dot) and **`filenames`** (exact names) pick its files.
- **`lineComment`** and **`blockComment`** drive **Toggle Comment**.
- **`server`**: Flint's own LSP client runs the first candidate it finds: completion, hover, go to definition, references and diagnostics, as for the built-in languages. A candidate's program is a name looked up on `PATH`, or a path inside your extension's folder starting with `./`. **`install`** is shown when none is installed. A server from an extension starts only in [trusted folders](../guides/restricted-mode.md), and the install confirmation lists it.
- **`grammar`**: CodeMirror's simple mode as data. States hold rules tried in order. Each rule has a `regex` (JavaScript syntax, at most 500 characters) and a `token`. It can also `push` a state, `pop` back, switch to a state with `next`, or match only at the start of a line with `sol`. Tokens: `keyword`, `atom`, `number`, `def`, `variable`, `variable-2`, `variable-3`, `type`, `builtin`, `string`, `string-2`, `comment`, `meta`, `operator`, `punctuation`, `bracket`, `tag`, `attribute`, `property`, `qualifier`, `header`, `link`, `error`, `invalidchar`. A regex that repeats a repeated group (`(a+)+`) is refused, because it can freeze the editor. One that matches an empty string, or doesn't compile, turns highlighting off for the language.

Flint's own languages (Go, TypeScript and JavaScript, Python, Rust, and the formats it highlights) always win: an extension can't take over their files. Every other language is meant to come from an extension, and a language server the user set in Settings ▸ Language Servers ▸ Custom language servers wins over an extension's for the same id or file types. Once your extension is in the [catalog](https://github.com/flint-ide/extensions), Flint suggests it when someone opens a file of one of your language's types and no language serves it; the suggestion opens your extension in Settings ▸ Extensions, and the install asks for its permissions as always.

## 13. A debugger and a test runner

An extension can debug and test files of a language: yours from section 10, or another one, such as Python. Both are data that name programs to run, so they need no program of their own either.

```json
"debuggers": [{
  "type": "ruby-rdbg",
  "label": "Ruby (rdbg)",
  "languages": ["ruby"],
  "adapter": {
    "candidates": [["rdbg", "--open", "--command"], ["./bin/adapter"]],
    "install": "gem install debug"
  },
  "launch": { "type": "rdbg", "request": "launch", "script": "${file}", "cwd": "${workspaceFolder}" }
}],
"testRunners": [{
  "id": "rspec",
  "label": "RSpec",
  "languages": ["ruby"],
  "command": ["bundle", "exec", "rspec", "${file}"],
  "format": "plain"
}]
```

- **`debuggers`**: a debug adapter that speaks the [Debug Adapter Protocol](https://microsoft.github.io/debug-adapter-protocol/) on its standard input and output. Flint runs the first of the **`adapter.candidates`** it finds (a name on `PATH`, or a `./` path inside your extension's folder, as for language servers) and shows **`install`** when none is installed. It sends `initialize` with `type` as the adapter id, then `launch` with **`launch`** as its arguments, then the breakpoints and `configurationDone`. **`launch`** is a JSON object of at most 16 KiB. Flint's debugger works as it does for Go: breakpoints, stepping, the call stack, variables and the debug console.
- **`testRunners`**: **`command`** is the program and its arguments. Flint runs it in the workspace folder, without a shell. **`format`** is `tap` (Flint reads the results of each test from [TAP](https://testanything.org/) on standard output) or `plain` (only the exit code counts: 0 passed).
- **Variables** in launch strings and command arguments: `${file}` (the file's absolute path), `${fileBasename}`, `${fileDirname}` and `${workspaceFolder}` (the workspace folder). In a command, an argument that is exactly `${tests}` becomes the names of the tests to run, one argument each, or nothing when the whole file runs (a TAP runner's results can be run again one by one). Any other `${…}` refuses the manifest.
- **`languages`** are language ids, the `id` of a language from section 10 or one of Flint's own (`python`, `rust`). Flint debugs Go and runs Go and JavaScript/TypeScript tests itself, so a debugger for `go`, or a test runner for `go` or `typescript`, is ignored. When two extensions offer one for the same language, the first by extension id is used.

The user runs them with **Debug File** and **Run Tests in File** in the command palette, the run configuration menu in the toolbar, or a file's context menu in the sidebar. Both run the folder's code, so they start only in [trusted folders](../guides/restricted-mode.md), and the install confirmation lists the programs they start.

## 13. Tables, forms and charts

A panel's `view` can also be `table`, `form` or `chart`, and so can a tab view (`contributes.tabViews`), which opens in the editor area where there is more room. Flint draws them with its own components, in the user's theme, from the answer to `view/resolve`. You send data, never markup or colors: text is shown as text.

**A table** has typed columns and rows with an id. The user sorts it by clicking a column header; Flint does that itself, so send numbers and dates as values, not as formatted text:

```json
{ "kind": "table",
  "columns": [{ "id": "type", "title": "Type" },
              { "id": "files", "title": "Files", "type": "number" },
              { "id": "changed", "title": "Changed", "type": "date" },
              { "id": "share", "title": "Share", "type": "badge", "badges": { "large": "warning", "small": "info" } }],
  "rows": [{ "id": "type:.go", "cells": { "type": ".go", "files": 212, "changed": "2026-11-01T09:30:00Z", "share": "large" },
             "command": { "id": "me.hello.open", "args": { "path": "/path/to/main.go" } },
             "actions": [{ "id": "open", "label": "Open Largest File" }] }],
  "sort": { "column": "files", "descending": true } }
```

- `command` runs on Enter or a double click; `actions` are the row's context menu (right click, or `Shift+F10`), sent as `view/action` with the row's id as `item`.
- A `badge` column shows its values as labels colored by severity (`info`, `ok`, `warning`, `error`).
- Flint shows 5,000 rows. Send fewer: sort and cut on your side when you have more.

**A form** has fields with the keywords of a [setting](#5-a-setting), and a submit button:

```json
{ "kind": "form", "submit": "Sign In",
  "fields": [{ "id": "site", "type": "string", "format": "hostname", "title": "Site", "required": true, "value": "acme.example" },
             { "id": "token", "type": "string", "title": "API token", "secret": true, "required": true },
             { "id": "remember", "type": "boolean", "title": "Stay signed in", "default": true }] }
```

When the user submits, Flint checks every value against its field and sends you `form/submit` only when all of them pass:

```json
{ "jsonrpc": "2.0", "id": 11, "method": "form/submit",
  "params": { "view": "me.hello.signin", "values": { "site": "acme.example", "token": "…", "remember": true } } }
```

Answer `{}` to accept, or `{ "errors": { "token": "was rejected by the server" }, "error": "Not signed in." }`: the messages appear under the fields and above the button. A `secret` field is a password field that always starts empty: Flint never shows a value in it, sends what the user typed with the submit only and keeps it nowhere. Store it with `secrets/set` (permission `secrets`), never in a file or a setting.

A form in a tab can be an editor: a `multiline` field holds up to 262,144 characters (`maxLength`), `"save": true` lets the user submit with ⌘S / Ctrl+S, and the tab shows an unsaved dot while a value differs from what you sent. The [`notes`](https://github.com/flint-ide/flint/tree/main/examples/extensions/notes) example does this.

**A chart** is a `line`, `bar` or `area` chart of up to 10 series of 2,000 points, each point `[x, y]`:

```json
{ "kind": "chart", "type": "bar", "title": "Files by type",
  "x": { "type": "category", "label": "File type" }, "y": { "label": "Files", "min": 0 },
  "series": [{ "id": "files", "label": "Files", "points": [[".go", 212], [".md", 40], [".json", 9]] }] }
```

`x.type` is `category`, `number` or `date` (ISO 8601). Colors come from the theme, one per series.

**A tab view** is declared in the manifest and opened by you, for example from a command:

```json
"tabViews": [{ "id": "me.hello.chart", "title": "Files by Type", "icon": "sum", "view": "chart", "restore": true }]
```

```json
{ "jsonrpc": "2.0", "id": 3, "method": "window/openTab", "params": { "view": "me.hello.chart", "key": "files", "title": "Files by Type" } }
```

Flint opens the tab (or focuses the one with that key) and sends `view/resolve` with `view`, `key` and the tab's `data`; the key is how one view shows different things in different tabs. A `"title"` in your answer renames the tab (for example after the user renamed what it shows). `view/refresh` with a `key` reloads one tab, without it every tab of the view. With `restore`, the tab comes back with the session and is resolved when it is first shown, so answer `view/resolve` for any key, with a `message` view when the key means nothing any more.

Any of these may answer `{ "kind": "message", "text": "…", "actions": […] }` instead, for empty and sign-in states. `initialize`'s `capabilities.views`, `capabilities.charts` and `capabilities.viewFeatures` list what the running Flint draws. Every field and limit is in the [protocol reference](protocol.md#table-views); the [`stats`](https://github.com/flint-ide/flint/tree/main/examples/extensions/stats) example has a table panel and a chart tab.
## Publish your extension

Three ways, from the widest to the narrowest. In every one, users get the same checks: Flint validates the manifest, shows the permissions and the sandbox before it installs anything, and asks for confirmation each time.

### In flint-ide/extensions

Flint installs prebuilt extensions from a signed [index](index-format.md) that the [flint-ide/extensions](https://github.com/flint-ide/extensions) repository publishes. There is no upload and no account: an extension gets into the index by being in that repository.

1. Open a pull request there that adds your extension's folder (the manifest, a `README.md`, and for a program its source as a Go module). CI checks it with `flint-extcheck`.
2. Once it is merged, the repository's release workflow builds every program for `darwin-arm64`, `darwin-amd64`, `linux-amd64` and `linux-arm64`, packs each extension, writes `index.json` with `flint-extindex` and signs it. Users see your extension after their next **Browse Extensions** or **Check for Updates**.
3. To publish an update, raise `version` in the manifest in a pull request. Flint offers **Update to x.y.z…** only for a higher version, and its confirmation lists every permission and agent tool the update adds, so add only what you need.

### In your own catalog

A team or a person can publish extensions without Flint's repository, in a catalog users add next to the default one. There are two kinds:

- **A GitHub repository** laid out like flint-ide/extensions: one top-level folder per extension, each with its `flint-extension.json` (and a `go.mod` and sources for a Go program). Users need `git`, and Go for Go programs, because Flint builds them on their machine. Push the folder and you are published; a private repository works for whoever can clone it.
- **A signed index**: prebuilt archives and one `index.json`, served over `https`. Users need nothing installed. With the Go toolchain, from a checkout of Flint's repository:

  ```sh
  go run ./cmd/flint-extindex keygen        # prints a public key and a secret key; keep the secret one private
  # build each program for every platform you support, then pack them:
  go run ./cmd/flint-extindex build -out dist -base-url https://extensions.acme.dev/v1 \
      linux-amd64=build/linux-amd64/hello darwin-arm64=build/darwin-arm64/hello
  FLINT_EXTINDEX_KEY=<secret key> go run ./cmd/flint-extindex sign dist/index.json
  go run ./cmd/flint-extindex verify -key <public key> -archives dist dist/index.json
  ```

  Each `<platform>=` folder holds the manifest and the built program for that platform (an extension without a program is a plain folder). Upload everything in `dist/` to the address you gave as `-base-url`; the index is then at `https://extensions.acme.dev/v1/index.json` and its signature next to it. Details of the format are in [The extension index](index-format.md).

An extension id can belong to only one catalog from Flint's point of view. **A source can't take an id of Flint's catalog, and ids with the publisher `flint.` are Flint's own.** Pick your own publisher (`acme.jira`). If two sources offer one id, the one listed first in the user's settings wins and the other is shown as refused; the user can uninstall and install from the other. Flint never replaces an extension with one from another source without the user uninstalling it first.

### As a folder

Hand out the folder (**Install from Folder…**, or `flint --install-extension <folder>`).

## How users add your catalog

In **Settings ▸ Extensions ▸ Sources**, click **Add Source…**, choose **GitHub repository** (`acme/flint-extensions`) or **Signed index** (the address of `index.json`, and the public key `keygen` printed), and give it a name. Or add it to `settings.json`:

```json
"extensions": {
  "sources": [
    { "repo": "acme/flint-extensions", "name": "Acme" },
    { "index": "https://extensions.acme.dev/v1/index.json", "publicKey": "3q2+7w…=", "name": "Acme (prebuilt)" }
  ]
}
```

Then **Refresh** shows the source's extensions, each marked with the source's name. The first time a user installs from a source, Flint asks whether to trust it, once per source (a different public key asks again). After that each install still shows the usual confirmation, with the source in its first line. The address must be `https` without a user name, password, query string or fragment; GitHub repositories are written `owner/repo` and nothing else. Details: [Extensions ▸ From another source](../guides/extensions.md#from-another-source).

## Checklist before you share an extension

- The manifest has `"contract": 2`, a `publisher.name` id, `name` and a `major.minor.patch` version.
- The program starts in under 10 seconds and answers `initialize`; `view/resolve` answers in under 5 seconds; other requests in under 30 (agent tools: 120).
- Nothing but protocol messages on standard output; one message is at most 4 MiB.
- The program exits when its standard input closes.
- `run.sandbox` is declared: `{}` if the program only needs its own folder, its data folder and Flint; otherwise the paths, `network`, `localSockets` and `exec` it needs; `"mode": "none"` only when it can't work confined.
- Build the program for both macOS and Linux if you can, using `run.darwin` and `run.linux` for separate binaries.
- Run the contract checker from a Flint checkout: `go run ./cmd/flint-extcheck path/to/hello`. It checks the manifest with Flint's own code, then starts the program (in its sandbox, on a system that has one), sends `initialize`, resolves every panel and tab view (a view Flint can't draw, or anything Flint has to cut or leave out of it, fails the check), sends every toolbar `select`, `choice` and `text` its own value (never presses a button), submits every form with the values it shows and lists the agent tools. It prints the sandbox the program ran in, and a wrong `run.sandbox` fails the check. The [flint-ide/extensions](https://github.com/flint-ide/extensions) repository runs it in CI; a Go extension there is built by Flint on the user's machine when they install it from Settings ▸ Extensions.
