//go:build windows

package main

import (
	"errors"
	"os/exec"

	"golang.org/x/sys/windows"

	"flint/internal/proctree"
)

// appName is the GUI program this one starts.
const appName = "flint.exe"

// detach keeps the app out of the terminal's console and process group, so
// closing the terminal or pressing Ctrl+C does not end it. With breakaway it
// also leaves the terminal tab's job object, which ends its processes when the
// tab closes (the tab's job allows this).
func detach(cmd *exec.Cmd, breakaway bool) {
	proctree.Isolate(cmd)
	cmd.SysProcAttr.CreationFlags |= windows.DETACHED_PROCESS | windows.CREATE_NEW_PROCESS_GROUP
	if breakaway {
		cmd.SysProcAttr.CreationFlags |= windows.CREATE_BREAKAWAY_FROM_JOB
	}
}

// breakawayDenied reports that the job forbids leaving it.
func breakawayDenied(err error) bool { return errors.Is(err, windows.ERROR_ACCESS_DENIED) }
