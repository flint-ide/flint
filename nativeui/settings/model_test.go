package settings

import (
	"reflect"
	"strings"
	"testing"

	"gioui.org/io/key"

	isettings "flint/internal/settings"
	"flint/internal/usage"
	"flint/internal/vscodeimport"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/icons"
)

func TestSettingsFileTexts(t *testing.T) {
	p := &isettings.Problem{Key: "editor.fontSize", Message: "font size 40 out of range 8–32"}
	if got := notAppliedText(p); got != "settings.json was not applied: editor.fontSize: font size 40 out of range 8–32. Flint keeps the previous settings." {
		t.Errorf("notAppliedText = %q", got)
	}
	if got := conflictText(nil); !strings.HasPrefix(got, "settings.json was changed outside Flint, so your change was not saved.") {
		t.Errorf("conflictText(nil) = %q", got)
	}
	if got := conflictText([]string{"editor", "theme"}); !strings.Contains(got, "your change to editor, theme was not saved") {
		t.Errorf("conflictText = %q", got)
	}
	r := []Restart{{Key: "sessions.background", When: "after restart"}, {Key: "watchExclude", When: "for folders opened later"}}
	if restartText(r, "sessions.background") != "Takes effect after restart" || restartText(r, "watchExclude") != "Takes effect for folders opened later" || restartText(r, "x") != "" {
		t.Error("restartText")
	}
	if got := restartToast(r); got != "sessions.background takes effect after restart. watchExclude takes effect for folders opened later." {
		t.Errorf("restartToast = %q", got)
	}
	if !isConflict(errorString("settings-changed: x")) || isConflict(nil) || !isInvalid(errorString("settings-invalid: y")) {
		t.Error("error kinds")
	}
}

func TestChangedKeys(t *testing.T) {
	a := isettings.Default()
	b := a.Clone()
	b.Theme = isettings.ThemeLight
	b.Editor.FontSize = 15
	b.Keymap = map[string]string{"git.push": "Mod+P"}
	if got := changedKeys(a, b); !reflect.DeepEqual(got, []string{"editor", "keymap", "theme"}) {
		t.Fatalf("changedKeys = %q", got)
	}
	if got := changedKeys(a, a.Clone()); len(got) != 0 {
		t.Fatalf("no change: %q", got)
	}
}

func TestThemeResolution(t *testing.T) {
	s := isettings.Default()
	if !resolveDark(s, false) {
		t.Error("dark")
	}
	s.Theme = isettings.ThemeSystem
	if resolveDark(s, false) || !resolveDark(s, true) {
		t.Error("system")
	}
	s.Theme = isettings.ThemeCustom
	s.CustomTheme = isettings.CustomTheme{Name: "Paper", Base: isettings.ThemeLight, Colors: map[string]string{"--accent": "#112233"},
		Terminal: map[string]string{"red": "#ff0000"}}
	th := themeFor(s, true)
	if th.Dark || th.Color("--accent").R != 0x11 || th.Terminal["red"].R != 0xff || th.Terminal["cursor"].B != 0x33 {
		t.Fatalf("custom theme not applied: dark=%v accent=%v", th.Dark, th.Color("--accent"))
	}
	s.CustomTheme.Colors = map[string]string{"--nope": "#000000"} // invalid: falls back to the base
	if th := themeFor(s, true); th.Dark || th.Color("--accent").R == 0x11 {
		t.Error("an invalid custom theme was used")
	}
	themes := []Theme{{ID: "a.nord", Custom: isettings.CustomTheme{Source: "a.nord"}}}
	s.CustomTheme.Source = "a.nord"
	if activeThemeID(s, themes) != "a.nord" || activeThemeID(s, nil) != "" {
		t.Error("activeThemeID")
	}
	s.Theme = isettings.ThemeDark
	if activeThemeID(s, themes) != "" {
		t.Error("activeThemeID outside Custom")
	}
	if hasCustomTheme(isettings.CustomTheme{}) || !hasCustomTheme(isettings.CustomTheme{Terminal: map[string]string{"red": "#f00"}}) {
		t.Error("hasCustomTheme")
	}
}

