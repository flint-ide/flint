//go:build !unix

package codex

import (
	"os"
	"os/exec"

	"flint/internal/proctree"
)

// isolateProcessTree keeps the child from opening a console window; there is
// no process group on Windows (proctree).
func isolateProcessTree(cmd *exec.Cmd) { proctree.Isolate(cmd) }

// terminateTree ends the server's tree; there is no portable graceful signal.
func terminateTree(p *os.Process) error { return proctree.Terminate(p) }

// killTree force-kills the server and its descendants (taskkill by absolute path).
func killTree(p *os.Process) error { return proctree.Kill(p) }
