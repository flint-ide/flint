//go:build windows

package shellenv

import "errors"

// ErrNoTypedAgents is why Flint types no agent into a Windows terminal: it
// would have to compose a PowerShell or cmd.exe line with the agent's
// arguments (docs/design/windows.md, "Not yet (stage c)"). Replacing this
// file lifts it.
var ErrNoTypedAgents = errors.New("Flint does not type agent commands into Windows terminals yet: start the agent in a chat, or type the command yourself")

// CheckTypedAgent reports whether Flint may type an agent's command line into
// a terminal tab.
func CheckTypedAgent() error { return ErrNoTypedAgents }
