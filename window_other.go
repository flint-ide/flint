//go:build !darwin || server

package main

import "flint/internal/desktop"

// Linux (and later Windows) keep the system's own window frame, so there is no
// title bar to line up with and the window shows as soon as the app starts.
// The browser-only server build uses this file on every system, and so does
// the headless build; the window's Wails side is window_other_wails.go.

// setNativeAppearance reports whether theme ("dark", "light" or "system") is
// dark. GTK draws the frame from the desktop's own theme, so nothing changes.
func setNativeAppearance(theme string) bool {
	switch theme {
	case "dark":
		return true
	case "light":
		return false
	}
	return systemPrefersDark()
}

// systemPrefersDark reads the desktop's color scheme (dark when unknown).
func systemPrefersDark() bool { return desktop.PrefersDark() }

func titlebarMetrics() TitlebarMetrics { return TitlebarMetrics{} }
