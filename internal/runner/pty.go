package runner

// useTerminal reports whether a run goes in a pseudo-terminal: it asked for
// one and the system has them.
func useTerminal(spec Spec, supported bool) bool { return spec.PTY && supported }
