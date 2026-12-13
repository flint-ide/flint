// Package theme gives native (Gio) widgets Flint's colours and fonts.
//
// Colours are Flint's own theme variables (settings.ThemeVariables, the CSS
// variables of frontend/src/style.css), so a custom or extension theme that
// works in the web UI works here unchanged. Widgets ask for a variable by its
// CSS name; they never hard-code a colour.
package theme

import "image/color"

// Theme is a resolved palette: every theme variable has a colour.
type Theme struct {
	// Dark is true for a dark base palette.
	Dark bool
	// Vars maps a theme variable ("--bg-editor") to its colour.
	Vars map[string]color.NRGBA
	// Terminal maps an xterm colour name (settings.TerminalColors: "red",
	// "brightBlue", "background", …) to its colour.
	Terminal map[string]color.NRGBA
	// UIFont and MonoFont are font family lists, most preferred first.
	UIFont   []string
	MonoFont []string
	// UISize and MonoSize are text sizes in device-independent pixels (dp).
	UISize   float32
	MonoSize float32
}

// Color returns the colour of a theme variable, or opaque magenta for an
// unknown name so that a typo shows up on screen instead of hiding.
func (t *Theme) Color(name string) color.NRGBA {
	if c, ok := t.Vars[name]; ok {
		return c
	}
	return color.NRGBA{R: 0xff, B: 0xff, A: 0xff}
}
