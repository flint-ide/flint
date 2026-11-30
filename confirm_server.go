//go:build server && !headless

package main

// askNative says yes: the server build has no native dialogs, and it is a
// development-only build whose bindings (terminals included) answer anyone
// on localhost without authentication (see single_instance_server.go), so a
// confirmation would protect nothing there.
func (a *App) askNative(string, string, string) bool { return true }

// chooseNative answers nothing (as if dismissed): the server build has no
// native dialogs.
func (a *App) chooseNative(string, string, []string) string { return "" }

// serverBuild: askNative answers yes by itself, so what must be a human
// decision (running without a sandbox on Windows) is refused here.
const serverBuild = true
