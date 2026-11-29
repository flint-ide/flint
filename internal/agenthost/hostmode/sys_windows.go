//go:build windows

package hostmode

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// hostLock is the held lock of host.lock. Windows releases it when the
// process dies, as flock is released on Unix, so a crashed host never leaves a
// lock behind.
type hostLock struct{ h windows.Handle }

// acquireLock takes an exclusive lock on the first byte of path without
// waiting. The file is opened as itself when it is a link (FILE_FLAG_OPEN_REPARSE_POINT)
// and a link is refused, so a planted one is never followed. Losing returns
// ErrAlreadyRunning.
func acquireLock(path string) (*hostLock, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return nil, err
	}
	h, err := windows.CreateFile(p, windows.GENERIC_READ|windows.GENERIC_WRITE,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE, nil, windows.OPEN_ALWAYS,
		windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, fmt.Errorf("open the lock file: %w", err)
	}
	var info windows.ByHandleFileInformation
	if err := windows.GetFileInformationByHandle(h, &info); err != nil {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("check the lock file: %w", err)
	}
	if info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		windows.CloseHandle(h)
		return nil, fmt.Errorf("%s is a link", path)
	}
	var ov windows.Overlapped
	if err := windows.LockFileEx(h, windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, &ov); err != nil {
		windows.CloseHandle(h)
		if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
			return nil, ErrAlreadyRunning
		}
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	return &hostLock{h}, nil
}

// release drops the lock. The file stays, as on Unix.
func (l *hostLock) release() { _ = windows.CloseHandle(l.h) }

// withUmask: Windows has no umask; privacy comes from the access lists.
func withUmask(_ int, fn func()) { fn() }

// ownerUID: there are no uids on Windows (checkOwner reads the owner's SID).
func ownerUID(os.FileInfo) (uint32, bool) { return 0, false }

// launchHost starts the host so that it outlives its starter: no console, a
// process group of its own, and out of the starter's job object when that is
// allowed (a window run from another IDE's terminal sits in a job that may
// kill what is left in it). The readiness pipe's write end is passed as an
// inherited handle, named by value in the flag.
func launchHost(exe, configDir string, null, w *os.File) (*exec.Cmd, error) {
	start := func(flags uint32) (*exec.Cmd, error) {
		cmd := hostCommand(exe, configDir, null, strconv.FormatUint(uint64(w.Fd()), 10))
		cmd.SysProcAttr = &syscall.SysProcAttr{
			CreationFlags:              flags,
			AdditionalInheritedHandles: []syscall.Handle{syscall.Handle(w.Fd())},
		}
		return cmd, cmd.Start()
	}
	cmd, err := start(hostCreationFlags(true))
	if errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		// The job forbids breaking away: start inside it, as well as we can.
		cmd, err = start(hostCreationFlags(false))
	}
	return cmd, err
}

// hostCreationFlags are the process creation flags of the host: detached
// from the console, in a process group of its own, with no window, and out
// of the starter's job when breakaway is true.
func hostCreationFlags(breakaway bool) uint32 {
	flags := uint32(windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP | windows.CREATE_NO_WINDOW)
	if breakaway {
		flags |= windows.CREATE_BREAKAWAY_FROM_JOB
	}
	return flags
}
