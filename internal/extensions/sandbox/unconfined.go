package sandbox

import (
	"fmt"
	"sync"
)

// Kind is a kind of process that macOS and Linux run confined (or refuse) and
// that Windows can run unconfined when the user allowed that kind
// (docs/design/windows.md, stage c).
type Kind string

const (
	// KindAgents: agent chats, tasks, headless agents, workflow agent steps.
	KindAgents Kind = "agents"
	// KindScriptSteps: workflow script steps that would run in the sandbox.
	KindScriptSteps Kind = "scriptSteps"
	// KindExtensions: processes of extensions that have a program.
	KindExtensions Kind = "extensions"
)

// Kinds lists every kind, in the order Settings shows them.
var Kinds = []Kind{KindAgents, KindScriptSteps, KindExtensions}

// Valid reports whether k is a known kind.
func (k Kind) Valid() bool {
	for _, v := range Kinds {
		if v == k {
			return true
		}
	}
	return false
}

var (
	policyMu sync.RWMutex
	policy   func(Kind) bool
)

// SetUnconfinedPolicy installs what the user allowed (unconfined.Allowed.Has).
// Until it is called, nothing is allowed.
func SetUnconfinedPolicy(allowed func(Kind) bool) {
	policyMu.Lock()
	policy = allowed
	policyMu.Unlock()
}

func policyAllows(k Kind) bool {
	policyMu.RLock()
	p := policy
	policyMu.RUnlock()
	return p != nil && p(k)
}

// switchPlace names where each switch is, for the how-to in refusals.
var switchPlace = map[Kind]string{
	KindAgents:      "Agents",
	KindScriptSteps: "Workflow script steps",
	KindExtensions:  "Extension programs",
}

// NotAllowedError is the refusal on Windows: Flint has no sandbox there, and
// the user has not allowed this kind of process to run without one.
type NotAllowedError struct{ Kind Kind }

func (e *NotAllowedError) Error() string {
	place := "Settings ▸ Windows ▸ Run without a sandbox ▸ " + switchPlace[e.Kind]
	switch e.Kind {
	case KindAgents:
		return "Agents do not run on Windows unless you allow it: Flint has no sandbox for Windows, so an agent would run with all your rights. To run agents anyway, turn on " + place + "."
	case KindScriptSteps:
		return "This workflow has script steps, which Flint runs in a sandbox, and Flint has no sandbox for Windows. To run them anyway, turn on " + place + " (or switch the sandbox off in Settings ▸ Workflows)."
	case KindExtensions:
		return "Extension programs do not run on Windows unless you allow it: Flint has no sandbox for Windows, so an extension's program would run with all your rights. To run them anyway, turn on " + place + "."
	}
	return fmt.Sprintf("%s do not run on Windows unless you allow it: Flint has no sandbox for Windows.", e.Kind)
}

// Is makes errors.Is(err, &NotAllowedError{Kind: k}) match by kind.
func (e *NotAllowedError) Is(target error) bool {
	t, ok := target.(*NotAllowedError)
	return ok && (t.Kind == "" || t.Kind == e.Kind)
}

// decideUnconfined is the rule, with the system as a parameter so the table
// test runs everywhere: macOS and Linux never consult the policy.
func decideUnconfined(goos string, k Kind, allowed bool) (bool, error) {
	if goos != "windows" {
		return false, nil
	}
	if !allowed {
		return false, &NotAllowedError{Kind: k}
	}
	return true, nil
}

// CheckUnconfined is Unconfined's error: nil on macOS and Linux.
func CheckUnconfined(k Kind) error {
	_, err := Unconfined(k)
	return err
}
