//go:build gio && !headless

package main

func init() {
	// The GitHub area takes no events of its own (accounts:changed and
	// git:changed are decoded by the settings and git areas).
	gioWantAreas = append(gioWantAreas, "github")
}
