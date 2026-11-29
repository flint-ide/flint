//go:build !windows

package execpath

import "os/exec"

func setCmdLine(*exec.Cmd, string) {}
