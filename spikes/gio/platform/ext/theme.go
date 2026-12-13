package ext

import (
	"image/color"
	"strings"

	"gioui.org/widget/material"
)

// Colors is a Flint theme as the host would hand it over: CSS variable name -> hex.
type Colors map[string]string

// Theme is a material.Theme whose palette comes from Flint's theme variables. Gio themes are
// plain structs (material.Palette has four colors), so everything else (hover, border, muted
// text, severities, series colors) is read from the variable map by the widgets themselves.
type Theme struct {
	*material.Theme
	c    map[string]color.NRGBA
	Name string
}

func parseHex(s string) (color.NRGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	if len(s) != 6 && len(s) != 8 {
		return color.NRGBA{}, false
	}
	var v [8]uint8
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case c >= '0' && c <= '9':
			v[i] = c - '0'
		case c >= 'a' && c <= 'f':
			v[i] = c - 'a' + 10
		case c >= 'A' && c <= 'F':
			v[i] = c - 'A' + 10
		default:
			return color.NRGBA{}, false
		}
	}
	c := color.NRGBA{v[0]<<4 | v[1], v[2]<<4 | v[3], v[4]<<4 | v[5], 255}
	if len(s) == 8 {
		c.A = v[6]<<4 | v[7]
	}
	return c, true
}

// NewTheme maps Flint's variables onto a material.Theme (see REPORT.md, "Theme").
func NewTheme(base *material.Theme, cols Colors) *Theme {
	t := &Theme{Theme: base, c: map[string]color.NRGBA{}}
	for k, v := range cols {
		if c, ok := parseHex(v); ok {
			t.c[k] = c
		}
	}
	t.Palette = material.Palette{
		Bg:         t.C("--bg-editor"),
		Fg:         t.C("--fg"),
		ContrastBg: t.C("--accent"),
		ContrastFg: t.C("--accent-fg"),
	}
	t.TextSize = 13
	return t
}

// C returns a Flint variable (magenta when it is unknown, so a missing mapping is visible).
func (t *Theme) C(name string) color.NRGBA {
	if c, ok := t.c[name]; ok {
		return c
	}
	return color.NRGBA{255, 0, 255, 255}
}

// Severity returns the color for info, ok, warning and error ("" = neutral).
func (t *Theme) Severity(s string) color.NRGBA {
	switch s {
	case "ok":
		return t.C("--ok")
	case "warning":
		return t.C("--warn")
	case "error":
		return t.C("--danger")
	case "info":
		return t.C("--info")
	}
	return t.C("--fg-muted")
}

// SeriesColor gives chart series their colors from the theme, in order.
func (t *Theme) SeriesColor(i int) color.NRGBA {
	names := []string{"--accent", "--ok", "--warn", "--danger", "--info", "--git-added", "--git-modified", "--git-deleted", "--syn-keyword", "--syn-string"}
	if c, ok := t.c[names[i%len(names)]]; ok {
		return c
	}
	return t.C("--accent")
}

// Dark is Flint's dark base (approximation of the values a variable-less custom theme falls back to).
var Dark = Colors{
	"--bg": "#1e1e1e", "--bg-sidebar": "#252526", "--bg-editor": "#1e1e1e", "--bg-raised": "#2d2d30",
	"--bg-hover": "#2a2d2e", "--bg-active": "#37373d", "--border": "#3c3c3c", "--fg": "#d4d4d4",
	"--fg-muted": "#9d9d9d", "--fg-faint": "#6e6e6e", "--accent": "#4fa3ff", "--accent-dim": "#2b6cb0",
	"--accent-fg": "#ffffff", "--danger": "#f14c4c", "--warn": "#d7ba7d", "--info": "#4fa3ff", "--ok": "#4ec9b0",
	"--selection": "#264f78", "--git-added": "#81b88b", "--git-modified": "#e2c08d", "--git-deleted": "#c74e39",
	"--syn-keyword": "#c586c0", "--syn-string": "#ce9178",
}

// Light is a light base to try variants with.
var Light = Colors{
	"--bg": "#ffffff", "--bg-sidebar": "#f3f3f3", "--bg-editor": "#ffffff", "--bg-raised": "#f0f0f0",
	"--bg-hover": "#e8e8e8", "--bg-active": "#dcdcdc", "--border": "#d0d0d0", "--fg": "#2b2b2b",
	"--fg-muted": "#6a6a6a", "--fg-faint": "#9a9a9a", "--accent": "#0a64c8", "--accent-dim": "#7fb1e6",
	"--accent-fg": "#ffffff", "--danger": "#c62828", "--warn": "#b26a00", "--info": "#0a64c8", "--ok": "#2e7d32",
	"--selection": "#add6ff", "--git-added": "#2e7d32", "--git-modified": "#b26a00", "--git-deleted": "#c62828",
	"--syn-keyword": "#af00db", "--syn-string": "#a31515",
}
