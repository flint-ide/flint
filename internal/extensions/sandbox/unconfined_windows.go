//go:build windows

package sandbox

import "errors"

// ErrNoWindowsSandbox is why agents, workflows and extension programs do not
// run on Windows yet (docs/design/windows.md, stages c and d).
var ErrNoWindowsSandbox = errors.New("Flint does not run agents, workflows or extension programs on Windows yet: it has no sandbox for Windows, and running them unconfined will need your explicit agreement (a later version)")

// CheckUnconfined reports whether Flint may run an agent, a workflow or an
// extension program on this system outside the sandbox when the user's
// settings allow that. Stage (c) returns nil once the user agreed to the
// warning; stage (d) adds a real sandbox. Callers do not change.
func CheckUnconfined() error { return ErrNoWindowsSandbox }
