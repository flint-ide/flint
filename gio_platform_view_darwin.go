//go:build gio && !headless && darwin && !ios

package main

import (
	"gioui.org/app"
	"gioui.org/io/event"
)

// gioViewHandle is the native window of a view event: the NSView.
func gioViewHandle(e event.Event) (uintptr, bool) {
	if v, ok := e.(app.AppKitViewEvent); ok {
		return v.View, true
	}
	return 0, false
}
