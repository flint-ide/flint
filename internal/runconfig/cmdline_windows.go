//go:build windows

package runconfig

import (
	"os/exec"
	"syscall"
)

// ApplyCmdLine runs a shell line with the exact command line cmd.exe expects
// (cmd.exe /d /s /c "line"): Go's own quoting would escape the line's quotes
// with backslashes, which cmd.exe does not read. Every process that runs a
// Command (the runner, the debugger's "before") calls it before Start.
func (c Command) ApplyCmdLine(cmd *exec.Cmd) {
	if c.CmdLine == "" {
		return
	}
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CmdLine = c.CmdLine
}
