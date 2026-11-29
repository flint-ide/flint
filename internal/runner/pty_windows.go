//go:build windows

package runner

// ptySupported: Windows terminals (ConPTY) are stage (b) of docs/design/windows.md;
// runs use pipes there.
const ptySupported = false
