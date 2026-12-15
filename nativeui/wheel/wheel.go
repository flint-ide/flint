// Package wheel turns Gio's scroll distances into the distance a view
// scrolls.
//
// Gio reports the wheel in pixels, as each system gives it (gioui.org/app):
// X11 sends 10 px a notch (os_x11.go scrollScale), Wayland 100 px a notch
// of a wheel (os_wayland.go discreteScale) and the touchpad's own distance,
// Windows the wheel's delta (120 a notch, os_windows.go scrollEvent), and
// macOS the touchpad's or the wheel's scrollingDelta in pixels
// (os_macos.m scrollWheel). Only X11's notch is too small to be used as it
// is: it is taken as a notch and scrolls a few lines. Every other step,
// small ones included (a touchpad sends many), scrolls by its own distance.
package wheel

import "runtime"

// x11Notch is X11's wheel notch in Gio's pixels.
const x11Notch = 10

// notches is whether a step of this size is an X11 wheel notch.
var notches = runtime.GOOS != "darwin" && runtime.GOOS != "windows" && runtime.GOOS != "ios" && runtime.GOOS != "android"

// Step is the distance to scroll for a step d of Gio's scroll: n units for
// a notch of an X11 wheel, else d.
func Step(d, unit float32, n int) float32 {
	return step(d, unit, n, notches)
}

func step(d, unit float32, n int, x11 bool) float32 {
	if x11 && (d == x11Notch || d == -x11Notch) {
		if d < 0 {
			return -float32(n) * unit
		}
		return float32(n) * unit
	}
	return d
}
