package terminal

import (
	"io"
	"time"
)

// console is a shell running in a pseudo-terminal: creack/pty on Unix
// (console_unix.go), ConPTY on Windows (console_windows.go, internal/conpty).
type console interface {
	io.ReadWriter // output of the terminal / input to it
	Resize(cols, rows int) error
	Pid() int // the shell's
	// Foreground is the process the user is running in the terminal: the
	// shell's pid (or 0) at the prompt, a command's while one runs.
	Foreground() (int, error)
	// HangUp is closing the terminal window: SIGHUP to the group on Unix,
	// ClosePseudoConsole on Windows; after grace, unless gone is closed, the
	// whole tree is killed.
	HangUp(gone <-chan struct{}, grace time.Duration)
	// Wait waits for the shell and returns its exit code. Read returns EOF
	// once the shell has exited and its output is drained.
	Wait() (int, error)
	Close() error
}
