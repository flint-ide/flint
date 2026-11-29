//go:build !windows

package runner

import "os/exec"

// setCmdLine does nothing: only a Windows shell line carries a command line
// of its own (runconfig.Command.CmdLine).
func setCmdLine(*exec.Cmd, string) {}
