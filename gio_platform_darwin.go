//go:build darwin && !headless && cgo

package main

import "flint/nativeui/platform"

// The Gio window on macOS (window_other.go elsewhere, and on macOS without
// cgo): the app's chrome follows Flint's theme through AppKit, as the Wails
// window's window_darwin.go did. The unified title bar is
// gio_titlebar_darwin.go's; titlebarMetrics (AppAPI.Titlebar, the web UI's)
// reports nothing, as the shell gets the metrics directly.

// setNativeAppearance makes the chrome follow theme ("dark", "light" or
// "system") and reports whether it is dark.
func setNativeAppearance(theme string) bool {
	dark, _ := platform.SetAppearance(theme)
	return dark
}

// systemPrefersDark reads macOS's appearance.
func systemPrefersDark() bool { return platform.SystemPrefersDark() }

func titlebarMetrics() TitlebarMetrics { return TitlebarMetrics{} }
