package todo

import (
	"strings"

	"gioui.org/layout"

	ftodo "flint/internal/features/todo"
	isettings "flint/internal/settings"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
)

// Settings ▸ TODO List (features/todo/TodoSection.tsx): the folders the scan
// skips, the "todoExclude" key.

// SettingsPage is the page's id (OpenRequest).
const SettingsPage = "todo"

func (a *Area) addSettingsPage() {
	settings.AddPage(a.s, settings.Page{ID: SettingsPage, Title: "TODO List", Order: 130, Rows: a.settingsRows, Shown: a.loadAutoExcluded})
}

// loadAutoExcluded asks for the folder names skipped by name.
func (a *Area) loadAutoExcluded() {
	shell.Go(a.s, func() ([]string, error) { return a.b.AutoExcluded(), nil }, func(names []string, _ error) {
		a.auto = names
	})
}

// commitExclude saves the patterns.
func commitExclude(f *settings.Form, patterns []string) {
	f.Update(func(s *isettings.Settings) { *s = ftodo.Exclude.With(*s, patterns) })
}

// editExclude is what leaving the field with text does: the save, if the
// patterns are valid and new, else the text under the field.
func editExclude(f *settings.Form, saved, text string) (save func(), errText string) {
	patterns, invalid := settings.ParseExcludes(text)
	if len(invalid) > 0 {
		return nil, "Not allowed: " + strings.Join(invalid, ", ") + " (no leading ! or commas)"
	}
	if strings.Join(patterns, "\n") == saved {
		return nil, ""
	}
	return func() { commitExclude(f, patterns) }, ""
}

func (a *Area) settingsRows(f *settings.Form) []layout.Widget {
	saved := strings.Join(ftodo.Exclude.Get(f.Settings()), "\n")
	auto := ""
	if len(a.auto) > 0 {
		auto = ": " + strings.Join(a.auto, ", ")
	}
	return []layout.Widget{
		f.H2("TODO List"),
		f.Row("Excluded folders", "One per line, as in .gitignore: docs/legacy, /generated, *.min.js. Saved when you leave the field.",
			f.Lines("exclude", saved, "docs/legacy\n*.min.js", false, func(text string) (func(), string) { return editExclude(f, saved, text) })),
		f.H3("Always skipped"),
		f.Note("Dependency, cache and build folders at any depth" + auto + ". Also Python environments of any name (a folder with pyvenv.cfg or conda-meta, e.g. .env), folders tagged with CACHEDIR.TAG (Cargo's target, tool caches), and target, build or _build next to Cargo.toml, pom.xml, build.gradle or mix.exs. Files ignored by .gitignore are skipped too."),
	}
}
