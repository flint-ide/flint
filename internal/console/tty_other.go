//go:build !linux

package console

import "errors"

// IsTerminal is false: the console is for Linux only (the headless build).
func IsTerminal(int) bool { return false }

// InForeground is false: there is no console outside Linux.
func InForeground(int) bool { return false }

// Open fails: there is no console outside Linux, so every question is
// refused there.
func Open(int) (*Console, error) {
	return nil, errors.New("the console is available on Linux only")
}
