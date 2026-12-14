//go:build gio && !headless

package main

// The native menu's items (buildMenu, installed with uiHost.SetMenu) as
// commands of the native window's command palette (gioUI.setMenu): the
// window has no menu bar of its own yet.

// command is a menu item that runs something.
type command struct {
	// label is what is shown and matched: the menu path, "File › Open Recent › api".
	label string
	run   func()
}

// menuSep separates the levels of a menu path.
const menuSep = " › " // in the Go font, which has no ▸

// menuCommands flattens the menu into commands: every item with an action,
// labelled with its path. Separators, hidden and disabled items are left out.
// Of the standard items (roles, macOS), About runs about and Quit runs quit;
// the others (Services, Hide, the Edit and Window menus) are the system's
// and have no command here.
func menuCommands(items []menuItem, about, quit func()) []command {
	var out []command
	var walk func(items []menuItem, prefix string)
	walk = func(items []menuItem, prefix string) {
		for _, it := range items {
			switch {
			case it.Separator, it.Hidden, it.Disabled:
			case it.Role == roleAbout && about != nil:
				out = append(out, command{label: prefix + "About Flint", run: about})
			case it.Role == roleQuit && quit != nil:
				out = append(out, command{label: prefix + "Quit", run: quit})
			case it.Role != roleNone:
			case it.Items != nil:
				walk(it.Items, prefix+it.Label+menuSep)
			case it.Action != nil:
				out = append(out, command{label: prefix + it.Label, run: it.Action})
			}
		}
	}
	walk(items, "")
	return out
}
