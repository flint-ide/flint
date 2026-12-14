package theme

import (
	"image/color"
	"testing"

	"flint/internal/settings"
)

// knownGaps lists theme variables without a default colour. Empty: every
// variable of settings.ThemeVariables is defined in both palettes of style.css.
var knownGaps = map[string]bool{}

func TestDefaultsCoverEveryVariable(t *testing.T) {
	for _, dark := range []bool{true, false} {
		th := Default(dark)
		if th.Dark != dark {
			t.Errorf("Default(%v).Dark = %v", dark, th.Dark)
		}
		for _, v := range settings.ThemeVariables {
			if _, ok := th.Vars[v]; !ok && !knownGaps[v] {
				t.Errorf("dark=%v: variable %s has no colour", dark, v)
			}
		}
		for _, n := range settings.TerminalColors {
			if _, ok := th.Terminal[n]; !ok {
				t.Errorf("dark=%v: terminal colour %s missing", dark, n)
			}
		}
		if want := len(settings.ThemeVariables) + len(baseOnlyCSS[0]); len(th.Vars) != want {
			t.Errorf("dark=%v: %d vars, want %d", dark, len(th.Vars), want)
		}
		if len(th.UIFont) == 0 || len(th.MonoFont) == 0 || th.UISize == 0 || th.MonoSize == 0 {
			t.Errorf("dark=%v: fonts or sizes unset", dark)
		}
	}
}

func TestDefaultSamples(t *testing.T) {
	d, l := Default(true), Default(false)
	if got, want := d.Color("--accent"), (color.NRGBA{0xf5, 0x9e, 0x0b, 0xff}); got != want {
		t.Errorf("dark accent = %v", got)
	}
	if got, want := d.Color("--accent-dim"), (color.NRGBA{0xf5, 0x9e, 0x0b, 71}); got != want { // 0.28*255 = 71.4
		t.Errorf("dark accent-dim = %v", got)
	}
	if got, want := l.Color("--bg-editor"), (color.NRGBA{0xff, 0xff, 0xff, 0xff}); got != want {
		t.Errorf("light bg-editor = %v", got)
	}
	if got, want := l.Terminal["brightBlue"], (color.NRGBA{0x21, 0x8b, 0xff, 0xff}); got != want {
		t.Errorf("light brightBlue = %v", got)
	}
	if got, want := d.Color("--ok-bg"), (color.NRGBA{134, 239, 172, 31}); got != want { // 0.12*255 = 30.6
		t.Errorf("dark ok-bg = %v", got)
	}
	if got, want := l.Color("--untracked"), (color.NRGBA{0xc2, 0x41, 0x0c, 0xff}); got != want {
		t.Errorf("light untracked = %v", got)
	}
	if got := d.Color("--nope"); got != (color.NRGBA{R: 255, B: 255, A: 255}) {
		t.Errorf("unknown = %v", got)
	}
}

func TestDefaultIsACopy(t *testing.T) {
	a := Default(true)
	a.Vars["--bg"] = color.NRGBA{}
	a.UIFont[0] = "x"
	b := Default(true)
	if b.Vars["--bg"] == (color.NRGBA{}) || b.UIFont[0] == "x" {
		t.Error("Default shares state between calls")
	}
}

func TestParseHex(t *testing.T) {
	ok := map[string]color.NRGBA{
		"#fff":      {255, 255, 255, 255},
		"#1a2":      {0x11, 0xaa, 0x22, 255},
		"#1a2c":     {0x11, 0xaa, 0x22, 0xcc},
		"#1E1e1E":   {0x1e, 0x1e, 0x1e, 255},
		"#11223344": {0x11, 0x22, 0x33, 0x44},
		"#00000000": {},
	}
	for in, want := range ok {
		got, err := ParseHex(in)
		if err != nil || got != want {
			t.Errorf("ParseHex(%q) = %v, %v; want %v", in, got, err, want)
		}
		if !settings.ValidColor(in) {
			t.Errorf("settings.ValidColor(%q) = false: parsers disagree", in)
		}
	}
	for _, in := range []string{"", "#", "fff", "#ff", "#fffff", "#fffffff", "#fffffffff", "#ggg", "#12 456", "rgb(1,2,3)"} {
		if _, err := ParseHex(in); err == nil {
			t.Errorf("ParseHex(%q) succeeded", in)
		}
		if settings.ValidColor(in) {
			t.Errorf("settings.ValidColor(%q) = true: parsers disagree", in)
		}
	}
}

