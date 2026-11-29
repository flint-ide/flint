package hostmode

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// peerCredSupported is whether this platform can tell who is on the other
// end of a Unix socket. Without it the host refuses to start: the token alone
// would then be the only protection against another user.
const peerCredSupported = true

// peerUID is the uid of the process that connected, from LOCAL_PEERCRED (the
// Xucred the kernel recorded at connect time).
func peerUID(c *net.UnixConn) (uint32, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var cred *unix.Xucred
	var serr error
	if err := raw.Control(func(fd uintptr) {
		cred, serr = unix.GetsockoptXucred(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERCRED)
	}); err != nil {
		return 0, err
	}
	if serr != nil {
		return 0, fmt.Errorf("LOCAL_PEERCRED: %w", serr)
	}
	return cred.Uid, nil
}

// peerPIDOf is the pid of the process that connected (LOCAL_PEERPID, recorded
// by the kernel at connect time).
func peerPIDOf(c *net.UnixConn) (int, error) {
	raw, err := c.SyscallConn()
	if err != nil {
		return 0, err
	}
	var pid int
	var serr error
	if err := raw.Control(func(fd uintptr) {
		pid, serr = unix.GetsockoptInt(int(fd), unix.SOL_LOCAL, unix.LOCAL_PEERPID)
	}); err != nil {
		return 0, err
	}
	if serr != nil {
		return 0, fmt.Errorf("LOCAL_PEERPID: %w", serr)
	}
	return pid, nil
}
