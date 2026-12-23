//go:build windows

// Package proctree starts a command so that the whole tree it starts can be
// ended at once. Windows has no process groups: Kill uses taskkill /T, which
// follows parent process ids.
package proctree

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"

	"golang.org/x/sys/windows"
)

// Isolate is NoWindow: there is no process group to create.
func Isolate(cmd *exec.Cmd) { NoWindow(cmd) }

// NoWindow keeps cmd (not started yet) from opening a console window, which a
// console program started by the GUI build otherwise does.
func NoWindow(cmd *exec.Cmd) {
	if cmd.SysProcAttr == nil {
		cmd.SysProcAttr = &syscall.SysProcAttr{}
	}
	cmd.SysProcAttr.CreationFlags |= windows.CREATE_NO_WINDOW
}

// taskkillExit is taskkill's exit status for a process that does not exist.
const taskkillExit = 128

// Kill force-kills p and the processes it started. A process that is already
// gone is not an error, nor is one that never started.
//
// Known limit: taskkill works from the bare process id, and Windows reuses
// ids quickly, so a call after the process was already waited for could in
// principle hit an unrelated process. Callers kill while they still own a
// live child; a handle-based job object (stage d) closes this.
func Kill(p *os.Process) error {
	if p == nil {
		return nil
	}
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	// The absolute path, never PATH; the pid is an integer.
	cmd := exec.Command(filepath.Join(dir, "taskkill.exe"), "/T", "/F", "/PID", strconv.Itoa(p.Pid))
	Isolate(cmd) // no console window flashing up from the GUI build
	out, err := cmd.CombinedOutput()
	if err == nil {
		return nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) && ee.ExitCode() == taskkillExit {
		return nil
	}
	return errors.New("taskkill: " + err.Error() + ": " + string(out))
}

// Terminate is Kill: a GUI process has no console to send Ctrl+C to.
func Terminate(p *os.Process) error { return Kill(p) }

// Interrupt is Kill, for the same reason.
func Interrupt(p *os.Process) error { return Kill(p) }
