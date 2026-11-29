//go:build windows

package terminal

import (
	"errors"
	"time"
)

// ptySupported: Windows terminals (ConPTY) are stage (b) of docs/design/windows.md.
// Start refuses first, so the functions below are never reached.
const ptySupported = false

var errNoTerminal = errors.New("terminals are not supported on Windows yet")

func hangUp(*session, time.Duration) {}

func foregroundGroup(uintptr) (int, error) { return 0, errNoTerminal }

func processArgs(int) ([]string, error) { return nil, errNoTerminal }

func processCwd(int) (string, error) { return "", errNoTerminal }
