package main

import (
	"slices"
	"strings"
	"testing"
)

// On Linux every menu accelerator becomes an app-wide GTK shortcut that runs
// before the page, so the menu must not carry any (Ctrl+Q, Ctrl+O… belong to
// terminals and the frontend keymap there), including the ones roles bring.
func TestLinuxMenuData(t *testing.T) {
	saved := isMac
	isMac = false
	t.Cleanup(func() { isMac = saved })

	items := (&App{}).buildMenu()
	walkMenu(items, func(it menuItem) {
		if it.Role != roleNone {
			t.Errorf("the Linux menu uses role %d, which may bring its own accelerator", it.Role)
		}
		if it.Shortcut != "" {
			t.Errorf("%q has shortcut %q", it.Label, it.Shortcut)
		}
	})
	for _, label := range []string{"Open Folder…", "Add Folder to Workspace…", "Settings…", "Quit", "About Flint", "Check Tools…", "Show Logs in File Manager"} {
		if find(items, label) == nil {
			t.Errorf("no %q item", label)
		}
	}
}

// The menu's data keeps what the Wails menu had: the macOS app menu with its
// roles and shortcuts, File ▸ Open Recent, and actions that emit the menu's
// events.
func TestMacMenuData(t *testing.T) {
	saved := isMac
	isMac = true
	t.Cleanup(func() { isMac = saved })

	a := &App{}
	var emitted []string
	a.emitHook = func(name string, _ ...any) { emitted = append(emitted, name) }
	items := a.buildMenu()
	var labels []string
	for _, it := range items {
		labels = append(labels, it.Label)
	}
	if got := strings.Join(labels, ","); got != "flint,File,,,Help" {
		t.Fatalf("top level %q, want the app menu, File, Edit and Window roles, Help", got)
	}
	if items[2].Role != roleEditMenu || items[3].Role != roleWindowMenu {
		t.Errorf("the Edit and Window menus are not roles: %+v %+v", items[2], items[3])
	}
	var roles []menuRole
	walkMenu(items[0].Items, func(it menuItem) {
		if it.Role != roleNone {
			roles = append(roles, it.Role)
		}
	})
	if want := []menuRole{roleAbout, roleServicesMenu, roleHide, roleHideOthers, roleShowAll, roleQuit}; !slices.Equal(roles, want) {
		t.Errorf("app menu roles %v, want %v", roles, want)
	}
	open := find(items, "Open Folder…")
	if open == nil || open.Shortcut != "CmdOrCtrl+O" {
		t.Fatalf("Open Folder… = %+v, want ⌘O", open)
	}
	if s := find(items, "Settings…"); s == nil || s.Shortcut != "CmdOrCtrl+," {
		t.Errorf("Settings… = %+v, want ⌘,", s)
	}
	open.Action()
	if len(emitted) != 1 || emitted[0] != eventMenuOpenRecent {
		t.Errorf("Open Folder… emitted %v", emitted)
	}
	if r := find(items, "No Recent Folders"); r == nil || !r.Disabled {
		t.Errorf("an empty Open Recent lacks its disabled item: %+v", r)
	}
	if find(items, "About Flint") != nil || find(items, "Quit") != nil {
		t.Error("the macOS menu has the Linux About or Quit item")
	}
}

// walkMenu calls f on every item, depth first.
func walkMenu(items []menuItem, f func(menuItem)) {
	for _, it := range items {
		f(it)
		walkMenu(it.Items, f)
	}
}

// find returns the first item labelled label that is not a submenu, depth
// first.
func find(items []menuItem, label string) *menuItem {
	for i := range items {
		if items[i].Label == label && items[i].Items == nil {
			return &items[i]
		}
		if found := find(items[i].Items, label); found != nil {
			return found
		}
	}
	return nil
}
