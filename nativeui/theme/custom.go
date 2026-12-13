package theme

import (
	"fmt"

	"flint/internal/settings"
)

// FromCustom resolves a custom theme (a user's or an extension's) over the
// built-in palette of its Base, the way the web UI does: Colors overlay the
// variables, then the terminal's background, text, cursor and selection follow
// --bg-editor, --fg, --accent and --selection when set (frontend
// lib/terminalTheme.ts, customColors), then c.Terminal overlays the rest.
// The theme is checked with settings.ValidateCustomTheme first.
func FromCustom(c settings.CustomTheme) (*Theme, error) {
	if err := settings.ValidateCustomTheme(c); err != nil {
		return nil, err
	}
	t := Default(c.Base == settings.ThemeDark)
	for name, v := range c.Colors {
		col, err := ParseHex(v)
		if err != nil {
			return nil, fmt.Errorf("custom theme: %s: %w", name, err)
		}
		t.Vars[name] = col
	}
	for term, v := range map[string]string{
		"background": "--bg-editor", "foreground": "--fg", "cursor": "--accent", "selectionBackground": "--selection",
	} {
		if _, ok := c.Colors[v]; ok {
			t.Terminal[term] = t.Vars[v]
		}
	}
	if _, ok := c.Colors["--bg-editor"]; ok {
		t.Terminal["cursorAccent"] = t.Vars["--bg-editor"]
	}
	for name, v := range c.Terminal {
		col, err := ParseHex(v)
		if err != nil {
			return nil, fmt.Errorf("custom theme: terminal %s: %w", name, err)
		}
		t.Terminal[name] = col
	}
	if _, ok := c.Terminal["background"]; ok && c.Terminal["cursorAccent"] == "" {
		t.Terminal["cursorAccent"] = t.Terminal["background"]
	}
	return t, nil
}
