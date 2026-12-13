# UI host: Flint's backend without Wails types

Status: phase 1 built. This document is the contract for the implementation; where the code and this text disagree, fix one of them in the same pull request.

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
- **The menu as data.** `buildMenu` (`menu.go`) returns a tree of `menuItem` (label, shortcut, action, standard role, submenu, separator, disabled, hidden). The platform decisions stay in `menu.go`: the macOS app menu, Edit and Window roles, and shortcuts only where the menu owns them (`isMac`). The host draws the data (`wailsMenu`).
- **Services as values.** `feature.Instance.Services` is `[]any`: pointers to the API structs. `App.services()` (`services.go`) lists every bound API, Flint's own and then the modules', in the order `main.go` had. A host binds that list.
- **Types of Flint's own:** `rgba` (window background) and `fileFilter` (picker filters) replace `application.RGBA` and `application.FileFilter`; `startupAppearance` returns a theme name, which the Wails host maps to the macOS appearance.

The interface is unexported and in package `main`, where `App` is: the backend is package `main` plus `internal/…`, and a second host would live in package `main` too (see below).

## The Wails host

`wails_app.go` and `wails_services.go` (`!headless`), `main.go`, `window_darwin.go`, `window_other_wails.go`, `single_instance*.go` and `api_alerts.go` are the only files of package `main` that import Wails.

- **`wailsHost`** holds the `*application.App` and the main window. Its methods are the code that was in `App` before, moved as it was: the same dialogs (Cancel the default and the cancel button, attached to the window), the same pickers and options, `Event.Emit`, `Clipboard.SetText`, `Browser.OpenURL`, `Menu.Set` / `ShowAbout`, `Quit`, and the window's title, background and unminimise / show / focus.
- **Startup order is unchanged.** `main.go` sets `App.ui` right after `application.New`, where it set `App.wails`, and gives the host its window where it set `App.window`. The menu is installed before the window is made, the window is created hidden, and `onLaunched` / `showWindowEarly` / `onPageLoaded` (now methods of `wailsHost`, which also holds `pageLoaded`) show it as early as before. `lifecycle` is still the first Wails service and calls `App.startup` / `App.shutdown`. `followForeground`, the file-drop and open-with-file events, and the single-instance handshake stay Wails code that calls into the `App`.
- **Binding.** `wailsService` wraps each value with `application.NewService`, with one `case` per type. The type switch is not a style choice: the bindings generator (`wails3 generate bindings`) finds bound types only through calls to `application.NewService` with a concrete type argument, and follows generic helpers only to their concrete instantiations. A helper that takes `any`, or a generic one called from `internal/`, would hide the types and the bindings would lose those services. So a new API, Flint's own or a feature module's, adds one line in `services.go` (or the module) and one `case` here. `TestWailsServicesBindEveryService` builds every module (switched on or not) and fails on a value without a case; the app also refuses to start with one. `frontend/bindings` is byte-for-byte what it was (regenerated and compared).
- **Notifications.** `AlertsAPI` (desktop) is a bound service that uses Wails' `notifications` and `dock` services directly. It stays as it was, apart from raising the window through `App.raiseWindow`.

## What moved, what didn't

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

The headless build has no host: `App.ui` is nil, so events are dropped and the window methods do nothing, as with the old nil checks, and its questions go to the console (`confirm_headless.go`). `headlessBuild` still makes `openURL` fail without a browser. With the services and the window behind Flint's own types, the files that import Wails are all `!headless`, so **the headless binary no longer links Wails at all**; `TestHeadlessLinksNoWails` (`go list -deps -tags server,headless`) keeps it so. The build still needs `-tags server`: it selects Flint's own files (`server && !headless`, `!server || headless`) and keeps the guard in `headless_guard.go` as it is.

## Tests

- `TestInternalImportsNoWails` (`uihost_test.go`, every build): no `.go` file under `internal/`, whatever its build tags, imports `github.com/wailsapp/…`.
- `TestAppTalksToItsUIHost`, `TestSecondLaunchRaisesTheWindow`, `TestAppWithoutUIHost`: with a fake host, the `App` reaches the window only through `uiHost`, in order, and without a host nothing panics and the pickers say why.
- `TestMacMenuData`, `TestLinuxMenuData` (`menu_test.go`): the menu's items, roles, shortcuts and actions per platform. `TestLinuxMenuHasNoAccelerators` and `TestWailsRolesCoverMenuRoles` (`wails_host_test.go`) check the Wails menu made from it.
- `TestWailsServicesBindEveryService`: every service has a `case`, in the order of `App.services()`.
- `TestHeadlessLinksNoWails` (headless tests).

## How a second host plugs in

A Gio host would be a `main` for its own build tag (like `main_headless.go`), in package `main`:

1. `NewApp()`, then set `App.ui` to its own `uiHost` and install `buildMenu()` with its `SetMenu` (or a menu of its own drawn from the same data).
2. Call `App.startup(ctx)` before anything else runs, and at quit cancel the context and call `App.shutdown()` (what `lifecycle` does for Wails and `daemon_headless.go` does for the daemon; `stopCore` fixes the order).
3. Take `App.services()` and call the API structs' methods directly, in-process: they are the same methods the frontend calls through the bindings.
4. Call back into the `App` for what happens in its window: `beforeClose` before quitting, `secondLaunch`, `openFiles`, dropped files (`eventFilesDropped` / `droppedPaths`), focus (`attn.setFocused`), and settings reload on focus.
5. Provide `askNative` / `chooseNative` through `Ask` / `Choose` (the desktop's `confirm.go` already does, for any host).

## What a Gio host still needs that this phase does not give

- **Typed events.** `Emit(name string, data ...any)` carries Go values that Wails serialises to JSON for the web view. A Go UI wants typed events: a registry of event names with their payload types (the ~100 `event*` constants and their structs), or a typed subscription API over `App.emit`, instead of decoding `any` by name.
- **A subscription model.** The frontend keeps state from events (`store/*`). A native UI needs the same, in Go: either it consumes the same event stream or the backend exposes state it can read and watch.
- **Notifications and the Dock badge** without Wails' services (`AlertsAPI`), the single-instance handshake (today Wails' `SingleInstanceOptions`), file drops, open-with-file, and the window's focus events.
- **Things the web view does today:** the frontend's keymap, the editor, the terminal renderer, Markdown, and everything in [the verdict](../../spikes/gio/VERDICT.md).
- **Calls from the UI thread.** Wails runs each bound call on its own goroutine; a Gio host must not call blocking backend methods from its frame loop.
- **Optionally, `App` and the APIs in a package of their own** (see above), if the host should not live in package `main`.
