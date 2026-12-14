// Package platform is what Flint's Gio host needs from the operating system
// once Wails is gone: what Wails v3 (github.com/wailsapp/wails/v3 v3.1.0,
// the version Flint's go.mod selects) did for the desktop app, ported
// without Wails, per OS behind build tags.
//
//   - ClaimInstance: the single-instance handshake (Wails'
//     SingleInstanceOptions; single_instance.go).
//   - NewNotifier, SetBadge: desktop notifications and the Dock badge
//     (Wails' notifications and dock services; api_alerts.go).
//   - Pickers: PickFile and PickSaveFile returning paths on Linux, macOS
//     and Windows (gio_pickers.go's gaps).
//   - OpenURL: the default browser, Windows included.
//   - Faces, Regular: system fonts by family name for text.Shaper.
//   - SetAppearance, SystemPrefersDark, TitlebarMetrics, UnifiedTitlebar,
//     OnActivation, AppActive: the macOS window and app (window_darwin.go,
//     followForeground); elsewhere what window_other.go does, or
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
// Nothing in package main uses this yet. Each function replaces, in the Gio
// build (-tags gio):
//
//   - ClaimInstance: the TODO in gio_main.go main (and single_instance.go's
//     Wails options). After NewApp, before the window:
//     ClaimInstance(InstanceOptions{ID: singleInstanceID(flint.configDir),
//     OnLaunch: func(l Launch) { flint.secondLaunch(l.Args, l.WorkingDir) }});
//     ErrAlreadyRunning → os.Exit(0) (Wails' ExitCode); another error →
//     log it and run without the handshake; Instance.Close after
//     flint.shutdown. singleInstanceID moves out of the !gio file; its
//     "com.wails.flint.i…" form is a valid ID. secondLaunch emits and
//     raises through gioHost (post/winOp), so OnLaunch's goroutine is fine.
//   - NewNotifier, Notifier.*, SetBadge: api_alerts_gio.go. newAlertsAPI
//     (or App.startup) calls NewNotifier(NotifierOptions{AppName: "Flint",
//     OnClick: …}); its error is api_alerts.go's startErr. Notify →
//     authorize (Authorized, then RequestAuthorization, as api_alerts.go)
//     and Send(Notification{ID: "flint-<seq>", Title/Body through
//     notificationText, Data: {"tab": tab}}); OnClick → app.raiseWindow()
//     and emit(eventNotificationOpen, c.Data["tab"]) (AlertsAPI.opened);
//     Status and Test as api_alerts.go; SetBadge → platform.SetBadge,
//     with ErrUnsupported read as nil (Linux, Windows). Close at shutdown.
//   - Pickers: gio_pickers.go. gioPickers.file → Pickers.PickFile (each
//     fileFilter → FileFilter), gioPickers.saveFile → Pickers.PickSaveFile;
//     gioPickers.listen also calls SetParent with app.AppKitViewEvent.View,
//     app.Win32ViewEvent.HWND or app.X11ViewEvent.Window (0 for an invalid
//     event and on Wayland). PickFolder stays on gioui.org/x/explorer.
//   - OpenURL: gioHost.OpenURL in gio_host.go (the whole body, Windows
//     included).
//   - Faces, Regular: where the window makes its shapers and the editor's
//     face (the window's code, being restructured; nativeui/shell's MonoFace, editor.Config.Face's
//     TODO): face, ok := Regular(Faces(th.MonoFont)), Go Mono when !ok;
//     text.WithCollection(append(Faces(th.UIFont), gofont…)).
//   - SetAppearance, SystemPrefersDark, TitlebarMetrics: window_other.go's
//     setNativeAppearance, systemPrefersDark and titlebarMetrics in the Gio
//     build (on macOS the Gio build uses window_other.go today); the window
//     keeps the AppKitViewEvent's View for TitlebarMetrics.
//   - UnifiedTitlebar: runGioWindow in gio_main.go, on app.AppKitViewEvent
//     (valid View), and again after every Window.Option (gioHost.SetTitle's
//     winOp), since Gio resets the style mask then; the window's content
//     must then leave TitlebarMetrics' height free for the traffic lights.
//   - OnActivation: followForeground's Mac events (wails_app.go), in
//     gio_main.go after the window exists: OnActivation(func(active bool) {
//     a.attn.setActive(active || win.focused) }) — the callback runs on the
//     main thread, so hand win.focused over safely or read attention's own
//     focus; app.ConfigEvent.Focused stays the window's focus.
//   - OpenedFile: main.go's ApplicationOpenedWithFile handler. gio_main.go
//     replaces app.Main() with app.Events(func(e event.Event) bool {…}),
//     which yields app.URLEvent; for a file, flint.openFiles([]string{p}).
//     Unchecked: that AppKit sends Open With files to Gio's
//     application:openURLs: (Apple's documented behaviour, not verified on
//     a Mac here) and that Flint.app's Info.plist document types suffice.
//   - File drops (main.go's WindowFilesDropped → eventFilesDropped): no
//     replacement; needs Gio support (see above).
package platform
