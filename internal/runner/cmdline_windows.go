//go:build windows

package runner

import (
	"os/exec"
	"syscall"
)

// setCmdLine runs a shell line with the exact command line cmd.exe expects
// (cmd.exe /d /s /c "line"): Go's own quoting would escape the line's quotes
// with backslashes, which cmd.exe does not read.
func setCmdLine(cmd *exec.Cmd, line string) {
	if line == "" {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = line
}
