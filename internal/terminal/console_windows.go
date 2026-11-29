//go:build windows

package terminal

import (
	"errors"
	"os/exec"
	"path/filepath"
	"time"

	"flint/internal/conpty"
)

// winConsole is a shell in a ConPTY.
type winConsole struct{ c *conpty.Console }

// ptySupported: this Windows has pseudo-consoles (1809 and later).
func ptySupported() bool { return conpty.Available() }

func startConsole(shell string, args []string, dir string, env []string, cols, rows int) (console, error) {
	if !filepath.IsAbs(shell) {
		found, err := exec.LookPath(shell)
		if err != nil {
			return nil, err
		}
		if shell = found; !filepath.IsAbs(shell) {
			return nil, errors.New("the shell must be found by an absolute path")
		}
	}
	c, err := conpty.Start(append([]string{shell}, args...), dir, env, cols, rows)
	if err != nil {
		return nil, err
	}
	return &winConsole{c}, nil
}

func (w *winConsole) Read(p []byte) (int, error)  { return w.c.Read(p) }
func (w *winConsole) Write(p []byte) (int, error) { return w.c.Write(p) }
func (w *winConsole) Resize(cols, rows int) error { return w.c.Resize(cols, rows) }
func (w *winConsole) Pid() int                    { return w.c.Pid() }
func (w *winConsole) Wait() (int, error)          { return w.c.Wait() }
func (w *winConsole) Close() error                { return w.c.Close() }

// Foreground is the newest direct child of the shell that is not the console
// host, 0 at the prompt (see foregroundOf).
func (w *winConsole) Foreground() (int, error) {
	procs, err := w.c.Processes()
	if err != nil {
		return 0, err
	}
	return foregroundOf(w.c.Pid(), procs), nil
}

// HangUp closes the pseudo-console, which sends CTRL_CLOSE_EVENT to every
// program in it, and ends the whole tree after grace unless the shell is gone.
func (w *winConsole) HangUp(gone <-chan struct{}, grace time.Duration) {
	w.c.HangUp()
	go func() {
		timer := time.NewTimer(grace)
		defer timer.Stop()
		select {
		case <-gone:
		case <-timer.C:
			_ = w.c.Kill()
		}
	}()
}
