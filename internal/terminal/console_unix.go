//go:build unix

package terminal

import (
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"github.com/creack/pty"
	"golang.org/x/sys/unix"
)

// unixConsole is a shell on a pty.
type unixConsole struct {
	cmd *exec.Cmd
	pty *os.File
}

func startConsole(shell string, args []string, dir string, env []string, cols, rows int) (console, error) {
	cmd := exec.Command(shell, args...)
	cmd.Dir = dir
	cmd.Env = env
	ptmx, err := pty.StartWithSize(cmd, winsize(cols, rows))
	if err != nil {
		return nil, err
	}
	return &unixConsole{cmd: cmd, pty: ptmx}, nil
}

func (c *unixConsole) Read(p []byte) (int, error)  { return c.pty.Read(p) }
func (c *unixConsole) Write(p []byte) (int, error) { return c.pty.Write(p) }
func (c *unixConsole) Pid() int                    { return c.cmd.Process.Pid }
func (c *unixConsole) Close() error                { return c.pty.Close() }

// Resize sets the window size through SyscallConn, not Fd(): Fd() would race with
// a Close from pump (it reads the descriptor without holding it) and would switch
// the PTY to blocking reads. Control holds the descriptor open while it runs.
func (c *unixConsole) Resize(cols, rows int) error {
	rc, err := c.pty.SyscallConn()
	if err != nil {
		return err
	}
	var serr error
	ws := winsize(cols, rows)
	if err := rc.Control(func(fd uintptr) {
		serr = unix.IoctlSetWinsize(int(fd), unix.TIOCSWINSZ, &unix.Winsize{Row: ws.Rows, Col: ws.Cols})
	}); err != nil {
		return err
	}
	return serr
}

func (c *unixConsole) Foreground() (int, error) {
	rc, err := c.pty.SyscallConn() // not Fd(): that would switch the PTY to blocking reads
	if err != nil {
		return 0, err
	}
	pgid, ferr := 0, error(nil)
	if err := rc.Control(func(fd uintptr) { pgid, ferr = foregroundGroup(fd) }); err != nil {
		return 0, err
	}
	return pgid, ferr
}

func (c *unixConsole) Wait() (int, error) {
	if err := c.cmd.Wait(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return exitErr.ExitCode(), nil
		}
		return -1, nil
	}
	return 0, nil
}

// HangUp sends SIGHUP to the shell's process group (pty.Start makes it a session leader),
// which is what closing a terminal window does. A shell that ignores SIGHUP
// would live on (and, in the background host, hold its id), so after grace
// the group is killed unless the shell has been waited for by then.
func (c *unixConsole) HangUp(gone <-chan struct{}, grace time.Duration) {
	if c.cmd.Process != nil {
		pid := c.cmd.Process.Pid
		_ = syscall.Kill(-pid, syscall.SIGHUP)
		go func() {
			timer := time.NewTimer(grace)
			defer timer.Stop()
			select {
			case <-gone:
			case <-timer.C:
				_ = syscall.Kill(-pid, syscall.SIGKILL)
			}
		}()
	}
	_ = c.pty.Close()
}

func winsize(cols, rows int) *pty.Winsize {
	if cols <= 0 {
		cols = 80
	}
	if rows <= 0 {
		rows = 24
	}
	return &pty.Winsize{Cols: uint16(cols), Rows: uint16(rows)}
}

// ptySupported: this system has pseudo-terminals.
func ptySupported() bool { return true }
