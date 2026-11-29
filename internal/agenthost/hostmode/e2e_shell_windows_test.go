//go:build windows

package hostmode_test

import (
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"

	"flint/internal/terminal"
)

func sayOptions(cwd, say string, hold bool) terminal.Options {
	dir, _ := windows.GetSystemDirectory()
	script := "echo " + say
	if hold {
		script += " & ping -n 60 127.0.0.1 >nul"
	}
	return terminal.Options{Cwd: cwd, Shell: filepath.Join(dir, "cmd.exe"), Args: []string{"/d", "/c", script}}
}

func alive(pid int) bool {
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	return windows.GetExitCodeProcess(h, &code) == nil && code == 259 // STILL_ACTIVE
}

func killPID(pid int) {
	if h, err := windows.OpenProcess(windows.PROCESS_TERMINATE, false, uint32(pid)); err == nil {
		_ = windows.TerminateProcess(h, 1)
		windows.CloseHandle(h)
	}
}

func tempCfg(t *testing.T) string { return t.TempDir() }
