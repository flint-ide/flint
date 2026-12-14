package extensions

import (
	"flint/internal/extensions/host"
	fext "flint/internal/features/extensions"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

// What each extension contributes besides its panels: commands, status
// items and the toggles of its decoration sets (store.ts
// syncContributions, model.ts extensionParts).

type contribution struct {
	key      string
	withdraw func()
}

// syncContributions brings the contributions in line with the list: added,
// replaced or withdrawn per extension.
func (a *Area) syncContributions(list []host.Info) {
	wanted := map[string]host.Info{}
	for _, i := range list {
		if contributes(i) {
			wanted[i.ID] = i
		}
	}
	for id, have := range a.contrib {
		if i, ok := wanted[id]; !ok || contributionKey(i) != have.key {
			have.withdraw()
			delete(a.contrib, id)
			delete(a.conflicts, id)
		}
	}
	for _, i := range list { // in list order, so shortcut conflicts are stable
		if _, ok := wanted[i.ID]; !ok || a.contrib[i.ID] != nil {
			continue
		}
		a.contrib[i.ID] = &contribution{key: contributionKey(i), withdraw: a.contribute(i)}
	}
}

// contribute registers one extension's commands, status items and
// decoration-set toggles; the function returned takes them back.
func (a *Area) contribute(info host.Info) (withdraw func()) {
	var offs []func()
	var conflicts []string
	for _, c := range info.Commands {
		keys := c.Keys
		if keys != "" {
			if why := shortcutConflict(a.s.Commands, keys, c.ID); why != "" {
				conflicts = append(conflicts, c.Title+": "+keys+" "+why+", so it has no shortcut (set one in Settings ▸ Keymap)")
				keys = ""
			}
		}
		category := c.Category
		if category == "" {
			category = info.Name
		}
		ext, id := info.ID, c.ID
		cmd := shell.Command{ID: c.ID, Title: c.Title, Category: category, Keys: keys,
			Keywords: "extension " + info.Name, Run: func() { a.run(ext, id, nil) }}
		offs = append(offs, a.s.Commands.Register(cmd))
	}
	for _, st := range info.StatusItems {
		ext, item := info.ID, st.ID
		cur := func() host.StatusText { return a.status[ext][item] }
		offs = append(offs, a.s.AddStatusItem(shell.BarItem{ID: "extension." + ext + "." + item, Side: shell.Right, Order: Order + st.Order,
			Text: func() string { return cur().Text },
			Color: func() string {
				switch cur().Severity {
				case "warning":
					return "--accent"
				case "error":
					return "--danger"
				}
				return ""
			},
			Tooltip: func() string {
				if t := cur(); t.Tooltip != "" {
					return t.Tooltip
				} else if t.Command != "" {
					return t.Text
				}
				return ""
			},
			OnClick: func() {
				if c := cur().Command; c != "" {
					a.run(ext, c, nil)
				}
			}}))
	}
	for _, set := range info.DecorationSets {
		set := set
		offs = append(offs, a.s.Commands.Register(shell.Command{ID: set.ID + ".toggle", Title: "Toggle " + set.Title + " in Editors",
			Category: info.Name, Keywords: "extension " + info.Name + " decorations marks gutter hints show hide",
			Run: func() { a.toggleSet(set.ID, set.Default) }}))
	}
	a.conflicts[info.ID] = conflicts
	return func() {
		for _, off := range offs {
			off()
		}
	}
}

// toggleSet turns a decoration set on or off (settings.ts withDecorationSet).
func (a *Area) toggleSet(set string, byDefault bool) {
	a.updateSettings(func(s fext.Settings) fext.Settings {
		s.Decorations = withDecorationSet(s.Decorations, set, !setEnabled(s, set, byDefault), byDefault)
		return s
	})
}

// Conflicts are the default shortcuts left out for an extension, and why.
func (a *Area) Conflicts(id string) []string { return a.conflicts[id] }

// openTerminal is extensions:openTerminal (checked by Go): a terminal tab
// typing the extension's command (store.ts openExtensionTerminal).
func (a *Area) openTerminal(e OpenTerminal) {
	cwd := e.Cwd
	if cwd == "" {
		cwd = a.s.ActiveRoot()
	}
	tag := e.Tag
	if tag == "" {
		tag = a.name(e.Extension)
	}
	r := terminals.NewRequest{Cwd: cwd, Title: e.Title, Env: e.Env, Tag: tag}
	if len(e.Command) > 0 {
		r.Input = shellCommand(e.Command)
	}
	if !a.s.Bus.Publish(r) {
		a.s.Toast("Terminals are not in the native window", shell.ToastError)
	}
}

// registerCommands registers the area's own commands (index.ts).
func (a *Area) registerCommands() {
	a.s.Commands.RegisterAll(
		shell.Command{ID: "extensions.show", Title: "Show Extensions", Category: "Extensions",
			Keywords: "extension plugin installed manage list settings marketplace repository", Run: func() { a.mgr.open("") }},
		shell.Command{ID: "extensions.install", Title: "Install Extension from Folder…", Category: "Extensions",
			Keywords: "extension plugin add", Run: a.InstallFromFolder},
		shell.Command{ID: "extensions.browseIndex", Title: "Browse Extensions", Category: "Extensions",
			Keywords: "extension plugin index signed download install prebuilt", Run: func() {
				a.mgr.open("")
				a.mgr.fetchIndex(nil)
			}},
		shell.Command{ID: "extensions.checkUpdates", Title: "Check for Extension Updates", Category: "Extensions",
			Keywords: "extension plugin index update upgrade new version", Run: a.mgr.checkUpdates},
		shell.Command{ID: "extensions.refreshSources", Title: "Refresh Extension Sources", Category: "Extensions",
			Keywords: "extension plugin source catalog repository index fetch refresh", Run: a.mgr.refreshAllSources},
		shell.Command{ID: "extensions.quickFix", Title: "Show Extension Quick Fixes", Category: "Extensions", Keys: "Alt+Shift+Enter",
			Keywords: "extension decoration fix action lightbulb intention", When: a.hasActiveEditor, Run: a.ShowQuickFixes},
		shell.Command{ID: "extensions.toggleDecorations", Title: "Toggle Extension Decorations in This Editor", Category: "Extensions",
			Keywords: "extension decoration marks gutter hints hide show", When: a.hasActiveEditor, Run: a.ToggleDecorations},
	)
}
