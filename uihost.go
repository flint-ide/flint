package main

import (
	"context"
	"errors"
	"log"
	"os"

	"flint/internal/features/extensions"
)

// uiHost is what Flint's backend needs from the program that shows it
// (docs/design/ui-host.md): the window built with Wails (wailsHost,
// wails_app.go) today. App.ui is nil where there is no window (the headless
// daemon, tests): events are dropped there, and the build's own askNative /
// chooseNative answer questions (confirm_server.go, confirm_headless.go).
//
// The host also binds App.services and starts the App (App.startup before
// any service runs, App.shutdown at quit), and calls back into the App for
// what happens in the window: secondLaunch, openFiles, beforeClose, the
// menu's actions.
type uiHost interface {
	// Emit sends an event to the UI, in the order of the calls.
	Emit(name string, data ...any)
	// Ask shows a question with an ok button and Cancel (the default) and
	// reports whether ok was chosen; false when ctx ends first. Choose does
	// the same with several buttons (plus Cancel) and returns the label
	// chosen, "" for Cancel.
	Ask(ctx context.Context, title, message, ok string) bool
	Choose(ctx context.Context, title, message string, buttons []string) string
	// PickFolder, PickFile and PickSaveFile show the system's pickers; "" when
	// cancelled.
	PickFolder(title string) (string, error)
	PickFile(title string, filters ...fileFilter) (string, error)
	PickSaveFile(title, filename string) (string, error)
	// SetTitle and SetBackground change the main window; Raise brings it to
	// the front (unminimized, shown and focused).
	SetTitle(title string)
	SetBackground(c rgba)
	Raise()
	CopyText(text string)
	// OpenURL opens an http(s) link in the default browser.
	OpenURL(link string) error
	// SetMenu installs the native menu (buildMenu); ShowAbout shows the
	// About panel.
	SetMenu(items []menuItem)
	ShowAbout()
	// Quit quits after the host's quit handshake (beforeClose).
	Quit()
}

// rgba is a color of the window (its background before the page paints).
type rgba struct{ R, G, B, A uint8 }

// fileFilter is one choice of file types in a file picker.
type fileFilter struct {
	DisplayName string // "Images (*.png, *.jpg)"
	Pattern     string // semicolon-separated globs: "*.png;*.jpg"
}

// errNoWindow: a picker was asked for where there is no window.
var errNoWindow = errors.New("no window to show a file picker in")

// emit sends an event to the frontend; a no-op before the application runs.
func (a *App) emit(name string, data ...any) {
	a.observeRemote(name, data)
	if a.emitHook != nil {
		a.emitHook(name, data...)
		return
	}
	if a.ui == nil || a.ctx == nil {
		return
	}
	a.ui.Emit(name, data...)
}

// quitContext ends when Flint quits.
func (a *App) quitContext() context.Context {
	if a.ctx == nil {
		return context.Background()
	}
	return a.ctx
}

func (a *App) setWindowTitle(title string) {
	if a.ui != nil {
		a.ui.SetTitle(title)
	}
}

func (a *App) setWindowBackground(c rgba) {
	if a.ui != nil {
		a.ui.SetBackground(c)
	}
}

// raiseWindow brings the window to the front.
func (a *App) raiseWindow() {
	if a.ui != nil {
		a.ui.Raise()
	}
}

// secondLaunch handles `flint <folder>` while Flint already runs: the folder is
// opened (like Open Recent) and the window comes to the front; files named
// (`flint README.md`) open in tabs. With
// `flint --install-extension <dir>` the frontend is asked to install that
// folder, which shows the usual native confirmation.
func (a *App) secondLaunch(args []string, cwd string) {
	args = args[min(1, len(args)):]
	if folder := folderFromArgs(args, cwd); folder != "" {
		a.emit(eventMenuOpenFolder, folder)
	}
	a.openFiles(filesFromArgs(args, cwd))
	if req, ok := extensions.RequestOf(args, cwd); ok {
		a.emit(extensions.EventInstallRequest, req)
	}
	a.raiseWindow()
}

// quit closes the application (the quit handshake has already run).
func (a *App) quit() {
	if a.ui != nil {
		a.ui.Quit()
	}
}

func (a *App) logf(format string, args ...any) { log.Printf("flint: "+format, args...) }

func (a *App) copyText(text string) {
	if a.ui != nil {
		a.ui.CopyText(text)
	}
}

// errNoBrowser: the headless build has no browser to open a link in.
var errNoBrowser = errors.New("not available in the headless build: no browser")

// openURL opens an http(s) link in the default browser.
func (a *App) openURL(link string) error {
	if a.ui == nil {
		if headlessBuild {
			return errNoBrowser
		}
		return nil
	}
	return a.ui.OpenURL(link)
}

// pickFolder shows the native folder picker; "" when cancelled.
func (a *App) pickFolder(title string) (string, error) {
	if a.ui == nil {
		return "", errNoWindow
	}
	return a.ui.PickFolder(title)
}

// pickFile shows the native file picker; "" when cancelled.
func (a *App) pickFile(title string, filters ...fileFilter) (string, error) {
	if a.ui == nil {
		return "", errNoWindow
	}
	return a.ui.PickFile(title, filters...)
}

// pickSaveFile asks where to save a file; "" when cancelled.
func (a *App) pickSaveFile(title, filename string) (string, error) {
	if a.ui == nil {
		return "", errNoWindow
	}
	return a.ui.PickSaveFile(title, filename)
}

// eventFilesDropped carries folders and files dragged into the window.
const eventFilesDropped = "files:dropped"

// DroppedPath is one path dragged from Finder.
type DroppedPath struct {
	Path string `json:"path"`
	Dir  bool   `json:"dir"`
}

// droppedPaths tells folders from files; paths that vanished are left out.
func droppedPaths(paths []string) []DroppedPath {
	out := make([]DroppedPath, 0, len(paths))
	for _, p := range paths {
		info, err := os.Stat(p)
		if err != nil {
			continue
		}
		out = append(out, DroppedPath{Path: p, Dir: info.IsDir()})
	}
	return out
}
