//go:build windows

package proctree

import (
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

const stillActive = 259

// pidGone: no process with this id is running.
func pidGone(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return true // gone (or not ours to see, which a child of the test never is)
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return true
	}
	return code != stillActive
}

func TestIsolateHidesTheConsoleWindow(t *testing.T) {
	cmd := exec.Command("cmd")
	Isolate(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NO_WINDOW == 0 {
		t.Errorf("SysProcAttr = %+v, want CREATE_NO_WINDOW", cmd.SysProcAttr)
	}
}
