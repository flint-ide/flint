package winpipe

import (
	"errors"
	"fmt"
	"strings"
)

// Prefix starts every pipe name.
const Prefix = `\\.\pipe\`

// ErrNotRunning is returned by Dial when nobody listens on the pipe.
var ErrNotRunning = errors.New("nobody listens on the pipe")

const maxNameLen = 256

// ValidName reports whether name is a local pipe name Flint may use: the
// \\.\pipe\ prefix (never another machine's), a plain last element.
func ValidName(name string) error {
	rest, ok := strings.CutPrefix(name, Prefix)
	if !ok {
		return fmt.Errorf("pipe name %q must start with %s", name, Prefix)
	}
	if rest == "" || len(name) > maxNameLen || strings.ContainsAny(rest, `\/`+"\x00") {
		return fmt.Errorf("invalid pipe name %q", name)
	}
	return nil
}

// sddl is the pipe's security descriptor: owned by the user; a protected DACL
// (nothing inherited) that allows only the user and SYSTEM; and a mandatory
// label at the server's own integrity level that stops a process of a lower
// level from writing (an elevated Flint cannot be driven by a normal process,
// a normal one not by a sandboxed one). level is the integrity RID of the
// server's token.
func sddl(userSID string, level uint32) string {
	return fmt.Sprintf("O:%sD:P(A;;GA;;;%s)(A;;GA;;;SY)S:(ML;;NW;;;S-1-16-%d)", userSID, userSID, level)
}

// checkPeer decides whether the process on the other end of a pipe may talk
// to us: the same user, at an integrity level at least ours. The kernel
// already refuses everyone else at open; this is the same defence in depth as
// the uid check after a 0600 socket on Unix.
func checkPeer(peerSID string, peerLevel uint32, ownSID string, ownLevel uint32) error {
	if peerSID == "" || !strings.EqualFold(peerSID, ownSID) {
		return fmt.Errorf("the other end runs as another user (%s)", peerSID)
	}
	if peerLevel < ownLevel {
		return fmt.Errorf("the other end runs at a lower integrity level (%d < %d)", peerLevel, ownLevel)
	}
	return nil
}
