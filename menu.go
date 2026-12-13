package main

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"flint/internal/config"
)

// Events the native menu sends to the frontend.
const (
	eventMenuOpenRecent = "menu:open-recent" // show the Recent Folders popup
	eventMenuOpenFolder = "menu:open-folder" // open the given folder
	eventMenuAddProject = "menu:add-project" // pick a folder to attach to the workspace
	eventMenuSettings   = "menu:settings"    // open the Settings tab (app menu, ⌘,)
	// Help menu: the frontend runs these so they share code with the palette.
	eventMenuReportIssue     = "menu:report-issue"
	eventMenuCopyDiagnostics = "menu:copy-diagnostics"
	eventMenuShowLogs        = "menu:show-logs"
	eventMenuCheckTools      = "menu:check-tools"
	eventMenuCheckUpdates    = "menu:check-updates"
)

// isMac: macOS has an app menu, needs the Edit menu for ⌘C / ⌘V in the web
// view, and lets the menu own its shortcuts. On Linux the web view handles
// Ctrl+C / Ctrl+V itself, and menu accelerators would reach GTK before the
// page, taking Ctrl keys from terminals: the frontend's own keymap
// (lib/commands.ts) runs Ctrl+O, Ctrl+, and the rest there.
var isMac = runtime.GOOS == "darwin"

// menuItem is one entry of the native menu, as data: menu.go decides what
// the menu holds and the UI host draws it (wailsMenu for Wails). Exactly one
// of Separator, Role, Items (a submenu) or Label with Action describes it.
type menuItem struct {
	Label string
	// Shortcut is an accelerator ("CmdOrCtrl+O"), set only where the menu
	// owns shortcuts (macOS, see isMac).
	Shortcut  string
	Action    func()     // runs when the item is chosen; nil for none
	Items     []menuItem // a submenu (non-nil, possibly empty)
	Role      menuRole   // a standard item the system provides
	Separator bool
	Disabled  bool
	Hidden    bool
}

// menuRole names a standard menu item or menu the system provides (macOS).
type menuRole int

const (
	roleNone menuRole = iota
	roleAbout
	roleServicesMenu
	roleHide
	roleHideOthers
	roleShowAll
	roleQuit
	roleEditMenu
	roleWindowMenu
)

var menuSeparator = menuItem{Separator: true}

// submenu is a menu item that opens items.
func submenu(label string, items ...menuItem) menuItem {
	if items == nil {
		items = []menuItem{}
	}
	return menuItem{Label: label, Items: items}
}

// action is a menu item that runs do.
func action(label string, do func()) menuItem { return menuItem{Label: label, Action: do} }

// shortcut sets a menu accelerator where the menu owns shortcuts (macOS).
func shortcut(item menuItem, accel string) menuItem {
	if isMac {
		item.Shortcut = accel
	}
	return item
}

// buildMenu describes the native menu: the menu bar on macOS, the header bar
// menu on Linux. File ▸ Open Recent mirrors the recent-folders list and is
// rebuilt whenever it changes.
func (a *App) buildMenu() []menuItem {
	var m []menuItem
	settings := func() { a.emit(eventMenuSettings) }

	if isMac { // the first submenu is the app menu
		m = append(m, submenu("flint",
			menuItem{Role: roleAbout},
			menuSeparator,
			shortcut(action("Settings…", settings), "CmdOrCtrl+,"),
			menuSeparator,
			menuItem{Role: roleServicesMenu},
			menuSeparator,
			menuItem{Role: roleHide},
			menuItem{Role: roleHideOthers},
			menuItem{Role: roleShowAll},
			menuSeparator,
			menuItem{Role: roleQuit},
			a.stopSessionsItem(),
		))
	}

	file := []menuItem{
		shortcut(action("Open Folder…", func() { a.emit(eventMenuOpenRecent) }), "CmdOrCtrl+O"),
		shortcut(action("Add Folder to Workspace…", func() { a.emit(eventMenuAddProject) }), "CmdOrCtrl+Shift+O"),
		a.recentMenu(),
	}
	if !isMac {
		file = append(file,
			menuSeparator,
			action("Settings…", settings),
			menuSeparator,
			// Not the Quit role: on Linux it registers Ctrl+Q app-wide. App.Quit
			// still asks ShouldQuit (unsaved files) first.
			action("Quit", a.quitApp),
			a.stopSessionsItem(),
		)
	}
	m = append(m, submenu("File", file...))

	if isMac {
		// Without an Edit menu macOS webviews ignore Cmd+C / Cmd+V / Cmd+Z.
		m = append(m, menuItem{Role: roleEditMenu}, menuItem{Role: roleWindowMenu})
	}

	help := []menuItem{
		action("Check Tools…", func() { a.emit(eventMenuCheckTools) }),
		menuSeparator,
		action("Report an Issue…", func() { a.emit(eventMenuReportIssue) }),
		action("Copy Diagnostics", func() { a.emit(eventMenuCopyDiagnostics) }),
		action(showLogsLabel(), func() { a.emit(eventMenuShowLogs) }),
		menuSeparator,
		action("Check for Updates…", func() { a.emit(eventMenuCheckUpdates) }),
	}
	if !isMac { // own item: roles may carry accelerators
		help = append(help, action("About Flint", a.showAbout))
	}
	return append(m, submenu("Help", help...))
}

