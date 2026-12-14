package platform

import "errors"

// Titlebar is the macOS title bar's geometry in points, as Flint's
// TitlebarMetrics (titlebar.go): its height and the close button's frame
// from the window's top left. Zero where the system draws its own frame.
type Titlebar struct {
	Height       float64
	ButtonsLeft  float64
	ButtonsTop   float64
	ButtonWidth  float64
	ButtonHeight float64
}

var errNoWindow = errors.New("no native window for this view (yet)")
