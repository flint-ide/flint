// Command flint-console is the `flint` command on Windows (build\bin\flint.com).
//
// flint.exe is built with -H windowsgui, so it has no console: run from a
// terminal, its output goes nowhere and the shell does not wait for it. This
// small console program is what a terminal finds first (PATHEXT lists .COM
// before .EXE): a command (`flint workflow list`, `flint run approve …`) is
// sent to the running Flint and its answer printed; anything else
// (`flint .`, `flint C:\src\app`) starts flint.exe from the same folder with
// the same arguments, detached, and returns at once, as scripts/flint does on
// macOS. It needs no Wails and no window system, so it builds everywhere.
// See docs/design/windows.md.
package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"

	"flint/internal/cli/clisock"
)

func main() {
	clisock.Main() // a command: runs it and exits; otherwise returns
	if err := launchApp(os.Args[1:]); err != nil {
		fmt.Fprintf(os.Stderr, "flint: %v\n", err)
		os.Exit(1)
	}
}

// launchApp starts the app next to this program with args, so that it
// outlives the terminal. The path comes from os.Executable and never from PATH.
func launchApp(args []string) error {
	self, err := os.Executable()
	if err != nil {
		return fmt.Errorf("find flint: %w", err)
	}
	app := filepath.Join(filepath.Dir(self), appName)
	if _, err := os.Stat(app); err != nil {
		return fmt.Errorf("the app is not next to %s: %w", filepath.Base(self), err)
	}
	cmd := exec.Command(app, args...)
	detach(cmd, true)
	err = cmd.Start()
	if err != nil && breakawayDenied(err) {
		// The job forbids breaking away: start inside it, as well as we can.
		cmd = exec.Command(app, args...)
		detach(cmd, false)
		err = cmd.Start()
	}
	if err != nil {
		return fmt.Errorf("start %s: %w", filepath.Base(app), err)
	}
	return cmd.Process.Release()
}
