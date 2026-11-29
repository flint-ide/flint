//go:build linux

package clisock

import (
	"errors"
	"fmt"
	"net"
	"os"
	"strings"
	"sync"

	"golang.org/x/sys/unix"
)

// pidfd is a pinned process on Linux: a pidfd keeps naming the process it
// was opened for, never a later one with the same pid.
type pidfd struct {
	mu sync.Mutex
	fd int
}

func (p *pidfd) Alive() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fd < 0 {
		return errPinGone
	}
	if err := unix.PidfdSendSignal(p.fd, 0, nil, 0); err != nil {
		if errors.Is(err, unix.ESRCH) {
			return errPinGone
		}
		return fmt.Errorf("the bridge's process cannot be checked: %w", err)
	}
	return nil
}

func (p *pidfd) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.fd >= 0 {
		_ = unix.Close(p.fd)
		p.fd = -1
	}
}

func pinPeer(c *net.UnixConn, pid int) (Pinned, error) {
	if raw, err := c.SyscallConn(); err == nil {
		fd, serr := -1, error(nil)
		if err := raw.Control(func(s uintptr) {
			fd, serr = unix.GetsockoptInt(int(s), unix.SOL_SOCKET, unix.SO_PEERPIDFD)
		}); err == nil && serr == nil && fd >= 0 {
			p := &pidfd{fd: fd}
			// The socket's pidfd is the connecting process's; it must be the
			// pid the kernel reported too.
			if got, err := pidOfPidfd(fd); err != nil || got == pid {
				return p, nil
			}
			p.Close()
			return nil, errors.New("the process that connected is not the one the kernel named")
		}
	}
	return pinPID(pid)
}

// pinPID pins pid with pidfd_open (Linux 5.3).
func pinPID(pid int) (Pinned, error) {
	if pid <= 0 {
		return nil, fmt.Errorf("invalid pid %d", pid)
	}
	fd, err := unix.PidfdOpen(pid, 0)
	if err != nil {
		return nil, fmt.Errorf("Flint cannot pin the bridge's process (pidfd_open: %v)", err)
	}
	unix.CloseOnExec(fd)
	return &pidfd{fd: fd}, nil
}

// pidOfPidfd reads the pid a pidfd names from /proc/self/fdinfo ("Pid:").
func pidOfPidfd(fd int) (int, error) {
	data, err := os.ReadFile(fmt.Sprintf("/proc/self/fdinfo/%d", fd))
	if err != nil {
		return 0, err
	}
	var pid int
	for _, line := range strings.Split(string(data), "\n") {
		if _, err := fmt.Sscanf(line, "Pid:\t%d", &pid); err == nil {
			return pid, nil
		}
	}
	return 0, errors.New("no pid in the pidfd's fdinfo")
}
