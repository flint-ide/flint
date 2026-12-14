//go:build server && !headless

package main

// The server build (Flint's web UI served to a browser on localhost) was
// removed with Wails and the web UI: Flint's window is drawn with Gio
// (docs/design/native-ui.md). A build without a window is the headless one,
// -tags headless (docs/design/headless.md). This name stops -tags server.
var _ = the_server_build_was_removed_use_tags_headless_for_a_build_without_a_window
