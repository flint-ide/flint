//go:build gio && !headless

package main

import (
	"context"
	"log"
	"log/slog"
	"os"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli/clisock"
	"flint/internal/diag"
	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
	"flint/internal/shellenv"
)

// main of the Gio build (`go build -tags gio .`, docs/design/ui-host.md,
// "Gio host"): the same backend as the desktop app, in a window drawn with
// Gio instead of a Wails web view. It does what main.go does for Wails, in
// the same order, where Gio has an equivalent:
//
//   - sandbox.Main, clisock.Main and hostmode.Main first, before anything of
//     the window or the App exists;
//   - NewApp, App.services (the APIs the window calls in-process), the host
//     as App.ui and the menu as data (buildMenu, the command list);
//   - watchSettings, then App.startup before anything runs (what Wails'
//     lifecycle service does), the login-shell PATH once the window is up;
//   - the window's close button asks beforeClose (Wails' WindowClosing hook
//     and ShouldQuit), and at the end the context is cancelled and
//     App.shutdown runs (stopCore's order).
//
// TODO(gio): the single-instance handshake (Wails' SingleInstanceOptions:
// a second `flint <folder>` hands the folder to the running Flint), file
// drops (files:dropped), Finder's Open With (openFiles while running), and
// following the app's activation on macOS (followForeground) have no Gio
// equivalent here yet; the window's focus is followed (attention).
func main() {
	sandbox.Main() // first: started as an extension's sandbox launcher, this never returns
	clisock.Main()
	hostmode.Main(hostmode.Options{Version: diag.Version(version), Drivers: registerHostDrivers})
	diag.Setup()
	slog.Info("start", "version", diag.Version(version), "ui", "gio")
	flint, err := NewApp()
	if err != nil {
		log.Fatalf("flint: %v", err)
	}
	services := flint.services()

	w := new(app.Window)
	host := newGioHost(flint, w, diag.Version(version))
	flint.ui = host
	host.SetMenu(flint.buildMenu())
	themeName, _ := flint.startupAppearance()
	dark := themeName == settings.ThemeDark || (themeName == settings.ThemeSystem && systemPrefersDark())
	win := newGioWindow(host, services, dark)
	host.sink = win
	w.Option(app.Title("flint"), app.Size(unit.Dp(1400), unit.Dp(900)), app.MinSize(unit.Dp(800), unit.Dp(500)))

	flint.watchSettings() // edits made outside Flint apply live (settings_watch.go)
	ctx, cancel := context.WithCancel(context.Background())
	flint.startup(ctx)

	go func() {
		runGioWindow(flint, host, win)
		cancel()
		flint.shutdown()
		os.Exit(0)
	}()
	app.Main()
}

// runGioWindow runs the window's event loop until the window is gone.
func runGioWindow(a *App, h *gioHost, win *gioWindow) {
	var ops op.Ops
	started := false
	for {
		e := h.window.Event()
		h.pickers.listen(e)
		switch e := e.(type) {
		case app.DestroyEvent:
			if e.Err != nil {
				slog.Error("window", "error", e.Err)
			}
			return
		case *app.ClosingEvent:
			// The close button: the quit handshake first, as Wails'
			// WindowClosing hook (gioHost.Quit closes once it is done).
			if a.beforeClose() {
				e.Abort()
			}
		case app.ConfigEvent:
			if f := e.Config.Focused; f != win.focused {
				win.focused = f
				a.attn.setFocused(f)
				if f {
					go a.reloadSettings() // an edit made elsewhere, also where the file isn't watched
				}
			}
		case app.FrameEvent:
			for _, f := range h.takePosts() {
				f()
			}
			gtx := app.NewContext(&ops, e)
			win.layout(gtx)
			e.Frame(gtx.Ops)
			if !started {
				started = true
				win.start()
				go shellenv.Load() // the login-shell PATH, once the window is up (main.go)
			}
		}
		for _, f := range h.takeWinOps() {
			f()
		}
	}
}