func TestKeySpelling(t *testing.T) {
	for _, c := range []struct {
		keys string
		mac  bool
		want string
	}{
		{"shift+mod+p", false, "Mod+Shift+P"},
		{"Mod+Shift+P", true, "Shift+Mod+P"},
		{"Ctrl+Alt+K", true, "Ctrl+Alt+K"},
		{"Meta+K", false, "Meta+K"},
		{"Mod+Enter", false, "Mod+Enter"},
		{"F5", false, "F5"},
		{"Mod+[", false, "Mod+["},
	} {
		if got, ok := canonicalKeys(c.keys, c.mac); !ok || got != c.want {
			t.Errorf("canonicalKeys(%q, mac=%v) = %q, %v; want %q", c.keys, c.mac, got, ok, c.want)
		}
	}
	if !sameKeys("Ctrl+K", "Mod+K", false) || sameKeys("Ctrl+K", "Mod+K", true) || !sameKeys("", "", false) || sameKeys("", "Mod+K", false) {
		t.Error("sameKeys")
	}
	if !sameKeys("Bogus+K", "Bogus+K", false) || sameKeys("Bogus+K", "Mod+K", false) {
		t.Error("sameKeys of keys that don't parse")
	}
	ev := func(name key.Name, mods key.Modifiers) key.Event {
		return key.Event{Name: name, Modifiers: mods, State: key.Press}
	}
	for _, c := range []struct {
		e    key.Event
		mac  bool
		want string
	}{
		{ev("K", key.ModCtrl), false, "Mod+K"},
		{ev("K", key.ModCommand|key.ModShift), true, "Shift+Mod+K"},
		{ev("K", 0), false, ""},            // types text
		{ev("K", key.ModShift), false, ""}, // still types
		{ev(key.NameF5, 0), false, "F5"},   // may stand alone
		{ev(key.NameCtrl, key.ModCtrl), false, ""},
		{ev(key.NameReturn, key.ModCtrl), false, "Mod+Enter"},
		{ev(key.NameSpace, 0), false, ""},
		{ev("K", key.ModSuper), false, "Meta+K"},
	} {
		if got := keysFromEvent(c.e, c.mac); got != c.want {
			t.Errorf("keysFromEvent(%v, mac=%v) = %q, want %q", c.e, c.mac, got, c.want)
		}
	}
}

func TestKeymapLayer(t *testing.T) {
	push := shell.Command{ID: "git.push", Title: "Push…", Category: "Git", Keys: "Mod+Shift+K"}
	commit := shell.Command{ID: "git.commit", Title: "Commit…", Category: "Git", Keys: "Mod+K"}
	find := shell.Command{ID: "editor.find", Title: "Find", Category: "Editor", HintKeys: "Mod+F"}
	list := []shell.Command{push, commit, find}
	m := map[string]string{}

	k := "Mod+K"
	m = withOverride(m, push, &k, false)
	if m["git.push"] != "Mod+K" || !isOverridden(push, m, false) || effectiveKeys(push, m) != "Mod+K" {
		t.Fatalf("override: %v", m)
	}
	if c := keyConflicts("Ctrl+K", "git.push", list, m, false); len(c) != 1 || c[0].ID != "git.commit" {
		t.Fatalf("conflicts %v", c)
	}
	def := "Shift+Mod+K"
	if m2 := withOverride(m, push, &def, false); len(m2) != 0 {
		t.Fatalf("setting the default keys kept an entry: %v", m2)
	}
	if m2 := withOverride(m, push, nil, false); len(m2) != 0 {
		t.Fatalf("reset kept an entry: %v", m2)
	}
	none := ""
	m3 := withOverride(nil, commit, &none, false)
	if effectiveKeys(commit, m3) != "" || shownKeys(commit, m3) != "" || !isOverridden(commit, m3, false) {
		t.Fatal("removing a shortcut")
	}
	if isRebindable(find) || shownKeys(find, map[string]string{"editor.find": "Mod+G"}) != "Mod+F" {
		t.Fatal("hint keys are not rebindable")
	}
	sorted := sortCommands(list)
	if sorted[0].ID != "editor.find" || sorted[1].ID != "git.commit" {
		t.Fatalf("sorted %v", sorted)
	}
	if got := filterCommands(list, nil, "git ctrl+shift+k", false); len(got) != 1 || got[0].ID != "git.push" {
		t.Fatalf("filter by shown keys: %v", got)
	}
	if got := filterCommands(list, nil, "mod+f", false); len(got) != 1 || got[0].ID != "editor.find" {
		t.Fatalf("filter by keys as written: %v", got)
	}
	if got := filterCommands(list, nil, "  ", false); len(got) != 3 {
		t.Fatal("empty query")
	}
}

