//go:build headless && (cgo || !server || windows)

package main

// The headless build is CGO_ENABLED=0 go build -tags server,headless: with
// cgo Wails links GTK and WebKit again, and without the server tag it needs
// them. Any other combination stops here, at this name.
var _ = headless_needs_CGO_ENABLED_0_and_tags_server_headless
