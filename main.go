//go:build !headless

package main

import (
	"embed"
	"io/fs"
	"log"
	"log/slog"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
	"github.com/wailsapp/wails/v3/pkg/updater"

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
	updater.HandleHelperMode() // update swaps run before the CLI or application initialization
	sandbox.Main()             // started as an extension's sandbox launcher, this never returns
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

	gitAPI := &GitAPI{app: flint}
	lspAPI := &LSPAPI{app: flint}
	lspAPI.wire()
	app := application.New(application.Options{
		Name:   "Flint",
		Logger: logger,
		PanicHandler: func(p *application.PanicDetails) {
			slog.Error("panic", "error", p.Error, "stack", p.StackTrace)
		},
		Description: "A fast scratchpad IDE for code, SQL and data.",
		Assets: application.AssetOptions{
			Handler:    application.AssetFileServerFS(dist),
			Middleware: flint.chatImages.Handler, // the pictures of agent chats, to Flint's own window
		},
		Mac: application.MacOptions{
			ApplicationShouldTerminateAfterLastWindowClosed: true,
		},
		// Matches build/linux/io.github.flint_ide.flint.desktop, so desktops show the
		// window under Flint's launcher and icon.
		Linux:          application.LinuxOptions{ApplicationID: linuxAppID},
		SingleInstance: singleInstance(flint),
		// ⌘Q asks the frontend first, like closing the window (see beforeClose).
		ShouldQuit: func() bool { return !flint.beforeClose() },
		// Flint's own services, then the feature modules' (features.go).
		Services: append([]application.Service{
			application.NewService(&lifecycle{app: flint}), // first: the others use App.ctx
			application.NewService(&WorkspaceAPI{app: flint}),
			application.NewService(&SearchAPI{app: flint}),
			application.NewService(&ScratchAPI{app: flint}),
			application.NewService(&TerminalAPI{app: flint}),
			application.NewService(&MachinesAPI{app: flint}),
			application.NewService(&RemoteWorkspaceAPI{app: flint}),
			application.NewService(&RunAPI{app: flint}),
			application.NewService(&DebugAPI{app: flint}),
			application.NewService(&ProfileAPI{app: flint}),
			application.NewService(&CoverageAPI{app: flint, git: gitAPI}),
			application.NewService(&AppAPI{app: flint}),
			application.NewService(&SessionAPI{app: flint}),
			application.NewService(gitAPI),
			application.NewService(&AgentAPI{app: flint, git: gitAPI}),
			application.NewService(lspAPI),
			application.NewService(&AgentChatAPI{app: flint}),
			application.NewService(&PromptsAPI{app: flint, git: gitAPI}),
			application.NewService(&AgentDefsAPI{app: flint}),
			application.NewService(&EditorContextAPI{app: flint}),
			application.NewService(&DiffAPI{}),
			application.NewService(&HTTPAPI{app: flint}),
			application.NewService(&PreviewAPI{app: flint}),
			application.NewService(&SettingsAPI{app: flint}),
			application.NewService(&GitHubAPI{app: flint, git: gitAPI, gh: flint.github}),
			application.NewService(&AccountsAPI{app: flint}),
			application.NewService(&TaskAPI{app: flint, git: gitAPI, pr: flint.github}),
			application.NewService(&UsageAPI{app: flint}),
			application.NewService(&ImportAPI{app: flint}),
			application.NewService(newAlertsAPI(flint)),
			application.NewService(&DiagnosticsAPI{app: flint}),
			application.NewService(newCompletionsAPI(flint)),
		}, flint.featureServices()...),
	})
	flint.wails = app
	app.Menu.Set(flint.buildMenu())

	appearance, background := flint.startupAppearance()
	win := app.Window.NewWithOptions(application.WebviewWindowOptions{
		Name:             "main",
		Title:            "flint",
		Width:            1400,
		Height:           900,
		MinWidth:         800,
		MinHeight:        500,
		BackgroundColour: background,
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
			Appearance: appearance,
		},
		Linux: linuxWindow(),
	})
	win.RegisterHook(events.Common.WindowClosing, func(e *application.WindowEvent) {
		if flint.beforeClose() {
			e.Cancel()
		}
	})
	win.OnWindowEvent(events.Common.WindowFilesDropped, func(e *application.WindowEvent) {
		drop := FilesDropped{Paths: droppedPaths(e.Context().DroppedFiles())}
		if target := e.Context().DropTargetDetails(); target != nil {
			drop.Chat = target.Attributes[chatDropAttribute]
		}
		flint.emit(eventFilesDropped, drop)
	})
	// Finder's Open With and double-click on a document type of Info.plist,
	// both at launch and while Flint runs (see open_files.go).
	app.Event.OnApplicationEvent(events.Common.ApplicationOpenedWithFile, func(e *application.ApplicationEvent) {
		flint.openFiles([]string{e.Context().Filename()})
	})
	flint.window = win
	flint.followForeground(app, win)
	flint.watchSettings() // edits made outside Flint apply live (settings_watch.go)
	// Show the window as soon as the app has launched, then import the
	// login-shell PATH (git hooks, rg, brew) in the background: the login shell
	// runs the user's startup files, and while it ran during launch the window
	// appeared about 70 ms later. Whatever needs the PATH earlier starts the
	// import itself (shellenv.Wait). The launch and page-load events are
	// platform-specific (window_darwin.go, window_other.go).
	flint.onLaunched(app, win, func() {
		flint.showWindowEarly()
		flint.refreshForeground(nil) // shown: in front only if it has the focus
		shellenv.Load()
	})

	if err := app.Run(); err != nil {
		log.Fatalf("flint: %v", err)
	}
}
