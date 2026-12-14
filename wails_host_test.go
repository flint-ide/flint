//go:build !headless && !gio

package main

import (
	"testing"

	"github.com/wailsapp/wails/v3/pkg/application"
)

// The Wails menu made from the Linux menu's data carries no accelerator and
// no role (see TestLinuxMenuData).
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
	if item := m.FindByLabel("No Recent Folders"); item == nil || item.Enabled() {
		t.Errorf("No Recent Folders is %v", item)
	}
	if item := m.FindByLabel(stopSessionsLabel); item == nil || !item.Hidden() {
		t.Errorf("%s is %v without background terminals", stopSessionsLabel, item)
	}
}

// Every role the menu's data uses has its Wails role. (The macOS menu itself
// needs a running Wails app for its roles, so it is not built here.)
func TestWailsRolesCoverMenuRoles(t *testing.T) {
	saved := isMac
	isMac = true
	t.Cleanup(func() { isMac = saved })

	walkMenu((&App{}).buildMenu(), func(it menuItem) {
		if _, ok := wailsRoles[it.Role]; it.Role != roleNone && !ok {
			t.Errorf("role %d has no Wails role", it.Role)
		}
	})
}
