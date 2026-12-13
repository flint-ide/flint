package terminal

import (
	"image/color"

	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"

	"github.com/charmbracelet/x/ansi"
)

// ansiNames are the theme's names (settings.TerminalColors) of indexed
// colours 0–15.
var ansiNames = [16]string{
	"black", "red", "green", "yellow", "blue", "magenta", "cyan", "white",
	"brightBlack", "brightRed", "brightGreen", "brightYellow",
	"brightBlue", "brightMagenta", "brightCyan", "brightWhite",
}

// palette is a theme's terminal colours, resolved once per theme.
type palette struct {
	fg, bg, cursor, cursorText, selection color.NRGBA
	ansi                                  [16]color.NRGBA
}

// newPalette reads the theme's terminal map. A colour it lacks falls back
// like the web UI's (lib/terminalTheme.ts): the background, text, cursor and
// selection to the theme variables they mirror there (--bg-editor, --fg,
// --accent, --selection), an ANSI colour to xterm's default.
func newPalette(th *theme.Theme) palette {
	get := func(name string, fallback func() color.NRGBA) color.NRGBA {
		if c, ok := th.Terminal[name]; ok {
			return c
		}
		return fallback()
	}
	v := func(name string) func() color.NRGBA { return func() color.NRGBA { return th.Color(name) } }
	var p palette
	p.bg = get("background", v("--bg-editor"))
	p.fg = get("foreground", v("--fg"))
	p.cursor = get("cursor", v("--accent"))
	p.cursorText = get("cursorAccent", func() color.NRGBA { return p.bg })
	p.selection = get("selectionBackground", v("--selection"))
	for i, name := range ansiNames {
		p.ansi[i] = get(name, func() color.NRGBA { return rgbaOf(ansi.IndexedColor(i)) })
	}
	return p
}

func rgbaOf(c color.Color) color.NRGBA {
	r, g, b, _ := c.RGBA()
	return color.NRGBA{R: uint8(r >> 8), G: uint8(g >> 8), B: uint8(b >> 8), A: 0xff}
}

// resolve returns the colour of a cell colour, def for the default colour.
func (p *palette) resolve(c vt.Color, def color.NRGBA) color.NRGBA {
	if i, ok := c.Index(); ok {
		if i < 16 {
			return p.ansi[i]
		}
		return rgbaOf(ansi.IndexedColor(i))
	}
	if r, g, b, ok := c.RGB(); ok {
		return color.NRGBA{R: r, G: g, B: b, A: 0xff}
	}
	return def
}
