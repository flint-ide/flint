//go:build !darwin || server || (gio && headless) || (darwin && gio && !cgo)

package main

import "flint/internal/desktop"

// Linux (and later Windows) keep the system's own window frame, so there is no
// title bar to line up with and the window shows as soon as the app starts.
// The browser-only server build uses this file on every system, and so do
// the headless build and the Gio build (on macOS too, for now: window_darwin.go
// is the Wails window's); the window's Wails side is window_other_wails.go.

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
