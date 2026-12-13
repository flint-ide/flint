package main

import (
	"context"
	"errors"
	"log"
	"os"
	"sync"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"flint/internal/features/extensions"
)

// The few places Flint talks to the Wails runtime, so the bound APIs only see
// App methods: emit, window title and background, dialogs, quit.

// lifecycle is registered as a Wails service to start and stop the App with the
// application (it binds no methods).
type lifecycle struct{ app *App }

func (l *lifecycle) ServiceStartup(ctx context.Context, _ application.ServiceOptions) error {
	l.app.startup(ctx)
	return nil
}

func (l *lifecycle) ServiceShutdown() error {
	l.app.shutdown()
	return nil
}

// emit sends an event to the frontend; a no-op before the application runs.
func (a *App) emit(name string, data ...any) {
	a.observeRemote(name, data)
	if a.emitHook != nil {
		a.emitHook(name, data...)
		return
	}
	if a.wails == nil || a.ctx == nil {
		return
	}
	a.wails.Event.Emit(name, data...)
}

// followForeground tells attention whether Flint is in front: the main
// window's focus everywhere, and on macOS whether the app is the active one
// (a question shown as a sheet takes the window's focus, not the app's).
// Wails runs each listener in a goroutine of its own, so two events can be
// handled in the reverse order they happened: a listener does not trust its
// event but asks the window (IsFocused runs on the main thread and waits for
// it, which is safe from these goroutines), one listener at a time. The app's
// activation can't be asked; a focused window proves it, whatever the event
// says. The state is read once more after the window is shown
// (refreshForeground). The server build's window never sends these events:
// it counts as in front.
func (a *App) followForeground(app *application.App, win *application.WebviewWindow) {
	var mu sync.Mutex
	a.refreshForeground = func(active *bool) {
		mu.Lock()
		defer mu.Unlock()
		focused := win.IsFocused()
		a.attn.setFocused(focused)
		if active != nil {
			a.attn.setActive(*active || focused)
		}
	}
	yes, no := true, false
	win.OnWindowEvent(events.Common.WindowFocus, func(*application.WindowEvent) {
		a.refreshForeground(nil)
		go a.reloadSettings() // an edit made elsewhere, also where the file isn't watched
	})
	win.OnWindowEvent(events.Common.WindowLostFocus, func(*application.WindowEvent) { a.refreshForeground(nil) })
	app.Event.OnApplicationEvent(events.Mac.ApplicationDidBecomeActive, func(*application.ApplicationEvent) { a.refreshForeground(&yes) })
	app.Event.OnApplicationEvent(events.Mac.ApplicationDidResignActive, func(*application.ApplicationEvent) { a.refreshForeground(&no) })
}

func (a *App) setWindowTitle(title string) {
	if a.window != nil {
		a.window.SetTitle(title)
	}
}

func (a *App) setWindowBackground(c application.RGBA) {
	if a.window != nil {
		a.window.SetBackgroundColour(c)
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
	if a.window != nil {
		a.window.UnMinimise()
		a.window.Show()
		a.window.Focus()
	}
}

// quit closes the application (the quit handshake has already run).
func (a *App) quit() {
	if a.wails != nil {
		a.wails.Quit()
	}
}

func (a *App) logf(format string, args ...any) { log.Printf("flint: "+format, args...) }

func (a *App) copyText(text string) {
	if a.wails != nil {
		a.wails.Clipboard.SetText(text)
	}
}

// errNoBrowser: the headless build has no browser to open a link in.
var errNoBrowser = errors.New("not available in the headless build: no browser")

// openURL opens an http(s) link in the default browser.
func (a *App) openURL(link string) error {
	if a.wails == nil {
		if headlessBuild {
			return errNoBrowser
		}
		return nil
	}
	return a.wails.Browser.OpenURL(link)
}

// pickFolder shows the native folder picker; "" when cancelled.
func (a *App) pickFolder(title string) (string, error) {
	return a.wails.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                title,
		CanChooseDirectories: true,
		CanCreateDirectories: true,
		Window:               a.window,
	}).PromptForSingleSelection()
}

// pickFile shows the native file picker; "" when cancelled.
func (a *App) pickFile(title string, filters ...application.FileFilter) (string, error) {
	return a.wails.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:          title,
		CanChooseFiles: true,
		Filters:        filters,
		Window:         a.window,
	}).PromptForSingleSelection()
}

// pickSaveFile asks where to save a file; "" when cancelled.
func (a *App) pickSaveFile(title, filename string) (string, error) {
	return a.wails.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		Title:                title,
		Filename:             filename,
		CanCreateDirectories: true,
		Window:               a.window,
	}).PromptForSingleSelection()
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

// wailsRoles are the Wails roles of the standard menu items.
var wailsRoles = map[menuRole]application.Role{
	roleAbout:        application.About,
	roleServicesMenu: application.ServicesMenu,
	roleHide:         application.Hide,
	roleHideOthers:   application.HideOthers,
	roleShowAll:      application.ShowAll,
	roleQuit:         application.Quit,
	roleEditMenu:     application.EditMenu,
	roleWindowMenu:   application.WindowMenu,
}

// wailsMenu turns the menu's data (buildMenu) into a Wails menu.
func wailsMenu(items []menuItem) *application.Menu {
	m := application.NewMenu()
	addWailsMenuItems(m, items)
	return m
}

func addWailsMenuItems(m *application.Menu, items []menuItem) {
	for _, it := range items {
		switch {
		case it.Separator:
			m.AddSeparator()
		case it.Role != roleNone:
			m.AddRole(wailsRoles[it.Role])
		case it.Items != nil:
			addWailsMenuItems(m.AddSubmenu(it.Label), it.Items)
		default:
			item := m.Add(it.Label)
			if it.Shortcut != "" {
				item.SetAccelerator(it.Shortcut)
			}
			if do := it.Action; do != nil {
				item.OnClick(func(*application.Context) { do() })
			}
			item.SetEnabled(!it.Disabled)
			item.SetHidden(it.Hidden)
		}
	}
}
