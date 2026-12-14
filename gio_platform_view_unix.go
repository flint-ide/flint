//go:build gio && !headless && ((linux && !android) || freebsd || openbsd)

package main

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// gioViewHandle is the native window of a view event: the X11 window (on
// Wayland there is none to give, 0).
func gioViewHandle(e event.Event) (uintptr, bool) {
	if v, ok := e.(app.X11ViewEvent); ok {
		return v.Window, true
	}
	if _, ok := e.(app.ViewEvent); ok {
		return 0, true
	}
	return 0, false
}
