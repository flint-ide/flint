package settings

import (
	"encoding/json"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"

	"gioui.org/io/key"

	isettings "flint/internal/settings"
	"flint/internal/usage"
	"flint/nativeui/shell"
	"flint/nativeui/theme"
)

// The pure parts of the Settings tab, ported from the web UI's
// lib/settingsFile.ts, lib/commands.ts (the keymap layer),
// lib/vscodeImport.ts, lib/usageSettings.ts, lib/githubSettings.ts,
// lib/settings.ts and lib/contributedThemes.ts. Nothing here draws or calls
// the backend.

// ---- settings.json as a file (lib/settingsFile.ts) ----

// notAppliedText is the banner's and the toast's sentence for a file that
// was not applied.
func notAppliedText(p *isettings.Problem) string {
	return "settings.json was not applied: " + p.Error() + ". Flint keeps the previous settings."
}

// isConflict: a save refused because settings.json changed outside Flint
// (main's ErrSettingsChanged).
func isConflict(err error) bool {
	return err != nil && strings.Contains(err.Error(), "settings-changed:")
}

// isInvalid: a save refused because settings.json cannot be applied.
func isInvalid(err error) bool {
	return err != nil && strings.Contains(err.Error(), "settings-invalid:")
}

// conflictText is the toast after a refused save; keys are what the user
// changed in the tab.
func conflictText(keys []string) string {
	what := "your change"
	if len(keys) > 0 {
		what = "your change to " + strings.Join(keys, ", ")
	}
	return "settings.json was changed outside Flint, so " + what + " was not saved. The Settings tab now shows the file; make the change again."
}

