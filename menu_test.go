package main

import (
	"strings"
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// On Linux every menu accelerator becomes an app-wide GTK shortcut that runs
// before the page, so the menu must not carry any (Ctrl+Q, Ctrl+O… belong to
// terminals and the frontend keymap there), including the ones roles bring.
func TestLinuxMenuHasNoAccelerators(t *testing.T) {
	saved := isMac
	isMac = false
	t.Cleanup(func() { isMac = saved })

	m := wailsMenu((&App{}).buildMenu())
	for _, role := range []application.Role{application.Quit, application.About, application.EditMenu, application.WindowMenu, application.ServicesMenu} {
		if m.FindByRole(role) != nil {
			t.Errorf("the Linux menu uses role %v, which may bring its own accelerator", role)
		}
	}
	for _, label := range []string{"Open Folder…", "Add Folder to Workspace…", "Settings…", "Quit", "About Flint", "Check Tools…", "Show Logs in File Manager"} {
		item := m.FindByLabel(label)
		if item == nil {
			t.Errorf("no %q item", label)
			continue
		}
		if acc := item.GetAccelerator(); acc != "" {
			t.Errorf("%q has accelerator %q", label, acc)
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
	open := find(items, "Open Folder…")
	if open == nil || open.Shortcut != "CmdOrCtrl+O" {
		t.Fatalf("Open Folder… = %+v, want ⌘O", open)
	}
	open.Action()
	if len(emitted) != 1 || emitted[0] != eventMenuOpenRecent {
		t.Errorf("Open Folder… emitted %v", emitted)
	}
	if r := find(items, "No Recent Folders"); r == nil || !r.Disabled {
		t.Errorf("an empty Open Recent lacks its disabled item: %+v", r)
	}
	if s := find(items, stopSessionsLabel); s == nil || !s.Hidden {
		t.Errorf("%s is shown without background terminals: %+v", stopSessionsLabel, s)
	}

	// The Wails menu of macOS needs a running app for its roles (see
	// TestStopSessionsMenuItem), so only the mapping is checked here.
	var roles func([]menuItem)
	roles = func(items []menuItem) {
		for _, it := range items {
			if _, ok := wailsRoles[it.Role]; it.Role != roleNone && !ok {
				t.Errorf("role %d has no Wails role", it.Role)
			}
			roles(it.Items)
		}
	}
	roles(items)
}

// find returns the first item labelled label, depth first.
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
