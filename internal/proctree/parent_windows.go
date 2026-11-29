//go:build windows

package proctree

import (
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

// Parent describes pid: its parent's pid (from a snapshot of the process
// table, with a parent that started after it taken for a recycled id and
// reported as 0) and whether its token's user is ours (UID SameUser) or not
// (OtherUser, also for a process that cannot be opened). Windows has neither
// sessions of the Unix kind nor controlling terminals: SID is 0 and TTY false.
func Parent(pid int) (Proc, error) {
	if pid <= 0 {
		return Proc{}, fmt.Errorf("no process %d", pid)
	}
	snap, err := windows.CreateToolhelp32Snapshot(windows.TH32CS_SNAPPROCESS, 0)
	if err != nil {
		return Proc{}, fmt.Errorf("process %d: %w", pid, err)
	}
	defer windows.CloseHandle(snap)
	e := windows.ProcessEntry32{Size: uint32(unsafe.Sizeof(windows.ProcessEntry32{}))}
	found := false
	for err := windows.Process32First(snap, &e); err == nil; err = windows.Process32Next(snap, &e) {
		if int(e.ProcessID) == pid {
			found = true
			break
		}
	}
	if !found {
		return Proc{}, fmt.Errorf("process %d: not running", pid)
	}
	ppid := int(e.ParentProcessID)
	ppid = parentOf(startTime(uint32(pid)), startTime(uint32(ppid)), ppid)
	uid := OtherUser
	if sameUser(uint32(pid)) {
		uid = SameUser
	}
	return Proc{PID: pid, PPID: ppid, UID: uid}, nil
}

// startTime is the creation time of a process, 0 when it cannot be read.
func startTime(pid uint32) uint64 {
	if pid == 0 {
		return 0
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return 0
	}
	defer windows.CloseHandle(h)
	var create, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &create, &exit, &kernel, &user); err != nil {
		return 0
	}
	return uint64(create.HighDateTime)<<32 | uint64(create.LowDateTime)
}

// sameUser: the process's token user is the current process's.
func sameUser(pid uint32) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, pid)
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var tok windows.Token
	if err := windows.OpenProcessToken(h, windows.TOKEN_QUERY, &tok); err != nil {
		return false
	}
	defer tok.Close()
	them, err := tok.GetTokenUser()
	if err != nil {
		return false
	}
	us, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return false
	}
	return windows.EqualSid(them.User.Sid, us.User.Sid)
}
