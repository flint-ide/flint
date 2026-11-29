//go:build !windows

package runconfig

import "os/exec"

// ApplyCmdLine does nothing: only a Windows shell line carries a command line
// of its own (Command.CmdLine).
func (Command) ApplyCmdLine(*exec.Cmd) {}
