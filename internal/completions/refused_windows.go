//go:build windows

package completions

import (
	"errors"
	"syscall"

	"golang.org/x/sys/windows"
)

// connRefused reports whether err is a refused connection. Winsock reports
// WSAECONNREFUSED, which syscall.ECONNREFUSED (an invented value on Windows)
// does not match.
func connRefused(err error) bool {
	return errors.Is(err, windows.WSAECONNREFUSED) || errors.Is(err, syscall.ECONNREFUSED)
}
