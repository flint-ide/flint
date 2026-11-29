//go:build windows

package hostmode

// peerCredSupported is true: a named pipe's client is identified by the
// kernel (its process, and through it its token), see internal/winpipe.
const peerCredSupported = true
