# UI host: Flint's backend without Wails types

Status: built, and the Wails host is gone. The Gio host is the only window: every build but `-tags headless` is the Gio build, and the Wails host, the React web UI, the bindings and the server build were deleted in the cut-over. [The seam](#the-seam), [the headless build](#the-headless-build) and [tests](#tests) describe the code as it is; the sections on the Wails host, on how a second host would plug in and on the Gio host's first slice are kept as the record of how the seam was introduced, and [native-ui.md](native-ui.md) supersedes them for the window. Where the code and this text disagree, fix one of them in the same pull request.

## Problem

Flint's backend (the `App` and the bound APIs in package `main`, about 115 non-test files of which 45 are `api_*.go`, and `internal/…`) was written against Wails v3. `App` held the Wails application and its main window (`a.wails`, `a.window`) and every feature module returned `application.Service` values, so `internal/feature` and six modules under `internal/features` imported Wails. Every build linked Wails, including the headless daemon, which never creates a window.

The Gio spikes ([spikes/gio/VERDICT.md](../../spikes/gio/VERDICT.md)) left Gio as a conditional candidate for a native UI and named this as the first step whatever the outcome: separate the backend from Wails so that a second UI host could drive the same backend in-process. This phase does only that. It changes nothing a user can see, and the desktop, server and headless builds behave as before.

## The seam

`uihost.go` defines what the backend needs from the program that shows it:

```go
type uiHost interface {
	Emit(name string, data ...any)
	Ask(ctx context.Context, title, message, ok string) bool
	Choose(ctx context.Context, title, message string, buttons []string) string
	PickFolder(title string) (string, error)
	PickFile(title string, filters ...fileFilter) (string, error)
	PickSaveFile(title, filename string) (string, error)
	SetTitle(title string)
	SetBackground(c rgba)
	Raise()
	CopyText(text string)
	OpenURL(link string) error
	SetMenu(items []menuItem)
	ShowAbout()
	Quit()
}
```

- **`App.ui`** replaces `App.wails` and `App.window`. It is nil where there is no window (the headless daemon, tests), and the `App` methods that used to check `a.wails == nil` / `a.window == nil` check `a.ui == nil` instead: `emit`, `setWindowTitle`, `setWindowBackground`, `raiseWindow`, `copyText`, `openURL`, `quit`, `quitApp`, `showAbout`, `refreshMenu` and the three pickers. The backend calls only these methods; nothing outside the host files touches the host's own types.
- **Events.** `App.emit` keeps everything Flint adds (`observeRemote`, the tests' `emitHook`, nothing before `App.ctx` exists) and hands the event to `Emit` unchanged. Event names and payloads are the same values as before, and sequence numbers stay in the payloads, so ordering is unchanged.
- **Questions.** The per-build seam stays where the headless design put it: `askNative` / `chooseNative` exist once per build. The desktop's (`confirm.go`) asks the host (`Ask` / `Choose` with `App.quitContext()`, false or "" without a window); the server build's (`confirm_server.go`) answers yes / nothing; the headless build's (`confirm_headless.go`) asks on the console. `askUser` / `chooseUser` and attention are unchanged above them.
- **The menu as data.** `buildMenu` (`menu.go`) returns a tree of `menuItem` (label, shortcut, action, standard role, submenu, separator, disabled, hidden). The platform decisions stay in `menu.go`: the macOS app menu, Edit and Window roles, and shortcuts only where the menu owns them (`isMac`). The host takes the data (the Gio host offers the items as commands, `gio_commands.go`).
- **Services as values.** `feature.Instance.Services` is `[]any`: pointers to the API structs. `App.services()` (`services.go`) lists every bound API, Flint's own and then the modules', in the order `main.go` had. The Gio host's adapters find their APIs in that list by type (`gioService`).
- **Types of Flint's own:** `rgba` (window background) and `fileFilter` (picker filters) replace `application.RGBA` and `application.FileFilter`; `startupAppearance` returns a theme name.

The interface is unexported and in package `main`, where `App` is: the backend is package `main` plus `internal/…`, and a second host would live in package `main` too (see below).

## The Wails host (removed)

Removed in the cut-over with every file named in this section; kept as the record of what the Gio host replaced.

`wails_app.go` and `wails_services.go` (`!headless`), `main.go`, `window_darwin.go`, `window_other_wails.go`, `single_instance*.go` and `api_alerts.go` are the only files of package `main` that import Wails. All of them, and their tests, are `!gio`: the Gio build links no Wails.

- **`wailsHost`** holds the `*application.App` and the main window. Its methods are the code that was in `App` before, moved as it was: the same dialogs (Cancel the default and the cancel button, attached to the window), the same pickers and options, `Event.Emit`, `Clipboard.SetText`, `Browser.OpenURL`, `Menu.Set` / `ShowAbout`, `Quit`, and the window's title, background and unminimise / show / focus.
- **Startup order is unchanged.** `main.go` sets `App.ui` right after `application.New`, where it set `App.wails`, and gives the host its window where it set `App.window`. The menu is installed before the window is made, the window is created hidden, and `onLaunched` / `showWindowEarly` / `onPageLoaded` (now methods of `wailsHost`, which also holds `pageLoaded`) show it as early as before. `lifecycle` is still the first Wails service and calls `App.startup` / `App.shutdown`. `followForeground`, the file-drop and open-with-file events, and the single-instance handshake stay Wails code that calls into the `App`.
- **Binding.** `wailsService` wraps each value with `application.NewService`, with one `case` per type. The type switch is not a style choice: the bindings generator (`wails3 generate bindings`) finds bound types only through calls to `application.NewService` with a concrete type argument, and follows generic helpers only to their concrete instantiations. A helper that takes `any`, or a generic one called from `internal/`, would hide the types and the bindings would lose those services. So a new API, Flint's own or a feature module's, adds one line in `services.go` (or the module) and one `case` here. `TestWailsServicesBindEveryService` builds every module (switched on or not) and fails on a value without a case; the app also refuses to start with one. `frontend/bindings` is byte-for-byte what it was (regenerated and compared).
- **Notifications.** `AlertsAPI` (desktop) is a bound service that uses Wails' `notifications` and `dock` services directly. It stays as it was, apart from raising the window through `App.raiseWindow`.

## What moved, what didn't (phase 1)

| Moved | Where |
|---|---|
| `App.wails`, `App.window`, `App.pageLoaded` | `wailsHost` |
| Dialogs and pickers (`confirm.go`, `wails_app.go`) | `wailsHost.Ask`, `Choose`, `Pick*` |
| `emit`, `secondLaunch`, `openURL`, `copyText`, `quit`, pickers, `droppedPaths` | `uihost.go` (host-neutral) |
| Menu construction | `menu.go` builds data; `wailsMenu` (`wails_app.go`) |
| `application.NewService` in `main.go` and in six modules | `App.services()` and `wailsService` |
| `window_other.go`'s Wails parts | `window_other_wails.go` (`!headless`) |

Not moved, on purpose:

- **The `api_*.go` files stay in package `main`.** They are bound methods on structs that hold `*App`; moving them and the rest of package `main` (about 115 files) into a package of their own is a large rename, would change the bindings' paths (`frontend/bindings/flint/…`), and is not needed for a host in package `main`. It is a possible later step if a Gio host wants to live in its own package; then `App`, its services and `uiHost` move together.
- **Bound method names, models and TS bindings.** No method was renamed; the bindings are unchanged.
- **Platform code that isn't Wails:** `setNativeAppearance`, `systemPrefersDark`, `titlebarMetrics` (Cocoa through cgo on macOS) stay backend functions. A Gio window on macOS would need its own title bar metrics.
- **`AlertsAPI`, `followForeground`, `singleInstance`** stay Wails code (see above).

## The headless build

The headless build (`CGO_ENABLED=0 go build -tags headless`) has no host: `App.ui` is nil, so events are dropped and the window methods do nothing, and its questions go to the console (`confirm_headless.go`). `headlessBuild` still makes `openURL` fail without a browser. Every file of the window is `!headless`, so **the headless binary links no Gio, no `nativeui` and no cgo**; `TestHeadlessLinksNoGUI` (`go list -deps -tags headless`) keeps it so. Phase 1 needed `-tags server,headless` to leave out the server build's files; the server build is gone, and `server` next to `headless` is still accepted and changes nothing (`server` alone stops at `server_guard.go`).

## Tests

- `TestInternalImportsNoUI` (`uihost_test.go`, every build): no `.go` file under `internal/`, whatever its build tags, imports `gioui.org/…` or `flint/nativeui/…` (until the cut-over: `github.com/wailsapp/…`).
- `TestAppTalksToItsUIHost`, `TestSecondLaunchRaisesTheWindow`, `TestAppWithoutUIHost`: with a fake host, the `App` reaches the window only through `uiHost`, in order, and without a host nothing panics and the pickers say why.
- `TestMacMenuData`, `TestLinuxMenuData` (`menu_test.go`): the menu's items, roles, shortcuts and actions per platform.
- `TestGio*` (`gio_*_test.go`): the host and the areas' adapters, without a window.
- `TestHeadlessLinksNoGUI` (headless tests).

## How a second host plugs in

Written before the Gio host existed; `gio_main.go` does these steps. A Gio host would be a `main` for its own build tag (like `main_headless.go`), in package `main`:

1. `NewApp()`, then set `App.ui` to its own `uiHost` and install `buildMenu()` with its `SetMenu` (or a menu of its own drawn from the same data).
2. Call `App.startup(ctx)` before anything else runs, and at quit cancel the context and call `App.shutdown()` (what `lifecycle` does for Wails and `daemon_headless.go` does for the daemon; `stopCore` fixes the order).
3. Take `App.services()` and call the API structs' methods directly, in-process: they are the same methods the frontend calls through the bindings.
4. Call back into the `App` for what happens in its window: `beforeClose` before quitting, `secondLaunch`, `openFiles`, dropped files (`eventFilesDropped` / `droppedPaths`), focus (`attn.setFocused`), and settings reload on focus.
5. Provide `askNative` / `chooseNative` through `Ask` / `Choose` (the desktop's `confirm.go` already does, for any host).

## Gio host

The first slice, as it was built behind the `gio` tag; since the cut-over it is the default build (no tag), its adapters are `!headless`, `api_alerts_gio.go` became `api_alerts.go` (notifications and the Dock badge through `nativeui/platform`), and the TODO list below is mostly done ([nativeui/platform](../../nativeui/platform/doc.go), [native-ui.md](native-ui.md#the-areas)).

`go build -tags gio .` built Flint with a second `uiHost`, `gioHost`, whose window is drawn with Gio (`gioui.org` v0.10.3) and the widgets of [`nativeui`](../../nativeui/README.md), instead of a Wails web view. It is the maintainer's decision for where the host lives: package `main`, behind the build tag. The default build, `-tags server`, `-tags server,headless` and `-tags production` are unchanged: every file that imports Wails is `!gio`, the Gio files are `gio && !headless`, and Gio is linked only with `-tags gio` (`go.mod` requires `flint/nativeui` with `replace flint/nativeui => ./nativeui`; `go mod tidy` only added requirements). Because `nativeui` requires `flint` in turn, its own `go.mod` follows Flint's: tidy there raised its indirect `golang.org/x/exp` and `golang.org/x/net` to the versions Flint's graph already selected (Wails requires them), without which `nativeui` no longer builds. The Gio build needs no frontend build (`main.go`, which embeds `frontend/dist`, is `!gio`) but needs Gio's system headers; the `nativeui` CI job vets and builds it. `-tags gio,server` is not a supported combination.

### Files

| File | What |
|---|---|
| `gio_main.go` | `main`: what `main.go` does for Wails, in the same order (`sandbox.Main`, `clisock.Main`, `hostmode.Main`, `diag.Setup`, `NewApp`, `App.services`, the host as `App.ui`, `buildMenu`, `watchSettings`, `App.startup`), then the window's event loop; at the end the context is cancelled and `App.shutdown` runs (`stopCore`'s order) |
| `gio_host.go` | `gioHost`, the `uiHost`; work handed to the window's goroutine (`post` before a frame, `winOp` after it, for `Window.Option` / `Perform`) |
| `gio_events.go` | the decoder registry: each event the window takes, decoded once by name and published on the shell's bus ([native-ui.md](native-ui.md#events)) |
| `gio_shell.go` | the window's content: the shell (`nativeui/shell`) with the areas installed, the menu's items as commands, the quit handshake |
| `gio_<area>.go` | one adapter per area (`gio_files.go`, `gio_terminals.go`, `gio_extensions.go`): the area's backend and event decoders |
| `gio_commands.go` | the menu's items flattened into commands |
| `gio_pickers.go` | the file pickers, through `gioui.org/x/explorer` |
| `api_alerts_gio.go` | `AlertsAPI` without notifications (the desktop one is Wails services) |
| `gio_host_test.go` | tests that need no window (`go test -race -tags gio -run TestGio .`) |

### The window

Since wave 0 the window is the shell of `nativeui/shell` with areas plugged in; [native-ui.md](native-ui.md) is the contract for it and supersedes what this section and the next say about the window's content, the command list, dialogs and events. Before wave 0 it was, like `nativeui/internal/shelldemo`: the project's folders as a file tree on the left (with the extensions' panels below it, when there are any), editors in tabs, a terminal below them, a status bar. It calls the bound APIs in-process, the methods the frontend calls through the bindings, never from its frame loop except the file tree's `ListDir` (one directory read, when a folder is expanded):

- `WorkspaceAPI`: `InitialFolder`, `InitialFiles`, `OpenFolder`, `AddRoot`, `PickFolder`, `RecentFolders`, `ListDir`, `ReadFile`, `WriteFile`. Ctrl+S (⌘S) saves; a tab is dirty while its text differs from what was last read or written; closing a dirty tab asks first.
- `TerminalAPI`: `Start`, `Write`, `Resize`, `Close`. One terminal, in the first folder; "New Terminal" starts another in its place.
- `AppAPI`: `Quit`, `CancelQuit` (the quit handshake).
- `extensions.API` (when the module is on): `List`, then `PendingInstall` and `Install` (as the frontend's extensions store does), and for the panels `ResolveView`, `Resolve` (a tree node's children), `ViewAction`, `ViewControl` (a toolbar control's new value), `Execute`, `SubmitForm`, `SetViewVisible`, through `extviews.Panel`. Contract 2 has no webviews: every panel is declarative, and a kind extviews doesn't draw (a contract-1 `webview` included) shows its unknown-kind message. The API runs every call with Flint's own context, so a panel's cancelled call still runs to its end (its answer is dropped).

### The seam

- **Emit.** `routeEvent` handles `term:data` (written to the terminal's screen model from the emitting goroutine, throttled redraw), `term:exit`, `term:title`, `fs:changed` (folders whose listing changed are reloaded, as `fsEvents.applyChanges` does), `fs:rescan`, `fs:warning`, `extensions:changed`, `extensions:refresh`, `extensions:message`, `extensions:openFile`, `extensions:install-request`, `menu:open-folder`, `menu:open-recent`, `menu:add-project` and `app:before-close`. Any other event is dropped and logged once per name to stderr when `FLINT_GIO_DEBUG` is set; an unhandled `menu:*` event (Settings…, Check Tools…, Report an Issue…, …) also says in the status bar that it isn't in the native window yet. A payload of an unexpected type is not handled, never a panic.
- **Ask / Choose.** A modal dialog over the window: the title, the message, the buttons and Cancel, the default (Esc and Return choose it, as with the Wails dialog's default and cancel button; the other buttons are clicked, and Tab is kept from moving the focus behind the dialog). Nothing behind it takes input. The caller's goroutine waits for the answer or for its context to end, which takes the dialog away. Questions queue, oldest first.
- **Pickers** (`gioui.org/x/explorer` v0.10.3): `PickFolder` uses `Explorer.ChooseFolder` (Linux through the XDG desktop portal over D-Bus, macOS, Windows); `PickFile` uses `ChooseFile`, whose result is an `*os.File` (the path) on Linux and Windows only, so it fails on macOS for now; filters become extensions (`*.png` → `.png`), or no filter when a pattern can't be expressed that way. `PickSaveFile` fails: `Explorer.CreateFile` creates the file before returning, which callers don't expect. The explorer takes no title. Cancel returns "".
- **SetTitle, Raise, Quit**: `Window.Option(app.Title)`, `Window.Perform(system.ActionRaise)`, `Window.Perform(system.ActionClose)`, run between frames. **CopyText**: `clipboard.WriteCmd` at the next frame. **SetBackground** does nothing: the window paints the theme's background from its first frame.
- **OpenURL**: http(s) links only, with `xdg-open` (`open` on macOS) as Wails' own browser package does; an error on Windows.
- **SetMenu**: the items are kept for the command list (Ctrl+Shift+P, ⌘⇧P): every enabled, visible item with an action, labelled with its path ("File › Open Recent › api"), plus the window's own Save and New Terminal; About and Quit stand for their roles on macOS. **ShowAbout**: a dialog with the version.
- **Quit and closing.** The close button (`app.ClosingEvent`) asks `beforeClose` and aborts the close while the window answers `app:before-close`; `gioHost.Quit` does the same, as Wails' `ShouldQuit`. The window asks about unsaved files (Save All and Quit, Quit Without Saving, Cancel), then calls `AppAPI.Quit` or `CancelQuit`. `DestroyEvent` ends the loop: the context is cancelled, `App.shutdown` runs, the process exits.
- **Focus**: `app.ConfigEvent`'s `Focused` goes to `attention.setFocused`, and settings are reloaded on focus, as `followForeground` does.

### Not in the Gio host (yet)

Not ported, so not drawn (no stubs): Git, agents and chats, search and quick open, settings UI, the run/debug/test panels, language servers and diagnostics, HTTP files, SQL, previews and Markdown, tasks and workflows, remote machines, the session restore of tabs and terminals, extension commands, tab views, status items, decorations and themes, trust prompts (Restricted Mode folders stay restricted; an extension panel then says so), the keymap beyond Ctrl+S and Ctrl+Shift+P, more than one terminal, and reloading an open editor when its file changes on disk.

TODO, with no Gio equivalent here yet: the single-instance handshake (a second `flint <folder>` starts another Flint), file drops, Finder's Open With while running, the app's activation on macOS, desktop notifications and the Dock badge, `PickSaveFile`, `PickFile` on macOS, `OpenURL` on Windows, the macOS appearance and title bar metrics (`window_darwin.go` is the Wails window's; the Gio build uses `window_other.go` everywhere), font lookup by the theme's family names (the Go fonts are used), custom themes. Only checked under Xvfb on Linux: IME, macOS, Windows, Wayland and a GPU are not.

## What a Gio host still needed after phase 1

All of it was done before the cut-over: typed events and the bus ([native-ui.md](native-ui.md#events)), the shell's state per area, `nativeui/platform`, the editor and terminal, and `shell.Go` for calls off the frame loop.

- **Typed events.** `Emit(name string, data ...any)` carries Go values that Wails serialises to JSON for the web view. A Go UI wants typed events: a registry of event names with their payload types (the ~100 `event*` constants and their structs), or a typed subscription API over `App.emit`, instead of decoding `any` by name.
- **A subscription model.** The frontend keeps state from events (`store/*`). A native UI needs the same, in Go: either it consumes the same event stream or the backend exposes state it can read and watch.
- **Notifications and the Dock badge** without Wails' services (`AlertsAPI`), the single-instance handshake (today Wails' `SingleInstanceOptions`), file drops, open-with-file, and the window's focus events.
- **Things the web view does today:** the frontend's keymap, the editor, the terminal renderer, Markdown, and everything in [the verdict](../../spikes/gio/VERDICT.md).
- **Calls from the UI thread.** Wails runs each bound call on its own goroutine; a Gio host must not call blocking backend methods from its frame loop.
- **Optionally, `App` and the APIs in a package of their own** (see above), if the host should not live in package `main`.
