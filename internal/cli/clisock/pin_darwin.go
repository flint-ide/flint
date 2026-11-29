//go:build darwin

package clisock

import (
	"fmt"
	"net"

	"golang.org/x/sys/unix"
)

// startPin is a pinned process on macOS, which has no pidfd: the pid and the
// start time the kernel gives it. A later process with the same pid has
// another start time.
type startPin struct {
	pid   int
	start unix.Timeval
}

func processStart(pid int) (unix.Timeval, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	if err != nil {
		return unix.Timeval{}, err
	}
	if int(k.Proc.P_pid) != pid {
		return unix.Timeval{}, errPinGone
	}
	return k.Proc.P_starttime, nil
}

func (p *startPin) Alive() error {
	st, err := processStart(p.pid)
	if err != nil || st != p.start {
		return errPinGone
	}
	return nil
}

func (p *startPin) Close() {}

func pinPeer(_ *net.UnixConn, pid int) (Pinned, error) { return pinPID(pid) }

func pinPID(pid int) (Pinned, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("invalid pid %d", pid)
	}
	st, err := processStart(pid)
	if err != nil {
		return nil, fmt.Errorf("Flint cannot pin the bridge's process (%v)", err)
	}
	return &startPin{pid: pid, start: st}, nil
}
