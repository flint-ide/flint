//go:build gio && !headless && !((linux && !android) || freebsd || openbsd || (darwin && !ios) || windows)

package main

import "gioui.org/io/event"

// gioViewHandle: no native window handle for the pickers on this system.
func gioViewHandle(event.Event) (uintptr, bool) { return 0, false }
