//go:build !headless && !gio

package main

import (
	"embed"
	"io/fs"
	"log"
	"log/slog"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli/clisock"
	"flint/internal/diag"
	"flint/internal/extensions/sandbox"
	"flint/internal/shellenv"
)

//go:embed all:frontend/dist
var assets embed.FS

// linuxAppID is the GTK application id; the .desktop file and icon are named after it.
const linuxAppID = "io.github.flint_ide.flint"

func main() {
	sandbox.Main() // first: started as an extension's sandbox launcher, this never returns
	// `flint workflow …`, `flint task …` and the rest: the command line talks to
	// the running Flint and exits, before anything of Wails exists (no window,
	// no Dock icon). Anything else (a folder, no argument) goes on.
	clisock.Main()
	// Started with --agent-host this runs the background session host and never
	// returns, before anything of Wails or the App exists.
	hostmode.Main(hostmode.Options{Version: diag.Version(version), Drivers: registerHostDrivers})
	logger := diag.Setup()
	slog.Info("start", "version", diag.Version(version))
	flint, err := NewApp()
	if err != nil {
		log.Fatalf("flint: %v", err)
	}
	dist, err := fs.Sub(assets, "frontend/dist")
	if err != nil {
		log.Fatalf("flint: %v", err)
	}

	services, err := wailsServices(flint.services())
	if err != nil {
		log.Fatalf("flint: %v", err)
	}
	app := application.New(application.Options{
		Name:   "Flint",
		Logger: logger,
		PanicHandler: func(p *application.PanicDetails) {
			slog.Error("panic", "error", p.Error, "stack", p.StackTrace)
		},
		Description: "A fast scratchpad IDE for code, SQL and data.",
		Assets:      application.AssetOptions{Handler: application.AssetFileServerFS(dist)},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// Matches build/linux/io.github.flint_ide.flint.desktop, so desktops show the
		// window under Flint's launcher and icon.
		Linux:          application.LinuxOptions{ApplicationID: linuxAppID},
		SingleInstance: singleInstance(flint),
		// ⌘Q asks the frontend first, like closing the window (see beforeClose).
		ShouldQuit: func() bool { return !flint.beforeClose() },
		// Flint's own services, then the feature modules' (services.go).
		Services: append([]application.Service{
			application.NewService(&lifecycle{app: flint}), // first: the others use App.ctx
		}, services...),
	})
	host := &wailsHost{app: app}
	flint.ui = host
	host.SetMenu(flint.buildMenu())

	theme, background := flint.startupAppearance()
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "flint",
		Width:            1400,
		Height:           900,
		MinWidth:         800,
		MinHeight:        500,
		BackgroundColour: wailsRGBA(background),
		// Shown by showWindowEarly as soon as it exists, not after the page loads.
		Hidden: true,
		// Folders and files dragged from Finder (see filesDropped).
		EnableFileDrop: true,
		Mac: application.MacWindow{
			// Traffic lights in a compact unified toolbar (38pt, like Xcode and
			// Safari) that Flint's own title bar is drawn under.
			TitleBar: application.MacTitleBar{
				AppearsTransparent:   true,
				HideTitle:            true,
				FullSizeContent:      true,
				UseToolbar:           true,
				HideToolbarSeparator: true,
				ToolbarStyle:         application.MacToolbarStyleUnifiedCompact,
			},
			Appearance: macAppearance(theme),
		},
		Linux: linuxWindow(),
	})
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if flint.beforeClose() {
			e.Cancel()
		}
	})
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		flint.emit(eventFilesDropped, droppedPaths(e.Context().DroppedFiles()))
	})
	// Finder's Open With and double-click on a document type of Info.plist,
	// both at launch and while Flint runs (see open_files.go).
	app.Event.OnApplicationEvent(events.Common.ApplicationOpenedWithFile, func(e *application.ApplicationEvent) {
		flint.openFiles([]string{e.Context().Filename()})
	})
	host.window = win
	flint.followForeground(app, win)
	flint.watchSettings() // edits made outside Flint apply live (settings_watch.go)
	// Show the window as soon as the app has launched, then import the
	// login-shell PATH (git hooks, rg, brew) in the background: the login shell
	// runs the user's startup files, and while it ran during launch the window
	// appeared about 70 ms later. Whatever needs the PATH earlier starts the
	// import itself (shellenv.Wait). The launch and page-load events are
	// platform-specific (window_darwin.go, window_other.go).
	host.onLaunched(win, func() {
		host.showWindowEarly()
		flint.refreshForeground(nil) // shown: in front only if it has the focus
		shellenv.Load()
	})

	if err := app.Run(); err != nil {
		log.Fatalf("flint: %v", err)
	}
}
