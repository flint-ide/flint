//go:build (!darwin || server) && !headless && !gio

package main

import (
	_ "embed"

	"github.com/wailsapp/wails/v3/pkg/application"
	"github.com/wailsapp/wails/v3/pkg/events"
)

// The Wails host's window outside macOS (window_other.go has the rest).

//go:embed build/linux/icon-512.png
var appIcon []byte

// onLaunched runs launched once the app has started. In the server build
// (which uses this file on macOS too) Wails never emits ApplicationStarted and
// its windows are no-ops, so nothing runs there: the login-shell PATH is
// imported on first use (shellenv.Wait), as before.
func (h *wailsHost) onLaunched(_ *application.WebviewWindow, launched func()) {
	h.app.Event.OnApplicationEvent(events.Common.ApplicationStarted, func(*application.ApplicationEvent) { launched() })
}

// linuxWindow sets the window icon (taskbars without a .desktop file show it)
// and puts the menu in a GTK 4 header bar button instead of a menu bar.
func linuxWindow() application.LinuxWindow {
	return application.LinuxWindow{Icon: appIcon, MenuStyle: application.LinuxMenuStylePrimaryMenu}
}

// showWindowEarly shows the window; its background is the theme's colour
// until the page paints.
func (h *wailsHost) showWindowEarly() {
	if h.window != nil {
		h.window.Show()
	}
}
