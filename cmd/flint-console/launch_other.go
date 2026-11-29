//go:build !windows

package main

import (
	"os/exec"

	"flint/internal/proctree"
)

// appName is the program this one starts (this command is built here only so
// that it is checked; the launcher on macOS is scripts/flint).
const appName = "flint"

func detach(cmd *exec.Cmd, _ bool) { proctree.Isolate(cmd) }

func breakawayDenied(error) bool { return false }
