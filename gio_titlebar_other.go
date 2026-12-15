//go:build !headless && !(darwin && cgo)

package main

import (
	"gioui.org/app"
	"gioui.org/io/event"

	"flint/nativeui/shell"
)

// macTitlebar: elsewhere the window keeps the system's title bar
// (gio_titlebar_darwin.go).
type macTitlebar struct{}

func (*macTitlebar) event(event.Event)                     {}
func (*macTitlebar) apply(*app.Window, *shell.Shell, bool) {}