// stopSessionsLabel names the menu item that quits and ends the background
// terminals; plain Quit leaves them running.
const stopSessionsLabel = "Quit and Stop Background Sessions"

// stopSessionsItem is Quit and Stop Background Sessions, after Quit: hidden
// while background terminals are off, disabled while the host is not
// connected. The menu is rebuilt when the connection changes.
func (a *App) stopSessionsItem() menuItem {
	item := action(stopSessionsLabel, a.quitAndStopSessions)
	item.Hidden = a.background == nil
	item.Disabled = !a.backgroundConnected()
	return item
}

// quitApp quits through Wails, which asks ShouldQuit first.
func (a *App) quitApp() {
	if a.wails != nil {
		a.wails.Quit()
	}
}

// showAbout shows Wails' About dialog.
func (a *App) showAbout() {
	if a.wails != nil {
		a.wails.Menu.ShowAbout()
	}
}

func showLogsLabel() string {
	if isMac {
		return "Show Logs in Finder"
	}
	return "Show Logs in File Manager"
}

// recentMenu is File ▸ Open Recent.
func (a *App) recentMenu() menuItem {
	var items []menuItem
	recent := a.recentFolders()
	for _, path := range recent {
		items = append(items, action(recentLabel(path), func() { a.emit(eventMenuOpenFolder, path) }))
	}
	if len(recent) == 0 {
		items = append(items, menuItem{Label: "No Recent Folders", Disabled: true})
	} else {
		items = append(items, menuSeparator, action("Clear Recently Opened", func() { _ = a.clearRecentFolders() }))
	}
	return submenu("Open Recent", items...)
}

// refreshMenu re-installs the menu after the recent list changed.
func (a *App) refreshMenu() {
	if a.wails == nil {
		return // installed by main at startup
	}
	a.wails.Menu.Set(wailsMenu(a.buildMenu()))
}

// recentLabel is "name — ~/parent/path", like Xcode's Open Recent.
func recentLabel(path string) string {
	name := filepath.Base(path)
	dir := filepath.Dir(path)
	if home, err := os.UserHomeDir(); err == nil {
		if rest, ok := strings.CutPrefix(dir, home); ok {
			dir = "~" + rest
		}
	}
	return name + " — " + dir
}

// forgetRecentFolder removes one entry from the recent list.
func (a *App) forgetRecentFolder(path string) error {
	a.stateMu.Lock()
	next := a.state
	next.RecentFolders = slices.DeleteFunc(slices.Clone(a.state.RecentFolders), func(p string) bool { return p == path })
	err := config.SaveJSON(a.statePath(), next)
	if err == nil {
		a.state = next
	}
	a.stateMu.Unlock()
	if err == nil {
		a.refreshMenu()
	}
	return err
}

// clearRecentFolders empties the recent list.
func (a *App) clearRecentFolders() error {
	a.stateMu.Lock()
	next := a.state
	next.RecentFolders = nil
	err := config.SaveJSON(a.statePath(), next)
	if err == nil {
		a.state = next
	}
	a.stateMu.Unlock()
	if err == nil {
		a.refreshMenu()
	}
	return err
}