func TestParsers(t *testing.T) {
	scopes, invalid := parseScopes("repo, read:org workflow repo Bad")
	if !reflect.DeepEqual(scopes, []string{"repo", "read:org", "workflow"}) || !reflect.DeepEqual(invalid, []string{"Bad"}) {
		t.Fatalf("parseScopes %q %q", scopes, invalid)
	}
	prices, bad := parsePrices("gpt-5-codex 1.25 10 0.125\n# comment\nm2 1 2 0 4 # cache write\nm3\nm4 1 2 3 4 5\nm5 x 1")
	if len(prices) != 2 || prices["gpt-5-codex"] != (usage.Price{In: 1.25, Out: 10, CacheRead: 0.125}) || prices["m2"].CacheWrite != 4 {
		t.Fatalf("prices %+v", prices)
	}
	if !reflect.DeepEqual(bad, []string{"m3", "m4 1 2 3 4 5", "m5 x 1"}) {
		t.Fatalf("invalid %q", bad)
	}
	if got := formatPrices(prices); got != "gpt-5-codex 1.25 10 0.125\nm2 1 2 0 4" {
		t.Fatalf("formatPrices %q", got)
	}
	ex, badEx := parseLines("dist\n .cache \n\ndist\na/b\n!x\n*.egg-info", validWatchExclude, 100)
	if !reflect.DeepEqual(ex, []string{"dist", ".cache", "*.egg-info"}) || !reflect.DeepEqual(badEx, []string{"a/b", "!x"}) {
		t.Fatalf("parseLines %q %q", ex, badEx)
	}
	if many, over := parseLines("a\nb\nc", validWatchExclude, 2); len(many) != 2 || len(over) != 1 {
		t.Fatal("parseLines max")
	}
	if got := parseArgs(" -l \n\n--x\n"); !reflect.DeepEqual(got, []string{"-l", "--x"}) {
		t.Fatalf("parseArgs %q", got)
	}
	args := parseShellArgs(`-NoLogo "two words" ""`)
	if !reflect.DeepEqual(args, []string{"-NoLogo", "two words", ""}) {
		t.Fatalf("parseShellArgs %q", args)
	}
	if got := formatShellArgs(args); got != `-NoLogo "two words" ""` {
		t.Fatalf("formatShellArgs %q", got)
	}
	if !validGitHubHost("ghe.example.com:8443") || validGitHubHost("bad host") || validGitHubHost("x:99999") || !validClientID("") || validClientID("a b") {
		t.Fatal("GitHub checks")
	}
}

func TestImportHelpers(t *testing.T) {
	items := []vscodeimport.Item{
		{Kind: "keybinding", Name: "workbench.action.quickOpen", Value: "Mod+K", Target: "nav.goToFile"},
		{Kind: "setting", Name: "editor.fontSize", Value: "14 px", Target: "Editor ▸ Font size"},
		{Kind: "weird", Name: "x"},
	}
	groups := groupByKind(items, func(it vscodeimport.Item) string { return it.Kind })
	if len(groups) != 3 || groups[0].Title != "Settings" || groups[1].Title != "Keyboard shortcuts" || groups[2].Title != "Other" {
		t.Fatalf("groups %+v", groups)
	}
	next := importedKeymap(items, map[string]string{"git.push": "Mod+P"})
	if next["nav.goToFile"] != "Mod+K" || next["git.push"] != "Mod+P" {
		t.Fatalf("importedKeymap %v", next)
	}
	cmds := []shell.Command{{ID: "nav.goToFile", Title: "Go to File…", Keys: "Mod+P"}, {ID: "git.commit", Title: "Commit…", Keys: "Mod+K"}}
	if commandTitle("nav.goToFile", cmds) != "Go to File…" || commandTitle("x.y", cmds) != "x.y" {
		t.Fatal("commandTitle")
	}
	if got := keybindingNote(items[0], cmds, next, false); got != "Ctrl+K — also Commit…" {
		t.Fatalf("keybindingNote %q", got)
	}
}

// An unknown icon name draws the "puzzle" fallback, so every name the area
// uses must exist.
func TestIconNamesExist(t *testing.T) {
	for _, name := range []string{"search", "reset", "close", "settings", "chevronRight", "chevronDown"} {
		if _, ok := icons.Get(name); !ok {
			t.Errorf("icon %q does not exist", name)
		}
	}
}
