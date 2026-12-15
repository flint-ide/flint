// Package platform is what Flint's Gio host needs from the operating system:
// what Wails v3 (github.com/wailsapp/wails/v3 v3.1.0,
// the version Flint's go.mod selected before the cut-over) did for the
// desktop app, ported without Wails, per OS behind build tags.
//
//   - ClaimInstance: the single-instance handshake (Wails'
//     SingleInstanceOptions).
//   - NewNotifier, SetBadge: desktop notifications and the Dock badge
//     (Wails' notifications and dock services).
//   - Pickers: PickFile and PickSaveFile returning paths on Linux, macOS
//     and Windows (gio_pickers.go's gaps).
//   - OpenURL: the default browser, Windows included.
//   - Faces, Regular: system fonts by family name for text.Shaper.
//   - SetAppearance, SystemPrefersDark, TitlebarMetrics, UnifiedTitlebar,
//     OnActivation, AppActive: the macOS window and app; elsewhere what
//     window_other.go does, or
//     ErrUnsupported.
//   - OpenedFile: Finder's Open With through Gio's app.URLEvent.
//
// What is not here: file drops onto the window (gioui.org v0.10.3 has no
// OS drag and drop: io/transfer is in-window only, and no app/os_* backend
// registers for dropped files), notifications and the taskbar badge on
// Windows (Wails used WinRT toasts through go-toast and COM's
// ITaskbarList3, which nativeui's module graph doesn't have), and a Linux
// launcher badge (no source for the Unity LauncherEntry API in the module
// cache; Wails did nothing on Linux either).
//
// The package imports no gioui.org/app: window handles come in as uintptr
// (the View of app.AppKitViewEvent, the HWND of app.Win32ViewEvent, the
// Window of app.X11ViewEvent), so it builds and tests without a window.
// The macOS parts use cgo (Objective-C), as Gio does there; with
// CGO_ENABLED=0 they fall back to the other systems' files.
//
// # Wiring
//
// In package main's window build (every build but -tags headless):
//
//   - ClaimInstance: gioClaimInstance (gio_platform.go), after NewApp and
//     before the window; ErrAlreadyRunning exits 0, another error runs
//     without the handshake; Instance.Close after App.shutdown.
//   - NewNotifier, SetBadge: api_alerts.go (started on first use).
//   - Pickers: gio_pickers.go (files to open and to save; SetParent from
//     the view events). PickFolder stays on gioui.org/x/explorer.
//   - OpenURL: gioHost.OpenURL (gio_host.go).
//   - ResolveWindowFonts (Faces, Regular and the symbol fallback):
//     gio_shell.go's gioUseFonts, before any area is installed.
//   - SetAppearance, SystemPrefersDark: gio_platform_darwin.go on macOS.
//   - UnifiedTitlebar, TitlebarMetrics: gio_titlebar_darwin.go, after the
//     window's view exists and again after every Window.Option; the
//     metrics give the shell's title bar its height and the room for the
//     traffic lights (shell.SetTitlebar).
//   - OnActivation: gio_main.go, into attention.setActive.
//   - OpenedFile: gio_main.go, from app.Events' app.URLEvent.
//   - File drops: no replacement; needs Gio support (see above).
package platform
