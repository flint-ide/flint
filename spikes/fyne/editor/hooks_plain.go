//go:build !fynehook

package main

// Without the patched Fyne (bench/patch-fyne.sh) there is no way to know when
// a frame was presented, so the timing modes refuse to run.
func installHooks(h *frameHooks) bool { return false }
