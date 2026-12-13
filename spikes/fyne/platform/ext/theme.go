package ext

import (
	"image/color"
	"strings"

	"fyne.io/fyne/v2"
	"fyne.io/fyne/v2/theme"
)

// Colors is a Flint theme as the host would hand it over: CSS variable name -> hex.
type Colors map[string]string

// FlintTheme is a fyne.Theme driven by Flint's theme variables. Variables with no Fyne
// counterpart are kept (Extra) for widgets that draw themselves (editor, charts, badges).
type FlintTheme struct {
	Base   fyne.Theme
	Colors Colors
}

func parseHex(s string) (color.NRGBA, bool) {
	s = strings.TrimPrefix(s, "#")
	var v [8]uint8
	hex := func(c byte) (uint8, bool) {
		switch {
		case c >= '0' && c <= '9':
			return c - '0', true
		case c >= 'a' && c <= 'f':
			return c - 'a' + 10, true
		case c >= 'A' && c <= 'F':
			return c - 'A' + 10, true
		}
		return 0, false
	}
	if len(s) != 6 && len(s) != 8 {
		return color.NRGBA{}, false
	}
	for i := 0; i < len(s); i++ {
		h, ok := hex(s[i])
		if !ok {
			return color.NRGBA{}, false
		}
		v[i] = h
	}
	c := color.NRGBA{v[0]<<4 | v[1], v[2]<<4 | v[3], v[4]<<4 | v[5], 255}
	if len(s) == 8 {
		c.A = v[6]<<4 | v[7]
	}
	return c, true
}

// ColorMap is the mapping of Fyne's theme color names to Flint's variables.
// Fyne names with no Flint variable (inputBorder, scrollBar, shadow...) derive from the base theme.
var ColorMap = map[fyne.ThemeColorName]string{
	theme.ColorNameBackground:          "--bg-editor",
	theme.ColorNameMenuBackground:      "--bg-raised",
	theme.ColorNameOverlayBackground:   "--bg-raised",
	theme.ColorNameInputBackground:     "--bg",
	theme.ColorNameHeaderBackground:    "--bg-sidebar",
	theme.ColorNameButton:              "--bg-raised",
	theme.ColorNameHover:               "--bg-hover",
	theme.ColorNamePressed:             "--bg-active",
	theme.ColorNameSeparator:           "--border",
	theme.ColorNameForeground:          "--fg",
	theme.ColorNamePlaceHolder:         "--fg-muted",
	theme.ColorNameDisabled:            "--fg-faint",
	theme.ColorNamePrimary:             "--accent",
	theme.ColorNameFocus:               "--accent-dim",
	theme.ColorNameForegroundOnPrimary: "--accent-fg",
	theme.ColorNameHyperlink:           "--accent",
	theme.ColorNameSelection:           "--selection",
	theme.ColorNameError:               "--danger",
	theme.ColorNameWarning:             "--warn",
	theme.ColorNameSuccess:             "--ok",
}

// Color implements fyne.Theme.
func (t *FlintTheme) Color(n fyne.ThemeColorName, v fyne.ThemeVariant) color.Color {
	if name, ok := ColorMap[n]; ok {
		if c, ok := parseHex(t.Colors[name]); ok {
			return c
		}
	}
	return t.Base.Color(n, v)
}

// Extra returns a Flint variable that Fyne's theme has no name for (--info, --git-*, --syn-*...).
func (t *FlintTheme) Extra(name string, fallback color.Color) color.Color {
	if c, ok := parseHex(t.Colors[name]); ok {
		return c
	}
	return fallback
}

// Font implements fyne.Theme.
func (t *FlintTheme) Font(s fyne.TextStyle) fyne.Resource { return t.Base.Font(s) }

// Icon implements fyne.Theme.
func (t *FlintTheme) Icon(n fyne.ThemeIconName) fyne.Resource { return t.Base.Icon(n) }

// Size implements fyne.Theme.
func (t *FlintTheme) Size(n fyne.ThemeSizeName) float32 {
	switch n {
	case theme.SizeNameText:
		return 13
	case theme.SizeNamePadding:
		return 3
	case theme.SizeNameInnerPadding:
		return 5
	}
	return t.Base.Size(n)
}

// Dark is Flint's dark base, the values a variable-less custom theme falls back to (approximation).
var Dark = Colors{
	"--bg": "#1e1e1e", "--bg-sidebar": "#252526", "--bg-editor": "#1e1e1e", "--bg-raised": "#2d2d30",
	"--bg-hover": "#2a2d2e", "--bg-active": "#37373d", "--border": "#3c3c3c", "--fg": "#d4d4d4",
	"--fg-muted": "#9d9d9d", "--fg-faint": "#6e6e6e", "--accent": "#4fa3ff", "--accent-dim": "#2b6cb0",
	"--accent-fg": "#ffffff", "--danger": "#f14c4c", "--warn": "#d7ba7d", "--info": "#4fa3ff", "--ok": "#4ec9b0",
	"--selection": "#264f78",
}

// Severity returns the badge color for info, ok, warning and error ("" = neutral).
func (t *FlintTheme) Severity(s string) color.Color {
	switch s {
	case "ok":
		return t.Color(theme.ColorNameSuccess, theme.VariantDark)
	case "warning":
		return t.Color(theme.ColorNameWarning, theme.VariantDark)
	case "error":
		return t.Color(theme.ColorNameError, theme.VariantDark)
	case "info":
		return t.Extra("--info", t.Color(theme.ColorNamePrimary, theme.VariantDark)) // Fyne has no info color
	}
	return t.Color(theme.ColorNamePlaceHolder, theme.VariantDark)
}

// SeriesColor gives chart series their colors from the theme, in order.
func (t *FlintTheme) SeriesColor(i int) color.Color {
	names := []string{"--accent", "--ok", "--warn", "--danger", "--info", "--git-added", "--git-modified", "--git-deleted", "--syn-keyword", "--syn-string"}
	return t.Extra(names[i%len(names)], t.Color(theme.ColorNamePrimary, theme.VariantDark))
}

// current returns the app's FlintTheme, or one over the app's theme.
func current() *FlintTheme {
	if t, ok := fyne.CurrentApp().Settings().Theme().(*FlintTheme); ok {
		return t
	}
	return &FlintTheme{Base: theme.DefaultTheme(), Colors: Dark}
}

// Light is a light base to try variants with.
var Light = Colors{
	"--bg": "#ffffff", "--bg-sidebar": "#f3f3f3", "--bg-editor": "#ffffff", "--bg-raised": "#f0f0f0",
	"--bg-hover": "#e8e8e8", "--bg-active": "#dcdcdc", "--border": "#d0d0d0", "--fg": "#2b2b2b",
	"--fg-muted": "#6a6a6a", "--fg-faint": "#9a9a9a", "--accent": "#0a64c8", "--accent-dim": "#7fb1e6",
	"--accent-fg": "#ffffff", "--danger": "#c62828", "--warn": "#b26a00", "--info": "#0a64c8", "--ok": "#2e7d32",
	"--selection": "#add6ff",
}
