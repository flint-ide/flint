//go:build headless

package main

import (
	"os"

	"flint/internal/agenthost/hostmode"
	"flint/internal/cli/clisock"
	"flint/internal/diag"
	"flint/internal/extensions/sandbox"
)

// main of the headless build (docs/design/headless.md): no window and no
// web view; `flint daemon <folder>…` runs Flint's core and the command line
// talks to it.
func main() {
	sandbox.Main() // first: started as a sandbox launcher, this never returns
	// The commands talk to the daemon and exit; they name it when it is not
	// running.
	clisock.NotRunning = notRunningText
	clisock.Main()
	// Started with --agent-host this runs the background session host.
	hostmode.Main(hostmode.Options{Version: diag.Version(version), Drivers: registerHostDrivers})
	os.Exit(daemonMain(os.Args[1:]))
}
