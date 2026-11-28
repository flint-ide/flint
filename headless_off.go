//go:build !headless

package main

import (
	as "flint/internal/agentsession"
	"flint/internal/cli"
)

// The seams the headless build fills (daemon_headless.go,
// docs/design/headless.md); no-ops in the desktop and server builds.

// headlessBuild: this is the desktop or the server build.
const headlessBuild = false

// cliClassifier is the command line's caller check: classify as it is.
func (a *App) cliClassifier(classify func(pid int) cli.Caller) func(pid int) cli.Caller {
	return classify
}

// headlessEvent: the window's chat answers the agents' permission requests.
func (a *App) headlessEvent(as.Event) {}

// cliLock: the command line's socket takes its lock itself.
func (a *App) cliLock() func() { return nil }
