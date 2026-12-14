package shell

// Facts about the window itself, published on the bus by the host (package
// main's runGioWindow, from Gio's app.ConfigEvent) when they change.
type (
	// WindowFocus: the window gained (Focused) or lost the keyboard focus.
	// This is the window's focus only; whether Flint is in front of the
	// user (a dialog of its own counts, and macOS's app activation) is
	// the backend's "attention:front" (attention.go).
	WindowFocus struct{ Focused bool }
	// WindowFullscreen: the window entered or left full screen (the web
	// UI's wails:window-fullscreen, which TitleBar.tsx reads).
	WindowFullscreen struct{ Fullscreen bool }
)
