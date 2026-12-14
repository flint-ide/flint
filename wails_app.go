//go:build !headless && !gio

package main

import (
	"context"
	"sync"
	"sync/atomic"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"

	"flint/internal/settings"
)

// The Wails host: the window, its dialogs, menu and events, and the one
// place Flint talks to the Wails runtime (docs/design/ui-host.md). The
// backend sees it only as App.ui; main.go builds it.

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

// wailsHost is the uiHost of the desktop and server builds.
type wailsHost struct {
	app    *application.App
	window application.Window // the main window; nil until main has made it
	// pageLoaded is set once the window's page has loaded (window_darwin.go).
	pageLoaded atomic.Bool
}

var _ uiHost = (*wailsHost)(nil)

func (h *wailsHost) Emit(name string, data ...any) { h.app.Event.Emit(name, data...) }

// Ask shows a native question over the main window. Go shows it and reads
// the click, so no code in the web view can answer or skip it. Cancel is the
// default button: Return doesn't run anything. It waits as long as the
// dialog is on screen: a dialog can't be closed from code, so it stays until
// the user answers it, or ctx ends (false then).
func (h *wailsHost) Ask(ctx context.Context, title, message, ok string) bool {
	answer := make(chan bool, 1)
	d := h.app.Dialog.Question().SetTitle(title).SetMessage(message)
	d.AddButton(ok).OnClick(func() { answer <- true })
	cancel := d.AddButton("Cancel").OnClick(func() { answer <- false })
	d.SetDefaultButton(cancel)
	d.SetCancelButton(cancel)
	if h.window != nil {
		d.AttachToWindow(h.window)
	}
	d.Show()
	select {
	case yes := <-answer:
		return yes
	case <-ctx.Done():
	}
	return false
}

// Choose shows a native question with buttons (plus Cancel, the default) and
// returns the button chosen, "" for Cancel; it waits like Ask.
func (h *wailsHost) Choose(ctx context.Context, title, message string, buttons []string) string {
	answer := make(chan string, 1)
	d := h.app.Dialog.Question().SetTitle(title).SetMessage(message)
	for _, b := range buttons {
		d.AddButton(b).OnClick(func() { answer <- b })
	}
	cancel := d.AddButton("Cancel").OnClick(func() { answer <- "" })
	d.SetDefaultButton(cancel)
	d.SetCancelButton(cancel)
	if h.window != nil {
		d.AttachToWindow(h.window)
	}
	d.Show()
	select {
	case b := <-answer:
		return b
	case <-ctx.Done():
	}
	return ""
}

func (h *wailsHost) PickFolder(title string) (string, error) {
	return h.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:                title,
		CanChooseDirectories: true,
		CanCreateDirectories: true,
		Window:               h.window,
	}).PromptForSingleSelection()
}

func (h *wailsHost) PickFile(title string, filters ...fileFilter) (string, error) {
	var wf []application.FileFilter
	for _, f := range filters {
		wf = append(wf, application.FileFilter{DisplayName: f.DisplayName, Pattern: f.Pattern})
	}
	return h.app.Dialog.OpenFileWithOptions(&application.OpenFileDialogOptions{
		Title:          title,
		CanChooseFiles: true,
		Filters:        wf,
		Window:         h.window,
	}).PromptForSingleSelection()
}

func (h *wailsHost) PickSaveFile(title, filename string) (string, error) {
	return h.app.Dialog.SaveFileWithOptions(&application.SaveFileDialogOptions{
		Title:                title,
		Filename:             filename,
		CanCreateDirectories: true,
		Window:               h.window,
	}).PromptForSingleSelection()
}

func (h *wailsHost) SetTitle(title string) {
	if h.window != nil {
		h.window.SetTitle(title)
	}
}

func (h *wailsHost) SetBackground(c rgba) {
	if h.window != nil {
		h.window.SetBackgroundColour(wailsRGBA(c))
	}
}

func (h *wailsHost) Raise() {
	if h.window != nil {
		h.window.UnMinimise()
		h.window.Show()
		h.window.Focus()
	}
}

func (h *wailsHost) CopyText(text string)      { h.app.Clipboard.SetText(text) }
func (h *wailsHost) OpenURL(link string) error { return h.app.Browser.OpenURL(link) }
func (h *wailsHost) SetMenu(items []menuItem)  { h.app.Menu.Set(wailsMenu(items)) }
func (h *wailsHost) ShowAbout()                { h.app.Menu.ShowAbout() }

// Quit quits through Wails, which asks ShouldQuit (beforeClose) first.
func (h *wailsHost) Quit() { h.app.Quit() }

func wailsRGBA(c rgba) application.RGBA {
	return application.RGBA{Red: c.R, Green: c.G, Blue: c.B, Alpha: c.A}
}

// macAppearance is the native appearance for a theme (startupAppearance).
func macAppearance(theme string) application.MacAppearanceType {
	switch theme {
	case settings.ThemeLight:
		return application.NSAppearanceNameAqua
	case settings.ThemeSystem:
		return application.DefaultAppearance
	}
	return application.NSAppearanceNameDarkAqua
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
