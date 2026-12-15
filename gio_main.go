//go:build !headless

package main

import (
	"context"
	"log"
	"log/slog"
	"os"

	"gioui.org/app"
	"gioui.org/io/event"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli/clisock"
	"flint/internal/diag"
	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
	"flint/internal/shellenv"
	"flint/nativeui/platform"
	"flint/nativeui/shell"
)

// main of the desktop app (`go build .`, docs/design/ui-host.md, "Gio
// host"): Flint's backend in a window drawn with Gio. It does what the Wails
// window's main.go did before the cut-over (docs/design/native-ui.md), in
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
//     App.shutdown runs (stopCore's order);
//   - the single-instance handshake (gioClaimInstance, Wails'
//     SingleInstanceOptions) after NewApp, before the window: a second
//     `flint <folder>` hands its command line to this Flint and exits;
//   - app.Events instead of app.Main: Finder's Open With (app.URLEvent of a
//     file, Wails' ApplicationOpenedWithFile before) opens the file;
//   - the window's focus and full screen go on the shell's bus
//     (shell.WindowFocus, shell.WindowFullscreen); on macOS the app's
//     activation is followed too (platform.OnActivation).
//
// TODO(gio): file drops onto the window (files:dropped from WindowFilesDropped):
// gioui.org v0.10.3 has no OS drag and drop (nativeui/platform's doc).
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
	instance := gioClaimInstance(flint) // may exit: another Flint took this launch
	services := flint.services()

	w := new(app.Window)
	host := newGioHost(flint, w, diag.Version(version))
	flint.ui = host
	host.SetMenu(flint.buildMenu())
	themeName, _ := flint.startupAppearance()
	dark := themeName == settings.ThemeDark || (themeName == settings.ThemeSystem && systemPrefersDark())
	win := newGioUI(host, services, dark)
	w.Option(app.Title("flint"), app.Size(unit.Dp(1400), unit.Dp(900)), app.MinSize(unit.Dp(800), unit.Dp(500)))

	flint.watchSettings() // edits made outside Flint apply live (settings_watch.go)
	ctx, cancel := context.WithCancel(context.Background())
	flint.startup(ctx)

	// The app's activation (macOS; elsewhere the window's focus is it). The
	// callback runs on the main thread, which must not wait for a
	// notification attention may send: on a goroutine, as Wails' listeners.
	_ = platform.OnActivation(func(active bool) {
		go flint.attn.setActive(active || win.focusedNow.Load())
	})

	go func() {
		runGioWindow(flint, host, win)
		cancel()
		flint.shutdown()
		if al, ok := flint.alerts.(*AlertsAPI); ok {
			al.close()
		}
		if instance != nil {
			_ = instance.Close()
		}
		os.Exit(0)
	}()
	app.Events(func(e event.Event) bool {
		if u, ok := e.(app.URLEvent); ok {
			if p, ok := platform.OpenedFile(u.URL); ok {
				go flint.openFiles([]string{p})
			}
		}
		return true
	})
}

// runGioWindow runs the window's event loop until the window is gone.
func runGioWindow(a *App, h *gioHost, win *gioUI) {
	var ops op.Ops
	var titlebar macTitlebar
	started := false
	for {
		e := h.window.Event()
		h.pickers.listen(e)
		titlebar.event(e)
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
				win.focusedNow.Store(f)
				a.attn.setFocused(f)
				h.publish(shell.WindowFocus{Focused: f})
				if f {
					go a.reloadSettings() // an edit made elsewhere, also where the file isn't watched
				}
			}
			if fs := e.Config.Mode == app.Fullscreen; fs != win.fullscreen {
				win.fullscreen = fs
				h.publish(shell.WindowFullscreen{Fullscreen: fs})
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
		winOps := h.takeWinOps()
		for _, f := range winOps {
			f()
		}
		titlebar.apply(h.window, win.s, len(winOps) > 0)
	}
}
