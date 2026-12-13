//go:build windows

package main

import (
	"errors"
	"io"
	"os/exec"
)

// Phase 0b decision: no ConPTY here. creack/pty does not support Windows, and a ConPTY
// layer in this spike would only test the Windows pipe, not Gio: what 0b needs from the
// terminal on Windows is the frame time of the renderer under bulk output on a GPU, and
// -synth feeds the same parser and renderer without a shell. Flint's production terminal
// already has its own ConPTY backend (Go code that would not change with the UI toolkit).
func startPTY(argv []string, cols, rows int) (io.ReadWriter, func(cols, rows int), *exec.Cmd, error) {
	return nil, nil, nil, errors.New("terminal spike: there is no pty on Windows (no ConPTY in the spike); use -synth seq:2000000 or -synth dense:50")
}
