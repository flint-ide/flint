//go:build darwin && gio && !headless && !server && cgo

package main

import "flint/nativeui/platform"

// The Gio window on macOS (window_other.go elsewhere, and on macOS without
// cgo): the app's chrome follows Flint's theme through AppKit, as
// window_darwin.go does for the Wails window. The Gio window keeps the
// system's title bar (platform.UnifiedTitlebar is not used: the shell
// doesn't leave room for the traffic lights yet), so there are no title
// bar metrics to report.

// setNativeAppearance makes the chrome follow theme ("dark", "light" or
// "system") and reports whether it is dark.
func setNativeAppearance(theme string) bool {
	dark, _ := platform.SetAppearance(theme)
	return dark
}

// systemPrefersDark reads macOS's appearance.
func systemPrefersDark() bool { return platform.SystemPrefersDark() }

func titlebarMetrics() TitlebarMetrics { return TitlebarMetrics{} }
