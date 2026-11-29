//go:build !windows

package sandbox

import "runtime"

// Unconfined says how a process of kind k runs where macOS and Linux would
// confine it: (false, nil), as before; the settings decide confinement. The
// policy is never consulted here, so no setting can change these systems.
func Unconfined(k Kind) (bool, error) { return decideUnconfined(runtime.GOOS, k, false) }
