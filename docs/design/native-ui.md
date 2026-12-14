# Native UI: Flint's window in Gio, one area at a time

Status: built, and the cut-over is done: the native window is Flint's only window. Every build but `-tags headless` is the Gio build (no `gio` tag any more), and Wails, the React web UI (`frontend/`), its bindings and the server build were deleted. The areas were ported against this document from the web UI's code, which the areas table names; that code is in the repository's history before the cut-over. This document stays the contract for the window. Where the code and this text disagree, fix one of them in the same change.

Background: [ui-host.md](ui-host.md) (the `uiHost` seam and the Gio host it introduced) and [nativeui/README.md](../../nativeui/README.md) (the widgets).

## The architecture

```
package main (!headless)                        module flint/nativeui
───────────────────────────────                 ─────────────────────
gio_main.go     window loop                     shell/        the frame, registries, bus, keymap
gio_host.go     uiHost: Emit → decode → Bus     shell/shelltest  a shell without a window, for tests
gio_events.go   decoder registry                files/        Files panel, file tabs, folders
gio_shell.go    builds the shell, installs      terminals/    terminal tabs
                areas, menu → commands, quit    extensions/   extension panels
gio_<area>.go   one adapter per area ─────────► <area>/       one package per area
```

### Rules

1. **An area is a package `nativeui/<area>`** that knows nothing of package `main`. It declares a narrow `Backend` interface (the methods of the bound APIs it calls, with the same names and signatures where the types allow) and the event types it takes from the bus. It uses Flint's `internal/...` types directly. It exports `Install(s *shell.Shell, b Backend) *Area` and, if it has first work to do, `(*Area).Start()`.
2. **A thin adapter `gio_<area>.go` in package main** (build tag `!headless`). It implements the area's `Backend` on the bound APIs (`App.services`, found with `gioService[T]`), registers the area with `registerGioArea`, and registers the decoders of the events the area takes (`gioEvent`, `gioEventNoData`). It does all of this in its `init`. It holds no UI logic. Converting types is its only work.
3. **Types that live only in main are mirrored, not moved.** The area declares the struct it needs (`terminals.Output{ID, Data}` for main's `TermData`), and the adapter converts. Moving a type out of main would change the path of its generated binding (`frontend/bindings/flint/...`), and with it the frontend's imports, which could not change before the cut-over. Types already in `internal/...` (`terminal.Info`, `host.RefreshEvent`, `extensions.InstallRequest`, `workspace.Entry`) are used as they are; an area may alias them (`extensions.Refresh = host.RefreshEvent`). With Wails gone there are no bindings, and mirrored types can be replaced by moved ones.
4. **One file per area in main, one package per area in nativeui.** Two areas never edit the same file. The shared files (`gio_shell.go`, `gio_events.go`, `gio_host.go`, `nativeui/shell`) change only for something every area needs: say so in the pull request.
5. **Nothing blocks the frame loop.** Every backend call goes through `shell.Go(s, work, done)`: `work` runs on its own goroutine, and `done` runs on the UI goroutine. Alternatively, use a goroutine that ends in `s.Post`. The only exception is a call that is one cheap local read, such as `ListDir` when a folder is expanded, as before.
6. **Behaviour came from the web UI's code** (in the history before the cut-over), named in the area's doc comment. If it is not clear, or the native window does it differently, write it in [Open points](#open-points), not in code.
7. **The headless build links no window.** Every file of the window is `!headless` (`TestHeadlessLinksNoGUI`). Until the cut-over this rule was: the default, server, headless and production builds don't change, every Gio file is `gio && !headless`, and `frontend/` is not touched.

### Events

`App.emit` calls `gioHost.Emit(name, data...)` with the names and payloads the web UI gets. This follows the "Typed events" item of ui-host.md.

1. **Decode once, in main.** `gioEvent[T](name, conv func(T) any)` registers a decoder for `name` whose first value is a `T` (or a `*T`). `conv` returns the value to publish, or `nil` to drop it. `gioEventNoData(name, v)` is for events whose payload isn't read. Registering a name twice panics. Unknown names, payloads of the wrong type, and events that no area subscribed to are each logged once with `FLINT_GIO_DEBUG=1`. An unhandled `menu:*` event shows the toast "Not in the native window yet (…)".
2. **Publish on the shell's bus**, `shell.Bus`, keyed by the value's dynamic type:
   - `shell.Subscribe[T](bus, func(T)) (cancel func())` runs the handler on the UI goroutine. One `Post` per publish keeps FIFO order.
   - `shell.SubscribeDirect[T]` runs it on the publishing goroutine. It is only for hot paths that write into something safe for concurrent use; terminal output into the `vt.Screen` is the one case.
   - `bus.Publish(v) bool` reports whether anyone subscribed.
   - `bus.Subscribed(v)`.
3. **Areas talk to each other through the bus or commands, never by importing each other.**
   - A request is an event type owned by the area that serves it. For example, `files.OpenFileRequest{Path, Line}` comes from `extensions:openFile`, and the git area publishes the same type to open a file.
   - Shared facts are shell types, for example `shell.WorkspaceChanged{Workspace{Roots, Trusted}}`.
   - `s.Commands.Run("terminal.new")` runs another area's command.
4. **Areas that work inside a file editor** (language server, git blame and change marks, breakpoints, inline suggestions) subscribe to the files area's `files.EditorOpened{Path, Editor}`, `files.Edited`, `files.Saved{Path, Text}` and `files.EditorClosed{Path}`. Each sets only the `editor.Hooks` fields it owns and calls the editor only on the UI goroutine.

### Contributing UI: the shell's registries

All of these are on the UI goroutine unless marked *any goroutine*.

| Registry | API |
|---|---|
| Side panels (activity bar) | `s.AddPanel(shell.SidePanel{ID, Title, Icon, Order, Content, When, Badge, ShortcutCommand, Command *PanelCommand, NoCommand}) (remove, error)`. It also registers `view.<id>` "Show <Title>" (category View). Also `ShowPanel(id)`, `FocusPanel(id)`, `ToggleSidebar()`, `ActivePanel()`, `Panels()`. The orders are the web UI's: files 10, agents 12, tasks 14, search 20, git 30, usage 37, pulls 40, scratch 60, extensions 1000+. The fallback panel is `files`. |
| Editor tabs | `s.RegisterTabKind(shell.TabKind{ID, Icon, Menu func(tabID) []MenuItem, AskBeforeQuit}) (remove, error)`. `s.OpenTab(shell.Tab{ID, Kind, Title, Tip, Status, Path, Dirty, Dimmed, Content})` opens a tab after the active one; `AddTab` opens it in the background. Also `Tab`, `Tabs`, `TabsOfKind`, `ActiveTab`, `ActivateTab`, `SetTabTitle/Dirty/Dimmed/Status`, `HideTab`, `ShowTab`, `RequestCloseTab`, `CloseTab`, `BackHistory`, `GoBack`, `SaveActive`, and `AddNewTabItems(order, func() []MenuItem)` for the "+" menu. A tab's `Content` implements `Layout(gtx)`. It can also implement `TabCloser`, `TabDisposer`, `Activator`, `Focuser`, `FocusScoper` and `Saver`. |
| Status bar, title bar | `s.AddStatusItem(shell.BarItem{ID, Side, Order, Text, Icon, Color, Tooltip, OnClick}) (remove)`, `s.AddTitleItem(...)`. The active tab's `Status` (or `Title`) is on the left of the status bar. |
| Commands | `s.Commands.Register(shell.Command{ID, Title, Category, Keys, IgnoredIn, HintKeys, Keywords, When, Run}) (unregister)` (*any goroutine*). A command with no keys gets the web UI's default for its id (`DefaultKeys`), and the latest registration wins a chord. Also `RegisterAll`, `Get`, `List`, `Run(id)`, `SetKeyOverrides(map)` (Settings ▸ Keymap), `EffectiveKeys`, `ShownKeys`, `s.KeyHint(id)`. |
| Palette and pickers | The command palette is `app.commandPalette`, ⇧⌘P / Ctrl+Shift+P. It ranks with `shell.Rank` (a port of `commandSearch.ts`) and puts recent commands first. `s.OpenPicker(shell.Picker{Placeholder, Empty, Query func(q, reply func([]PickItem))})` is the hook for quick open, recent folders and branches; a stale reply is dropped. `shell.Fuzzy(q, text)` returns the score and the positions to draw bold. |
| Overlays | `s.Toast(msg, kind)` (*any goroutine*); `s.Toasts()` lists them for tests. `s.OpenMenu([]MenuItem)` opens a context menu at the pointer. `s.Confirm(message, label, done)` is the web UI's `confirmAction`. `s.Dialogs.Ask/Show` waits off the UI goroutine. `s.Tooltip(text)`. `s.CopyText` (*any goroutine*). |
| Welcome, quit | `s.Welcome()` holds the folder hooks; `AddAction(WelcomeAction{...})`. `s.BeforeQuit(ctx, quit, cancel)` names the dirty tabs of `AskBeforeQuit` kinds. |
| Workspace | `s.SetWorkspace(shell.Workspace{Roots, Trusted})` (the files area calls it) publishes `WorkspaceChanged`. Also `s.Workspace()`, `s.ActiveRoot()`, `shell.RootOf`, `RootLabels`, `DisplayPath`. |
| Drawing | `s.Theme`, `s.Mat` (a material theme at the UI size), `s.UIShaper`, `s.MonoShaper`, `s.MonoFace`, `s.Glyphs` (one per window), `s.Color("--var")`, `s.Label`, `s.Caption`, `s.DrawIcon(gtx, name, size, colorVar)`, `shell.Card`, `shell.Fill`. |

### Keys

The keymap is the web UI's table as data (`shell/keymap.go`, from `commands/appCommands.ts` and the other sources). It has three parts:

- `DefaultKeys(mac)`, with three ids that differ by platform: `run.selected`, `run.context` and `debug.selected`
- `DefaultHintKeys`: shortcuts a widget handles itself, shown but never dispatched
- `DefaultIgnoredIn`: the web UI's `keysIgnoredIn`, for example Mod+B in an editor

`Mod` is ⌘ on macOS and Ctrl elsewhere.

The dispatcher asks Gio for exactly the chords of the commands available now, first in the frame, so no widget sees them. A chord the focused widget owns is left to it:

- `IgnoredIn` with the scope reported by the active tab's `FocusScoper`
- `TerminalOwnsKey`: on Linux and Windows a terminal keeps Ctrl+letter, [, ] and \ (except J), and Ctrl+Shift+C and Ctrl+Shift+V

## What moved from gio_window.go

`gio_window.go` and `gio_dialog.go` are deleted. `gio_commands.go` keeps only `menuCommands`.

| Before | Now |
|---|---|
| File tree on the left, extension panels stacked under it | The Files side panel (`nativeui/files`). Each extension panel is a side panel of its own, with `view.<panel id>` under the extension's name, as in `features/extensions/model.ts`. |
| Editors in a tab strip | Tab kind `file`. It is dirty while the text differs from the saved text. Closing a dirty tab asks "Discard unsaved changes in X?". |
| One terminal below the editors, "New Terminal" replacing it | Tab kind `terminal`, any number of them. `terminal.new` is Mod+Shift+T and `terminal.toggle` is Mod+J. The "+" menu offers Terminal or "Terminal in <folder>". Titles follow `terminalTitle.ts`. An exited shell's tab is dimmed. Closing a live shell asks first. The status bar shows "N terminals". |
| Ctrl+S, Ctrl+Shift+P hard-wired | The commands `editor.save` (Mod+S, not in a terminal) and `app.commandPalette`, plus the web UI's navigation commands (Back and Forward, next and previous tab, close tab, toggle sidebar). |
| Command list: the menu's items, plain filter | The palette over every command. Each menu item is a command `menu:<path>` in category Menu, re-registered when the menu changes. |
| Status line for notices | Toasts |
| `gioSink` / `routeEvent` | Decoders and bus (`gio_events.go`, `gio_<area>.go`) |
| `dialogQueue` in main | `shell.Dialogs`. The host makes it (`shell.NewDialogs`) and the shell draws it, so `Ask`/`Choose` work before the window is built. |
| A terminal at start, always | The first terminal opens once the folder is known **and trusted**, as in `App.tsx`. This changes what the Gio window did before. |

## How to port an area

1. **Read the web UI's code for the area** (table below), its store, events and commands. List what it does. Anything unclear goes in this document's Open points.
2. **Package `nativeui/<area>`**:
   - `Backend` interface: only the methods called.
   - Event types: mirror main-only payloads.
   - `TabKind` / panel ids, using the web UI's tab kinds and panel ids.
   - `Install(s, b) *Area` registers the tab kinds, panels, commands (the web UI's ids, so the default keys and the user's keymap apply), bar items and subscriptions.
   - `Start()` does the first backend calls.
3. **Adapter `gio_<area>.go`** (`//go:build gio && !headless`):
   - `func init() { registerGioArea(gioArea{name, order, install}); gioEvent(...) }`
   - `install` finds the API with `gioService[*XAPI](env)` and returns `nil` when the module is off.
   - The adapter type implements `Backend` and ends with `var _ <area>.Backend = ...`.
   - Use the panel order as the area's `order`.
4. **Tests, without a window:**
   - In `nativeui/<area>`, use `s, h := shelltest.New(t, mac)`, a fake `Backend`, `h.Do(...)` and `h.Eventually(t, cond)`, and publish events on `s.Bus`. Test every command, every event and the backend calls made. See `terminals_test.go`, `files_test.go` and `extensions_test.go`.
   - In main, a test file `gio_<area>_test.go` whose `init` appends the area's decoder cases to `gioEventCases` (`TestGioDecodesTheEventsTheWindowShows` fails for a decoder without a case) and its name to `gioWantAreas` (`TestGioAreasRegistered`). `gio_host_test.go` itself is not edited.
5. **Checks:**
   - in `nativeui/`: `gofmt -l . && go vet ./... && go test -race ./...`
   - at the root: `go vet ./... && go test -race -run TestGio . && go build .`
6. **Look at it under Xvfb**, with throwaway directories, and stop only what you started:

   ```bash
   S=/tmp/flint-gio; mkdir -p $S/{home,cfg,data,cache,run} && chmod 700 $S/run
   Xvfb :81 -screen 0 1400x900x24 & XPID=$!
   go build -o $S/flint-gio .
   env -i PATH=$PATH HOME=$S/home XDG_CONFIG_HOME=$S/cfg XDG_DATA_HOME=$S/data XDG_CACHE_HOME=$S/cache \
     XDG_RUNTIME_DIR=$S/run DISPLAY=:81 SHELL=/bin/bash FLINT_GIO_DEBUG=1 $S/flint-gio ~/some/project & FPID=$!
   DISPLAY=:81 xdotool key ctrl+shift+p; DISPLAY=:81 import -window root $S/shot.png
   kill $FPID $XPID
   ```

   - `--install-extension <dir>` installs an extension, which gives a second side panel to switch to.
   - A new folder is not trusted: open terminals with Ctrl+Shift+T.

## The areas

The frontend files were under `frontend/src/` (deleted in the cut-over; see the repository's history). "Events" are the names the area's decoders take. The feature reference is [docs/FEATURES.md](../FEATURES.md).

| Area (package) | Frontend files | Bound APIs | Events | Status |
|---|---|---|---|---|
| shell | `App.tsx`, `components/layout/{ActivityBar,StatusBar,TitleBar,Welcome,Toasts,Overlays,ConfirmDialog,Modal,Splitter}.tsx`, `components/{CommandPalette,QuickOpen}.tsx`, `components/ui/{ContextMenu,Dropdown,PaletteSearch}.tsx`, `lib/{commands,commandSearch,confirmText}.ts`, `panels/*`, `store/{editor,dialog,contextMenu,quit}.ts`, `commands/appCommands.ts` (nav, view) | `AppAPI` (Quit, CancelQuit) | `app:before-close` | wave 0 + wave 1: active-tab event, picker row actions and preselect, `OpenMenuAt`, `Prompt`, modals, focus return, tab icons and badges, banners, `SetTheme`, `SetKeyCapture`, window focus and fullscreen events |
| files | `components/sidebar/{FileTree,fileTreeMenu}`, `components/editor/{EditorArea,FileView,CodeEditor}.tsx`, `store/{workspace,fsEvents,fileOps,trust,activeRoot,drop}.ts`, `components/RecentProjects.tsx`, `lib/workspaceRoots.ts` | `WorkspaceAPI` | `fs:*`, `menu:open-folder`, `menu:open-recent`, `menu:add-project`, `extensions:openFile` | tree, open (with line and range), save with pre-save hook, folders, file operations, tree menu, reload on change, trust banner, file count, `files.Viewer`. Not yet: tree multi-select, in-place rename, Untrust command |
| terminals | `components/terminal/*`, `store/{terminal,backgroundTerminals,terminalAgent}.ts`, `lib/{terminalTitle,terminalKeys,terminalLinks}.ts`, `components/layout/BackgroundTerminals.tsx` | `TerminalAPI` | `term:data`, `term:exit`, `term:title` (`term:agent`: agents) | tabs, `NewRequest` (cwd, env, tags, machine), background terminals, Claude terminal, agent badges and alerts, machine label/badge/banner, session restore (output, resume) |
| extensions | `features/extensions/*` | `extensions.API` | `extensions:changed`, `refresh`, `message`, `install-request` (to do: `status`, `decorations*`, `ask`, `openTab`, `openTerminal`) | panels, tab views, commands and keys, status items, decorations drawn in editors (diagnostic, gutter, inline, highlight) with quick fixes (also in the language server's menu), ask and openTerminal requests, Settings ▸ Extensions with Built-in and per-extension pages, catalog/index/sources. Not yet: hover card for highlight decorations |
| git (+ GitHub) | `components/git/*`, `components/sidebar/{CommitPanel,StashSection}.tsx`, `components/editor/{DiffView,HistoryView,MergeView,useBlame}.tsx`, `store/{git,gitHistory,stash,mergeEditor,pullRequests,ci,prAgent}.ts`, `lib/blame*.ts`, `components/github/*`, `components/review/*`, `commands/{prCommands,reviewCommands}.ts`, `components/layout/CIWidget.tsx` | `GitAPI`, `GitHubAPI`, `DiffAPI` | `git:changed` | Commit panel, branches and worktrees, diff/history/merge tabs, blame and change marks, tree menu (history, diff, rollback), refresh on window focus; GitHub PR panel, PR/diff/CI-log tabs, reviews, sign-in, CI status, review/address with agent. Not yet: inline diff threads, PR-tab/thread/CI agent buttons |
| agents / chat | `components/{agent,agents,tasks,usage}/*`, `store/{agent,agentChat,agentDefs,agentReview,agentTasks,agents,prompts,usage,alerts,terminalAgent}.ts`, `lib/agent*.ts`, `commands/{taskCommands,promptCommands}.ts` | `AgentAPI`, `AgentChatAPI`, `PromptsAPI`, `AgentDefsAPI`, `TaskAPI`, `UsageAPI`, `AlertsAPI` | `agent:event`, `chat:*`, `tasks:*`, `usage:*`, `term:agent`, `attention:*`, `notification:open` | chat tab, Agents/Tasks/Usage panels, policy, new chat/task, ask-agent and open-task requests (`agentreq`), chat save/restore/resume, prompts ("/" picker, Run/New Prompt), agent definitions, @ mentions, attention signals and in-app notice, peek |
| search | `components/sidebar/SearchPanel.tsx`, `components/QuickOpen.tsx`, `store/search.ts` | `SearchAPI`, `WorkspaceAPI.FindFiles` | `search:batch`, `search:done` | Search panel (find/replace, options, filters, scope) and Go to File |
| settings | `components/settings/*`, `store/{settings,vscodeImport}.ts`, `lib/settings.ts`, `components/accounts/*` | `SettingsAPI`, `ImportAPI`, `AccountsAPI` | `settings:changed`, `settings:problem`, `accounts:changed`, `menu:settings` | every web section, with a page registry (`settings.AddPage`) used by TODO, Projects, Workflows, Extensions and Updates; live themes, keymap editor, accounts, VS Code import; publishes `settings.Changed` |
| run / debug / profile | `components/{run,debug,profile}/*`, `store/{run,mainRun,debug,profile,testMenu}.ts`, `lib/breakpoint*.ts` | `RunAPI`, `DebugAPI`, `ProfileAPI` | `run:event`, `run:adopt`, `debug:event` | run configurations, run and test tabs, debugger with breakpoints (local and remote), flame graph, gutter ▶ for tests and `func main`, tree menu, fix with agent (tests, failed runs). Not yet: extension runners and debuggers. Debugger tested with a fake backend only |
| LSP and editor features | `components/lsp/*`, `store/{lsp,lspEdits,diagnostics,editorAi,editorContext,vimStatus}.ts` | `LSPAPI`, `EditorContextAPI`, completions API | `lsp:diagnostics`, `lsp:status`, `lsp:applyEdit` | sync, diagnostics, navigation, rename, code actions (with extension fixes), format on save, outline, symbols, completion, hover, inline suggestions, fix with agent (⌥-click sends). Not yet: live settings, inline edit |
| database | `features/database/*` | `internal/features/database` API | — | panel, connection form, SQL consoles, results grid, row edits, EXPLAIN, history, ask agent (tested against PostgreSQL 16). Not yet: rich cell editors, console restore (the web UI doesn't restore them either) |
| HTTP | `components/http/*`, `store/httpClient.ts` | `HTTPAPI` | `http:agent-response` | send from `.http` files (bar, Mod+Enter, gutter ▶), response tab, environments, cookies, diagnostics, agent responses, ask agent |
| preview | `components/preview/*`, `store/preview.ts` | `PreviewAPI` | — | image tabs, Markdown editor/split/preview through `files.Viewer` (no `PreviewAPI` calls) |
| projects / workflows / TODO | `features/{projects,workflows,todo}/*` | projects, workflows, todo feature APIs | `projects:*`, `workflows:changed` | TODO panel; Projects panel, board, dialogs, Plan with Agent; Workflows panel, run tab, diagram, Coordinate with Agent, schedules; settings pages. Not yet: board drag and drop |
| remote | `features/remoteworkspace/*`, `store/machines.ts`, `components/layout/{MachinePicker,MachinesStatus}.tsx`, `components/editor/RemoteFileView.tsx` | `MachinesAPI`, `RemoteWorkspaceAPI` | `machine:*`, `remote:*` | machine picker and status, remote terminals, remote workspace tab, Remote panel, remote file tabs with language servers and breakpoints, remote debugging, read-only diffs, focus refresh (ssh not tested here) |
| platform | `components/layout/{TitleBar,ToolCheck,TrustBanner}.tsx`, `features/update/*`, `store/{session,toolCheck,trust,drop}.ts`, `lib/{attention,features}.ts` | `SessionAPI`, `DiagnosticsAPI`, `AppAPI`, update API | `update:available`, `files:dropped`, `menu:check-tools`, `check-updates`, `report-issue`, `show-logs`, `copy-diagnostics`, `wails:window-fullscreen` | fonts with symbol fallback, single instance, notifications and Dock badge, alerts from chats and terminals, links, appearance, update notice and Settings ▸ Updates, tool check, diagnostics, session save and restore (`nativeui/session`: areas register kinds and parts). Not yet: OS drops (Gio v0.10.3 has none), Windows notifications. macOS code not compiled here |
| scratch | `components/sidebar/ScratchPanel.tsx`, `components/editor/ScratchView.tsx`, `store/scratch.ts` | `ScratchAPI` | — | panel, scratchpads with autosave and save at quit, scratch files |

## Open points

Found while building wave 0. Nothing here was guessed into code.

- **Bottom panel.** Wave 0 was asked for a bottom-panel registry with terminals in it. The web UI has none: terminals, run, debug, chats and everything else are tabs of the one editor area (`EditorArea.tsx`), and Mod+J jumps to the last terminal and back. Wave 0 follows the web UI. Terminals are tabs, and there is no bottom-panel registry, because an unused one would be guessed API. If a bottom panel is wanted, it is a design change for both UIs.
- **Tab icons** (`TabKind.Icon`) are drawn since wave 1, with badges.
- **No tab reorder or split**, as in the web UI.
- **Recent commands** are kept per session. The web UI stores them in localStorage (`flint.recentCommands`); where the native window keeps UI state is open.
- **Not ported:** `vimOwnsKey` (no Vim mode yet), the sidebar width persisting, the 600 px maximum, and the toast pause on hover.
- **Shifted symbols:** Gio names the shifted key ("!" for Shift+1). Shortcuts like `Mod+Shift+[` were not checked on a real keyboard.
- **The menu's items appear in the palette next to the commands they duplicate** ("File › Open Folder…" and "Open Folder…"). The fix is giving menu items command ids, which is the platform area's call.
- **Quit dialog:** the native window offers Save All and Quit, Quit Without Saving, or Cancel, as it did before. The web UI's `store/quit.ts` asks to quit and discard, and it also saves the scratch files and the session first. Those hooks come with those areas.
- **Panel focus (wave 0):** `FocusPanel` calls `Focuser.Focus`, but the file tree can't take the focus without a gtx (TODO in `files`).
- **Terminal output order:** `term:data`'s `Seq` is not used. `TerminalAPI` emits a terminal's output under one lock, and `Emit` publishes synchronously, so the order holds. The web UI reorders because Wails' events can arrive out of order.
- **Editor package churn:** while wave 0 was checked, `nativeui/editor` (and the untracked `markdown`, `diff` and `platform` packages) were being changed by other work in the same tree and did not compile. Wave 0 was built and tested against the committed `nativeui/editor`. `files` uses `editor.New`, `Config{Theme, Face, Shaper, Glyphs, Highlighter}`, `SetText`, `Changed`, `Text`, `Focus`, `Focused` and `ScrollToLine`.

### Wave 1 and the gap wave

Every area is ported, and the gaps between areas found in wave 1 are closed: ask-agent and open-task requests, the settings page registry, editor gutter marks, extension decorations, the file-tree menu registry, session save and restore (chats included), remote language servers and debugging, and the polish items (first key in dialogs, plurals, theme tints, menu checks, ⌥-click). What is left, none of it guessed into code:

- **Not ported yet:** Tasks panel compare and CI, Settings ▸ Agents' defined-agents list and the Prompts page (in progress); inline review threads in diffs; board drag and drop; the hover card of highlight decorations; extension test runners and debuggers.
- **Different from the web UI on purpose or by limitation:** one gutter column for run, HTTP and extension marks (the web UI has one each); one badge per tab (a terminal's agent state hides its machine badge); the prompt args form is a modal; the agent notice is a banner; the run configuration editor and the tool check are tabs (modals in the web UI); hover on local files is Markdown.
- **Fonts:** the UI shaper has no system fonts (CJK and emoji in UI text). Symbol fallback needs an installed font such as DejaVu Sans.
- **Theme variables still missing:** `--edited`, `--run`, `--debug`, `--breakpoint`, `--icon-*`, `--flash`, `--flame-*`, `--shadow`, `--backdrop`.
- **Areas importing areas:** `remote` imports `agents` (transcript reducer), `lsp` and `run`; `agents` imports `app`; `extensions` imports `lsp`. Request types shared through small packages (`agents/agentreq`, `workflows/cards`, `session`) where a cycle would form.
- **Possible web UI bugs found while porting:** "1 files"/"1 commits"; release notes, workflow and remote workspace tabs saved in the session but dropped by `parseSnapshot` (view ids without a dot); Toggle Line Breakpoint ignores remote file tabs; the Open Remote Workspace text says language servers and debugging aren't there yet.
- **Not verified in this container:** macOS, Windows, Wayland, GPU drivers, IME, a real debugger (dlv), ssh machines, GitHub and agents with real accounts. OS file drops need a Gio change (v0.10.3 has none).
