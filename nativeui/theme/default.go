package theme

import (
	"fmt"
	"image/color"
	"maps"
)

// The palettes below are copied from Flint's web UI, value for value:
//   - dark vars:  frontend/src/style.css, the :root block (lines 1-86)
//   - light vars: frontend/src/style.css, :root[data-theme='light'] (92-168)
//   - terminal:   frontend/src/lib/terminalTheme.ts, TERMINAL_THEMES
//
// The variables in settings.ThemeVariables are taken, plus (baseOnly) the few
// others widgets need that a custom theme can't set: they come from the base
// palette, as style.css's base values stay under a custom theme's overrides.
// style.css has more (--flash, --flame-*, …) that no widget uses yet. Values
// stay CSS strings here so they can be compared with the source by eye;
// rgba(…) values are converted by parseCSS (alpha rounded to 1/255).

var darkCSS = map[string]string{
	"--bg": "#18191c", "--bg-sidebar": "#1c1d21", "--bg-editor": "#141518",
	"--bg-raised": "#23252a", "--bg-hover": "#26282e", "--bg-active": "#2d3038",
	"--border": "#2a2c32",
	"--fg":     "#d4d4d8", "--fg-muted": "#8b8f98", "--fg-faint": "#555963", "--fg-name": "#c4c6cc",
	"--accent": "#f59e0b", "--accent-dim": "rgba(245, 158, 11, 0.28)", "--accent-fg": "#1a1305",
	"--danger": "#f87171", "--warn": "#fcd34d", "--info": "#82aaff", "--ok": "#86efac",
	"--selection": "rgba(96, 125, 190, 0.38)", "--selection-match": "rgba(96, 125, 190, 0.22)",
	"--search-match": "rgba(245, 158, 11, 0.22)", "--active-line": "rgba(255, 255, 255, 0.025)",
	"--git-added": "#3f8f5a", "--git-modified": "#4f7ec4", "--git-deleted": "#c45555",
	"--diff-ins-bg": "rgba(134, 239, 172, 0.08)", "--diff-del-bg": "rgba(248, 113, 113, 0.1)",
	"--syn-keyword": "#c792ea", "--syn-string": "#a5d6a7", "--syn-number": "#f78c6c",
	"--syn-comment": "#6b7280", "--syn-function": "#82aaff", "--syn-type": "#ffcb6b",
	"--syn-property": "#89ddff", "--syn-definition": "#e5e7eb", "--syn-punct": "#9aa0aa",
}

var lightCSS = map[string]string{
	"--bg": "#f4f4f6", "--bg-sidebar": "#ececef", "--bg-editor": "#ffffff",
	"--bg-raised": "#ffffff", "--bg-hover": "#e6e6ea", "--bg-active": "#dadbe1",
	"--border": "#d5d6dc",
	"--fg":     "#1f2328", "--fg-muted": "#5b616b", "--fg-faint": "#979ca6", "--fg-name": "#2b2f36",
	"--accent": "#b45309", "--accent-dim": "rgba(217, 119, 6, 0.22)", "--accent-fg": "#ffffff",
	"--danger": "#d12d2d", "--warn": "#a15c00", "--info": "#2f63d1", "--ok": "#1a7f37",
	"--selection": "rgba(64, 120, 220, 0.24)", "--selection-match": "rgba(64, 120, 220, 0.13)",
	"--search-match": "rgba(245, 158, 11, 0.3)", "--active-line": "rgba(0, 0, 0, 0.035)",
	"--git-added": "#4fae6c", "--git-modified": "#5b8fd9", "--git-deleted": "#d9534f",
	"--diff-ins-bg": "rgba(26, 127, 55, 0.09)", "--diff-del-bg": "rgba(209, 45, 45, 0.08)",
	"--syn-keyword": "#a626a4", "--syn-string": "#3f8a3c", "--syn-number": "#b35a00",
	"--syn-comment": "#8a8f98", "--syn-function": "#3567d6", "--syn-type": "#a96b00",
	"--syn-property": "#0b7bab", "--syn-definition": "#1f2328", "--syn-punct": "#5f6570",
}