func TestParseCSS(t *testing.T) {
	if got, err := parseCSS("rgba(255, 255, 255, 0.025)"); err != nil || got != (color.NRGBA{255, 255, 255, 6}) {
		t.Errorf("got %v, %v", got, err)
	}
	for _, in := range []string{"var(--x)", "rgba(1,2,3)", "rgba(300,0,0,1)", "rgba(0,0,0,2)", "color-mix(in srgb, red, blue)"} {
		if _, err := parseCSS(in); err == nil {
			t.Errorf("parseCSS(%q) succeeded", in)
		}
	}
}

func TestFromCustom(t *testing.T) {
	c := settings.CustomTheme{
		Name: "t", Base: "light",
		Colors:   map[string]string{"--bg-editor": "#101010", "--accent": "#abc", "--fg": "#eeeeee80"},
		Terminal: map[string]string{"red": "#ff0000"},
	}
	th, err := FromCustom(c)
	if err != nil {
		t.Fatal(err)
	}
	if th.Dark {
		t.Error("light base resolved as dark")
	}
	if got := th.Vars["--bg-editor"]; got != (color.NRGBA{0x10, 0x10, 0x10, 255}) {
		t.Errorf("--bg-editor = %v", got)
	}
	if th.Vars["--fg"].A != 0x80 {
		t.Errorf("--fg alpha = %v", th.Vars["--fg"].A)
	}
	if th.Vars["--bg"] != Default(false).Vars["--bg"] {
		t.Error("unset variable not taken from the light base")
	}
	if th.Terminal["background"] != th.Vars["--bg-editor"] || th.Terminal["cursorAccent"] != th.Vars["--bg-editor"] ||
		th.Terminal["cursor"] != th.Vars["--accent"] || th.Terminal["foreground"] != th.Vars["--fg"] {
		t.Errorf("terminal doesn't follow colours: %v", th.Terminal)
	}
	if th.Terminal["red"] != (color.NRGBA{255, 0, 0, 255}) {
		t.Errorf("terminal red = %v", th.Terminal["red"])
	}
	if th.Terminal["blue"] != Default(false).Terminal["blue"] {
		t.Error("terminal blue not from base")
	}
	// the built-in palette must be untouched
	if Default(false).Vars["--bg-editor"] != (color.NRGBA{255, 255, 255, 255}) {
		t.Error("FromCustom modified the built-in palette")
	}
}

func TestFromCustomTerminalBackground(t *testing.T) {
	th, err := FromCustom(settings.CustomTheme{Base: "dark", Colors: map[string]string{}, Terminal: map[string]string{"background": "#222222"}})
	if err != nil {
		t.Fatal(err)
	}
	if th.Terminal["cursorAccent"] != (color.NRGBA{0x22, 0x22, 0x22, 255}) {
		t.Errorf("cursorAccent = %v", th.Terminal["cursorAccent"])
	}
}

func TestFromCustomErrors(t *testing.T) {
	for name, c := range map[string]settings.CustomTheme{
		"base":     {Base: "blue"},
		"variable": {Base: "dark", Colors: map[string]string{"--nope": "#fff"}},
		"colour":   {Base: "dark", Colors: map[string]string{"--bg": "red"}},
		"terminal": {Base: "dark", Terminal: map[string]string{"pink": "#fff"}},
	} {
		if _, err := FromCustom(c); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// The variables a custom theme can't set keep its base palette's values, and
// both palettes define the same ones.
func TestBaseOnlyVariables(t *testing.T) {
	if len(baseOnlyCSS[0]) != len(baseOnlyCSS[1]) {
		t.Fatal("dark and light base-only variables differ")
	}
	for name := range baseOnlyCSS[0] {
		if _, ok := baseOnlyCSS[1][name]; !ok {
			t.Errorf("%s missing from light", name)
		}
		for _, v := range settings.ThemeVariables {
			if v == name {
				t.Errorf("%s is a theme variable; it belongs in darkCSS/lightCSS", name)
			}
		}
	}
	c, err := FromCustom(settings.CustomTheme{Name: "X", Base: "light", Colors: map[string]string{"--ok": "#00ff00"}})
	if err != nil {
		t.Fatal(err)
	}
	if c.Color("--ok-bg") != Default(false).Color("--ok-bg") {
		t.Error("custom theme lost the base --ok-bg")
	}
}
