//go:build !windows

package sandbox

// CheckUnconfined reports whether Flint may run an agent, a workflow or an
// extension program on this system outside the sandbox when the user's
// settings allow that. Always nil here.
func CheckUnconfined() error { return nil }
