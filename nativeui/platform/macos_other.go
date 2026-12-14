//go:build !(darwin && cgo)

package platform

import "flint/internal/desktop"

// SetAppearance: elsewhere the system draws the window frame from the
// desktop's own theme, so nothing changes; it reports whether theme is
// dark, as Flint's window_other.go setNativeAppearance.
func SetAppearance(theme string) (dark bool, err error) {
	switch theme {
	case "dark":
		return true, nil
	case "light":
		return false, nil
	}
	return SystemPrefersDark(), nil
}

// SystemPrefersDark reads the desktop's color scheme (internal/desktop:
// the portal's color-scheme setting on Linux; dark when unknown).
func SystemPrefersDark() bool { return desktop.PrefersDark() }

// TitlebarMetrics is zero: the system's own frame.
func TitlebarMetrics(uintptr) Titlebar { return Titlebar{} }

// UnifiedTitlebar is macOS only.
func UnifiedTitlebar(uintptr) error { return ErrUnsupported }

// OnActivation is macOS only (Wails reported the app's activation only
// there; elsewhere the window's focus, app.ConfigEvent.Focused, is it).
func OnActivation(func(active bool)) error { return ErrUnsupported }

// AppActive is macOS only.
func AppActive() (bool, error) { return false, ErrUnsupported }
