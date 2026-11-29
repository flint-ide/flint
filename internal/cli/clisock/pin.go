package clisock

import (
	"errors"
	"net"
)

// Pinned is the process that sent remote.open, held so that its pid cannot
// silently name another process later: the bridge is one long-lived process,
// and the daemon walks its ancestry again before each command that acts.
// Alive fails once the pinned process has ended (its pid may then be
// reused). A walk of the pid is trusted only when Alive passes after it.
type Pinned interface {
	Alive() error
	Close()
}

// errPinGone is Alive's error once the pinned process is gone.
var errPinGone = errors.New("the bridge's process has ended")

// PinPeer pins the process at the other end of c, whose pid the kernel
// reported (peerPID). On Linux it holds a pidfd: from the socket itself
// (SO_PEERPIDFD, Linux 6.5) where the kernel has it, else from pidfd_open
// right after accept. On macOS it records the process's start time. Where
// neither works it fails, and the remote session is refused.
func PinPeer(c *net.UnixConn, pid int) (Pinned, error) { return pinPeer(c, pid) }