// baseOnlyCSS are style.css's variables that are not theme variables: tints,
// badge colours and the untracked colour. Index 0 is dark, 1 light.
var baseOnlyCSS = [2]map[string]string{{
	"--untracked": "#e57373",
	"--ok-bg":     "rgba(134, 239, 172, 0.12)", "--info-bg": "rgba(130, 170, 255, 0.12)", "--danger-bg": "rgba(248, 113, 113, 0.14)",
	"--diff-ins-text": "rgba(134, 239, 172, 0.25)", "--diff-del-text": "rgba(248, 113, 113, 0.3)",
	"--badge-blue-bg": "#1e3a5f", "--badge-blue-fg": "#93c5fd",
	"--badge-amber-bg": "#4a3b10", "--badge-amber-fg": "#fcd34d",
	"--badge-purple-bg": "#2e1f4a", "--badge-purple-fg": "#d8b4fe",
}, {
	"--untracked": "#c2410c",
	"--ok-bg":     "rgba(26, 127, 55, 0.1)", "--info-bg": "rgba(47, 99, 209, 0.1)", "--danger-bg": "rgba(209, 45, 45, 0.1)",
	"--diff-ins-text": "rgba(26, 127, 55, 0.22)", "--diff-del-text": "rgba(209, 45, 45, 0.2)",
	"--badge-blue-bg": "#dbe8fb", "--badge-blue-fg": "#1d4ed8",
	"--badge-amber-bg": "#fdf0c8", "--badge-amber-fg": "#8a4b00",
	"--badge-purple-bg": "#ece6fb", "--badge-purple-fg": "#6d28d9",
}}

var darkTerminalCSS = map[string]string{
	"background": "#141518", "foreground": "#d4d4d8", "cursor": "#f59e0b",
	"cursorAccent": "#141518", "selectionBackground": "#3b3f4a",
	"black": "#1f2026", "red": "#f87171", "green": "#86efac", "yellow": "#fcd34d",
	"blue": "#93c5fd", "magenta": "#d8b4fe", "cyan": "#67e8f9", "white": "#d4d4d8",
	"brightBlack": "#6b7280", "brightRed": "#fca5a5", "brightGreen": "#bbf7d0", "brightYellow": "#fde68a",
	"brightBlue": "#bfdbfe", "brightMagenta": "#e9d5ff", "brightCyan": "#a5f3fc", "brightWhite": "#fafafa",
}

var lightTerminalCSS = map[string]string{
	"background": "#ffffff", "foreground": "#1f2328", "cursor": "#b45309",
	"cursorAccent": "#ffffff", "selectionBackground": "#c9d8f2",
	"black": "#24292f", "red": "#cf222e", "green": "#116329", "yellow": "#7d4e00",
	"blue": "#0969da", "magenta": "#8250df", "cyan": "#1b7c83", "white": "#6e7781",
	"brightBlack": "#57606a", "brightRed": "#a40e26", "brightGreen": "#1a7f37", "brightYellow": "#633c01",
	"brightBlue": "#218bff", "brightMagenta": "#a475f9", "brightCyan": "#3192aa", "brightWhite": "#8c959f",
}

// Fonts and sizes, from Flint:
//   - UI:   --font-ui, frontend/src/style.css:80; base size 13px, style.css:185
//   - mono: --font-mono, style.css:81; editor size 13, internal/settings/settings.go:156
//
// Generic CSS families (sans-serif, monospace) are kept as written; mapping
// them and loading fonts into Gio's shaper is the host's job, not this
// package's. CSS px are taken 1:1 as Gio dp (96 dpi baseline); this is an
// assumption, not something checked against Gio's docs.
var (
	defaultUIFont   = []string{"-apple-system", "BlinkMacSystemFont", "Inter", "Segoe UI", "sans-serif"}
	defaultMonoFont = []string{"JetBrains Mono", "SF Mono", "Menlo", "Consolas", "monospace"}
)

const (
	defaultUISize   = 13
	defaultMonoSize = 13
)

var darkTheme, lightTheme = mustBuild(true), mustBuild(false)

func mustBuild(dark bool) *Theme {
	vars, term, extra := lightCSS, lightTerminalCSS, baseOnlyCSS[1]
	if dark {
		vars, term, extra = darkCSS, darkTerminalCSS, baseOnlyCSS[0]
	}
	vars = maps.Clone(vars)
	maps.Copy(vars, extra)
	t := &Theme{
		Dark:     dark,
		Vars:     make(map[string]color.NRGBA, len(vars)),
		Terminal: make(map[string]color.NRGBA, len(term)),
		UIFont:   defaultUIFont, MonoFont: defaultMonoFont,
		UISize: defaultUISize, MonoSize: defaultMonoSize,
	}
	for k, v := range vars {
		c, err := parseCSS(v)
		if err != nil {
			panic(fmt.Sprintf("theme: built-in %s: %v", k, err))
		}
		t.Vars[k] = c
	}
	for k, v := range term {
		c, err := parseCSS(v)
		if err != nil {
			panic(fmt.Sprintf("theme: built-in terminal %s: %v", k, err))
		}
		t.Terminal[k] = c
	}
	return t
}

// Default returns a fresh copy of Flint's built-in dark or light palette.
// The caller may modify it.
func Default(dark bool) *Theme {
	src := lightTheme
	if dark {
		src = darkTheme
	}
	t := *src
	t.Vars = maps.Clone(src.Vars)
	t.Terminal = maps.Clone(src.Terminal)
	t.UIFont = append([]string(nil), src.UIFont...)
	t.MonoFont = append([]string(nil), src.MonoFont...)
	return &t
}
