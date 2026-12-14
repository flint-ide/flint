//go:build gio && !headless && windows

package main

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// gioViewHandle is the native window of a view event: the HWND.
func gioViewHandle(e event.Event) (uintptr, bool) {
	if v, ok := e.(app.Win32ViewEvent); ok {
		return v.HWND, true
	}
	return 0, false
}
