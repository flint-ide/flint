//go:build linux

package console

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// IsTerminal reports whether fd is a terminal.
func IsTerminal(fd int) bool {
	_, err := unix.IoctlGetTermios(fd, unix.TCGETS)
	return err == nil
}

// InForeground reports whether this process's group is the foreground
// process group of the terminal at fd (TIOCGPGRP equals getpgrp()): false
// when fd is no terminal, is not this process's controlling terminal, or
// the shell runs this process in the background (cmd &).
func InForeground(fd int) bool {
	pgrp, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	return err == nil && pgrp == unix.Getpgrp()
}

// Open is the console on the terminal at fd, which it reads and writes;
// pending input is flushed (TCFLSH, TCIFLUSH) before each question.
func Open(fd int) (*Console, error) {
	if !IsTerminal(fd) {
		return nil, errors.New("not a terminal")
	}
	f := os.NewFile(uintptr(fd), "console")
	if f == nil {
		return nil, errors.New("not an open file")
	}
	flush := func() error { return unix.IoctlSetInt(fd, unix.TCFLSH, unix.TCIFLUSH) }
	return New(f, f, flush), nil
}
