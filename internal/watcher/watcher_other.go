//go:build !darwin && !linux && !windows

package watcher

// Watcher is a no-op on systems Flint is not built for; the UI still refreshes
// on demand.
type Watcher struct{}

// Watch is not implemented on this platform.
func Watch([]string, func([]string), Options) (*Watcher, error) { return &Watcher{}, nil }

// Close is a no-op.
func (*Watcher) Close() {}
