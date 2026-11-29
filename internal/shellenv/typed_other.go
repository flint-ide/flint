//go:build !windows

package shellenv

// CheckTypedAgent reports whether Flint may type an agent's command line into
// a terminal tab. Always nil here.
func CheckTypedAgent() error { return nil }
