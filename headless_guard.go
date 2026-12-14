//go:build headless && (cgo || windows)

package main

// The headless build is CGO_ENABLED=0 go build -tags headless: a static
// binary with no window system and no C libraries, for Linux servers, CI and
// containers. It is not ported to Windows (docs/design/windows.md). Any other
// combination (cgo on, or Windows) stops here, at this name. The server tag, which the headless build needed while Flint's window
// was Wails', is still accepted next to headless and changes nothing.
var _ = headless_needs_CGO_ENABLED_0_and_tags_headless
