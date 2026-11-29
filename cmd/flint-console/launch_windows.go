//go:build windows

package main

import (
	"os/exec"

	"golang.org/x/sys/windows"

	"flint/internal/proctree"
)

// appName is the GUI program this one starts.
const appName = "flint.exe"

// detach keeps the app out of the terminal's console and process group, so
// closing the terminal or pressing Ctrl+C does not end it.
func detach(cmd *exec.Cmd) {
	proctree.Isolate(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
}