// changedKeys are the top-level keys of settings.json whose values differ
// between a and b, sorted.
func changedKeys(a, b isettings.Settings) []string {
	ma, mb := topLevel(a), topLevel(b)
	keys := map[string]bool{}
	for k := range ma {
		keys[k] = true
	}
	for k := range mb {
		keys[k] = true
	}
	var out []string
	for k := range keys {
		if !sameJSON(ma[k], mb[k]) {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func topLevel(s isettings.Settings) map[string]json.RawMessage {
	data, err := json.Marshal(s)
	if err != nil {
		return nil
	}
	var m map[string]json.RawMessage
	_ = json.Unmarshal(data, &m)
	return m
}

func sameJSON(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	var va, vb any
	if json.Unmarshal(a, &va) != nil || json.Unmarshal(b, &vb) != nil {
		return string(a) == string(b)
	}
	ca, _ := json.Marshal(va) // maps marshal sorted: equal values, equal text
	cb, _ := json.Marshal(vb)
	return string(ca) == string(cb)
}

// restartText is the note next to a field whose value is saved but not in
// use yet ("" when it is in use).
func restartText(restart []Restart, key string) string {
	for _, r := range restart {
		if r.Key == key {
			if r.When == "after restart" {
				return "Takes effect after restart"
			}
			return "Takes effect " + r.When
		}
	}
	return ""
}

// restartToast is the toast's text after an external edit changed values
// read once.
func restartToast(restart []Restart) string {
	parts := make([]string, len(restart))
	for i, r := range restart {
		parts[i] = r.Key + " takes effect " + r.When + "."
	}
	return strings.Join(parts, " ")
}

// ---- themes (lib/themeMode.ts, lib/contributedThemes.ts) ----

// resolveDark is the palette to use: System follows the system, Custom its
// base palette.
func resolveDark(s isettings.Settings, systemDark bool) bool {
	switch s.Theme {
	case isettings.ThemeSystem:
		return systemDark
	case isettings.ThemeCustom:
		return s.CustomTheme.Base != isettings.ThemeLight
	case isettings.ThemeLight:
		return false
	}
	return true
}

// themeFor is the palette of these settings: the built-in dark or light one,
// or the custom theme over its base when Theme is Custom (store/settings.ts
// themeCssVars; theme.FromCustom does the terminal part of
// lib/terminalTheme.ts). A custom theme that doesn't validate falls back to
// its base palette.
func themeFor(s isettings.Settings, systemDark bool) *theme.Theme {
	dark := resolveDark(s, systemDark)
	if s.Theme == isettings.ThemeCustom {
		if t, err := theme.FromCustom(s.CustomTheme); err == nil {
			return t
		}
	}
	return theme.Default(dark)
}

// Theme is a color theme an extension contributes (lib/features.ts
// ThemeContribution).
type Theme struct {
	ID, Label string
	// Group is who offers it (the extension's name).
	Group string
	// Custom is the custom theme setting choosing it makes
	// (manifest.Theme.CustomTheme: Source is ID).
	Custom isettings.CustomTheme
}

// activeThemeID is the contributed theme in use, if Theme is Custom and was
// taken from one of themes.
func activeThemeID(s isettings.Settings, themes []Theme) string {
	if s.Theme != isettings.ThemeCustom || s.CustomTheme.Source == "" {
		return ""
	}
	for _, t := range themes {
		if t.ID == s.CustomTheme.Source {
			return t.ID
		}
	}
	return ""
}

// hasCustomTheme: the custom theme has colors (the Custom choice is offered).
func hasCustomTheme(c isettings.CustomTheme) bool { return len(c.Colors)+len(c.Terminal) > 0 }

// ---- the keymap (lib/commands.ts' override layer, KeymapSection.tsx) ----

var keyWebNames = map[key.Name]string{
	key.NameReturn: "Enter", key.NameEnter: "Enter", key.NameEscape: "Escape",
	key.NameDeleteBackward: "Backspace", key.NameDeleteForward: "Delete", key.NameTab: "Tab", key.NameSpace: "Space",
	key.NameUpArrow: "ArrowUp", key.NameDownArrow: "ArrowDown", key.NameLeftArrow: "ArrowLeft", key.NameRightArrow: "ArrowRight",
	key.NameHome: "Home", key.NameEnd: "End", key.NamePageUp: "PageUp", key.NamePageDown: "PageDown",
	key.NameF1: "F1", key.NameF2: "F2", key.NameF3: "F3", key.NameF4: "F4", key.NameF5: "F5", key.NameF6: "F6",
	key.NameF7: "F7", key.NameF8: "F8", key.NameF9: "F9", key.NameF10: "F10", key.NameF11: "F11", key.NameF12: "F12",
}

// chordToKeys is a chord in the canonical spelling (chordToKeys in
// lib/commands.ts): "Ctrl+Alt+Shift+Mod+K" on macOS, "Mod+Meta+Alt+Shift+K"
// elsewhere (where Ctrl is Mod).
func chordToKeys(c shell.Chord, mac bool) string {
	name := keyWebNames[c.Name]
	if name == "" {
		name = strings.ToUpper(string(c.Name))
	}
	var mods []string
	add := func(on bool, s string) {
		if on {
			mods = append(mods, s)
		}
	}
	if mac {
		add(c.Mods.Contain(key.ModCtrl), "Ctrl")
		add(c.Mods.Contain(key.ModAlt), "Alt")
		add(c.Mods.Contain(key.ModShift), "Shift")
		add(c.Mods.Contain(key.ModCommand), "Mod")
	} else {
		add(c.Mods.Contain(key.ModCtrl), "Mod")
		add(c.Mods.Contain(key.ModSuper), "Meta")
		add(c.Mods.Contain(key.ModAlt), "Alt")
		add(c.Mods.Contain(key.ModShift), "Shift")
	}
	return strings.Join(append(mods, name), "+")
}

// canonicalKeys spells a shortcut canonically; ok is false when it doesn't
// parse.
func canonicalKeys(keys string, mac bool) (string, bool) {
	c, err := shell.ParseKeys(keys, mac)
	if err != nil {
		return keys, false
	}
	return chordToKeys(c, mac), true
}

// sameKeys: equal shortcuts in any spelling ("" means none).
func sameKeys(a, b string, mac bool) bool {
	if a == "" || b == "" {
		return a == "" && b == ""
	}
	ca, okA := canonicalKeys(a, mac)
	cb, okB := canonicalKeys(b, mac)
	if !okA || !okB {
		return a == b
	}
	return ca == cb
}

// keysFromEvent is the shortcut a key press records in the keymap editor
// ("" for a lone modifier). Keys that type text need a modifier other than
// Shift; function keys and the like may stand alone (keysFromEvent).
func keysFromEvent(e key.Event, mac bool) string {
	switch e.Name {
	case "", key.NameCtrl, key.NameShift, key.NameAlt, key.NameSuper, key.NameCommand:
		return ""
	}
	n := string(e.Name)
	typing := len([]rune(n)) == 1 || e.Name == key.NameSpace || e.Name == key.NameReturn || e.Name == key.NameEnter ||
		e.Name == key.NameDeleteBackward || e.Name == key.NameTab
	if typing && !e.Modifiers.Contain(key.ModCtrl) && !e.Modifiers.Contain(key.ModCommand) && !e.Modifiers.Contain(key.ModAlt) && !e.Modifiers.Contain(key.ModSuper) {
		return ""
	}
	mods := e.Modifiers & (key.ModCtrl | key.ModShift | key.ModAlt | key.ModSuper | key.ModCommand)
	if !mac && mods.Contain(key.ModCommand) {
		mods = mods&^key.ModCommand | key.ModSuper
	}
	return chordToKeys(shell.Chord{Name: e.Name, Mods: mods}, mac)
}

// isRebindable: the keymap may change the command's shortcut (not when a
// widget owns it, HintKeys).
func isRebindable(cmd shell.Command) bool { return cmd.HintKeys == "" }

// effectiveKeys is the shortcut the dispatcher runs with keymap m.
func effectiveKeys(cmd shell.Command, m map[string]string) string {
	if !isRebindable(cmd) {
		return cmd.Keys
	}
	if k, ok := m[cmd.ID]; ok {
		return k
	}
	return cmd.Keys
}

// shownKeys is the shortcut displayed: the effective keys or the hint.
func shownKeys(cmd shell.Command, m map[string]string) string {
	if k := effectiveKeys(cmd, m); k != "" {
		return k
	}
	return cmd.HintKeys
}

// isOverridden: the command's shortcut differs from its default.
func isOverridden(cmd shell.Command, m map[string]string, mac bool) bool {
	k, ok := m[cmd.ID]
	return isRebindable(cmd) && ok && !sameKeys(k, cmd.Keys, mac)
}

// keyConflicts are the other commands showing the same shortcut.
func keyConflicts(keys, exceptID string, list []shell.Command, m map[string]string, mac bool) []shell.Command {
	var out []shell.Command
	for _, c := range list {
		if c.ID != exceptID && sameKeys(shownKeys(c, m), keys, mac) {
			out = append(out, c)
		}
	}
	return out
}

// withOverride is the keymap after setting keys for a command (reset: nil
// keys, or keys equal to the default, drop the entry).
func withOverride(m map[string]string, cmd shell.Command, keys *string, mac bool) map[string]string {
	out := map[string]string{}
	for id, k := range m {
		if id != cmd.ID {
			out[id] = k
		}
	}
	if keys == nil || sameKeys(*keys, cmd.Keys, mac) {
		return out
	}
	out[cmd.ID] = *keys
	return out
}

// sortCommands sorts by category, then title.
func sortCommands(list []shell.Command) []shell.Command {
	out := slices.Clone(list)
	slices.SortStableFunc(out, func(a, b shell.Command) int {
		if c := strings.Compare(a.Category, b.Category); c != 0 {
			return c
		}
		return strings.Compare(a.Title, b.Title)
	})
	return out
}

// filterCommands keeps the commands where every word of the query appears
// in the title, category, id, keywords or shortcut (as written or shown).
func filterCommands(list []shell.Command, m map[string]string, query string, mac bool) []shell.Command {
	words := strings.Fields(strings.ToLower(query))
	if len(words) == 0 {
		return list
	}
	var out []shell.Command
	for _, c := range list {
		keys := shownKeys(c, m)
		shown := ""
		if keys != "" {
			shown = shell.FormatKeys(keys, mac)
		}
		text := strings.ToLower(strings.Join([]string{c.Title, c.Category, c.ID, c.Keywords, keys, shown}, " "))
		all := true
		for _, w := range words {
			if !strings.Contains(text, w) {
				all = false
				break
			}
		}
		if all {
			out = append(out, c)
		}
	}
	return out
}

// ---- VS Code import (lib/vscodeImport.ts) ----

// importGroups are the dialog's groups, in order.
var importGroups = []struct{ kind, title string }{
	{"setting", "Settings"}, {"theme", "Theme"}, {"keybinding", "Keyboard shortcuts"}, {"file", "Files"},
}

type group[T any] struct {
	Kind, Title string
	Entries     []T
}

// groupByKind groups entries in the dialog's order; empty groups are left
// out, unknown kinds go to "Other".
func groupByKind[T any](entries []T, kindOf func(T) string) []group[T] {
	var out []group[T]
	known := map[string]bool{}
	for _, g := range importGroups {
		known[g.kind] = true
		var es []T
		for _, e := range entries {
			if kindOf(e) == g.kind {
				es = append(es, e)
			}
		}
		if len(es) > 0 {
			out = append(out, group[T]{g.kind, g.title, es})
		}
	}
	var other []T
	for _, e := range entries {
		if !known[kindOf(e)] {
			other = append(other, e)
		}
	}
	if len(other) > 0 {
		out = append(out, group[T]{"other", "Other", other})
	}
	return out
}

// ---- GitHub (lib/githubSettings.ts) ----

var scopeRE = regexp.MustCompile(`^[a-z][a-z0-9_]*(?::[a-z][a-z0-9_]*)?$`)

// parseScopes: scopes typed as "repo, read:org workflow" → the valid ones
// (unique, at most 20) and the rest.
func parseScopes(text string) (scopes, invalid []string) {
	for _, s := range strings.FieldsFunc(text, func(r rune) bool { return r == ',' || r == ' ' || r == '\t' || r == '\n' }) {
		switch {
		case !scopeRE.MatchString(s):
			invalid = append(invalid, s)
		case !slices.Contains(scopes, s):
			scopes = append(scopes, s)
		}
	}
	if len(scopes) > 20 {
		scopes = scopes[:20]
	}
	return scopes, invalid
}

// ---- usage (lib/usageSettings.ts) ----

const (
	maxPrice        = 10_000
	maxPrices       = 200
	maxModelNameLen = 200
)

var controlChars = regexp.MustCompile(`[\x00-\x1f\x7f]`)

func validModelName(m string) bool {
	return m != "" && m == strings.TrimSpace(m) && len(m) <= maxModelNameLen && !controlChars.MatchString(m)
}

func validPrice(n float64) bool {
	return !math.IsNaN(n) && !math.IsInf(n, 0) && n >= 0 && n <= maxPrice
}

var commentRE = regexp.MustCompile(`#.*`)

// parsePrices reads one "model input output [cacheRead [cacheWrite]]" per
// line (USD per million tokens); '#' starts a comment.
func parsePrices(text string) (map[string]usage.Price, []string) {
	prices := map[string]usage.Price{}
	var invalid []string
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(commentRE.ReplaceAllString(raw, ""))
		if line == "" {
			continue
		}
		parts := strings.Fields(line)
		num := func(i int) (float64, bool) {
			if i >= len(parts) {
				return 0, true
			}
			f, err := strconv.ParseFloat(parts[i], 64)
			return f, err == nil && validPrice(f)
		}
		in, okIn := num(1)
		out, okOut := num(2)
		cr, okCR := num(3)
		cw, okCW := num(4)
		if len(parts) > 5 || len(parts) < 2 || !validModelName(parts[0]) || !okIn || !okOut || !okCR || !okCW {
			invalid = append(invalid, strings.TrimSpace(raw))
			continue
		}
		if len(prices) >= maxPrices {
			invalid = append(invalid, strings.TrimSpace(raw))
			continue
		}
		prices[parts[0]] = usage.Price{In: in, Out: out, CacheRead: cr, CacheWrite: cw}
	}
	return prices, invalid
}

// formatPrices is the text of the prices field, one model per line, sorted.
func formatPrices(prices map[string]usage.Price) string {
	models := make([]string, 0, len(prices))
	for m := range prices {
		models = append(models, m)
	}
	sort.Strings(models)
	lines := make([]string, len(models))
	for i, m := range models {
		p := prices[m]
		cached := ""
		switch {
		case p.CacheWrite != 0:
			cached = " " + num(p.CacheRead) + " " + num(p.CacheWrite)
		case p.CacheRead != 0:
			cached = " " + num(p.CacheRead)
		}
		lines[i] = m + " " + num(p.In) + " " + num(p.Out) + cached
	}
	return strings.Join(lines, "\n")
}

// num formats a number as JavaScript's String(n) does for these values.
func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

// ---- watch excludes and argument lists (lib/settings.ts, toolSettings.ts) ----

// parseLines: one entry per line → the entries to save (trimmed, unique, at
// most max) and the lines that are not valid.
func parseLines(text string, valid func(string) bool, max int) (out, invalid []string) {
	for _, line := range strings.Split(text, "\n") {
		p := strings.TrimSpace(line)
		if p == "" || slices.Contains(out, p) {
			continue
		}
		if valid(p) {
			out = append(out, p)
		} else {
			invalid = append(invalid, p)
		}
	}
	if max > 0 && len(out) > max {
		invalid = append(invalid, out[max:]...)
		out = out[:max]
	}
	return out, invalid
}

var badExclude = regexp.MustCompile(`[,\x00-\x1f]`)

// validWatchExclude mirrors Go's validWatchExclude: a folder name or a glob
// over one.
func validWatchExclude(p string) bool {
	return p != "" && len(p) <= 200 && !strings.HasPrefix(p, "!") && !badExclude.MatchString(p) && !strings.ContainsAny(p, `/\`)
}

// parseArgs: one argument per line, trimmed, empty lines dropped.
func parseArgs(text string) []string {
	var out []string
	for _, l := range strings.Split(text, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			out = append(out, l)
		}
	}
	return out
}

// ---- the terminal's shell arguments (lib/terminalShell.ts) ----

var shellArgRE = regexp.MustCompile(`"([^"]*)"|(\S+)`)

// parseShellArgs splits the Arguments field into words; "double quotes"
// keep spaces together.
func parseShellArgs(text string) []string {
	out := []string{}
	for _, m := range shellArgRE.FindAllStringSubmatch(text, -1) {
		if strings.HasPrefix(m[0], `"`) {
			out = append(out, m[1])
		} else {
			out = append(out, m[2])
		}
	}
	return out
}

// formatShellArgs shows the arguments as words, those with spaces quoted.
func formatShellArgs(args []string) string {
	parts := make([]string, len(args))
	for i, a := range args {
		if a == "" || strings.ContainsAny(a, " \t\n\r\f\v") {
			a = `"` + a + `"`
		}
		parts[i] = a
	}
	return strings.Join(parts, " ")
}

var jsonMarshal = json.Marshal
