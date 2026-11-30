package settings

// Windows holds the settings that only matter on Windows, read and kept on
// every system so one settings.json can be shared between machines
// (docs/design/windows.md, stage c).
type Windows struct {
	// AllowUnconfined says, per kind of process, that the user wants it to run
	// without a sandbox on Windows, where Flint has none. It counts only once
	// the user confirmed it in a native dialog on this machine
	// (internal/unconfined); a true value here alone does nothing.
	AllowUnconfined AllowUnconfined `json:"allowUnconfined"`
}

// AllowUnconfined is one switch per kind of process; all are off by default.
type AllowUnconfined struct {
	// Agents: agent chats, tasks, headless agents, workflow agent steps.
	Agents bool `json:"agents"`
	// ScriptSteps: workflow script steps that other systems run in the sandbox.
	ScriptSteps bool `json:"scriptSteps"`
	// Extensions: the processes of extensions that have a program.
	Extensions bool `json:"extensions"`
}

// Kind reports the switch of a kind named as in sandbox.Kind ("agents",
// "scriptSteps", "extensions"); unknown kinds are false.
func (a AllowUnconfined) Kind(kind string) bool {
	switch kind {
	case "agents":
		return a.Agents
	case "scriptSteps":
		return a.ScriptSteps
	case "extensions":
		return a.Extensions
	}
	return false
}

// WithKind returns a with the switch of kind set; unknown kinds change nothing.
func (a AllowUnconfined) WithKind(kind string, on bool) AllowUnconfined {
	switch kind {
	case "agents":
		a.Agents = on
	case "scriptSteps":
		a.ScriptSteps = on
	case "extensions":
		a.Extensions = on
	}
	return a
}
