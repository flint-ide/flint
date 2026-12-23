// Package confinetest is a stand-in for the sandbox launcher in the agent
// drivers' tests: a confiner that starts the agent through a shell script
// which records its arguments and one marker variable, then execs the agent.
// No real sandbox is applied.
package confinetest

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/agentsession"
)

// Marker is the variable the confiner adds and the wrapper records.
const Marker = "FLINT_CONFINETEST_MARK"

// Wrapper is a recording confiner and where it records.
type Wrapper struct {
	Script string
	log    string
	// Env is the environment the agent started last was to get.
	Env []string
}

// New writes the wrapper script into a temporary folder of t.
func New(t *testing.T) *Wrapper {
	t.Helper()
	dir := t.TempDir()
	w := &Wrapper{Script: filepath.Join(dir, "launch"), log: filepath.Join(dir, "launch.log")}
	script := "#!/bin/sh\nprintf '%s\\n' \"$" + Marker + "\" \"$@\" >> '" + w.log + "'\nexec \"$@\"\n"
	if err := os.WriteFile(w.Script, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return w
}

// Confiner returns the confiner: the wrapper in front of argv, the marker
// added to env.
func (w *Wrapper) Confiner() agentsession.Confiner {
	return func(argv, env []string) ([]string, []string, error) {
		w.Env = env
		return append([]string{w.Script}, argv...), append(env, Marker+"=confined"), nil
	}
}

// Runs returns one entry per process the wrapper started: the marker's
// value, then the arguments.
func (w *Wrapper) Runs() [][]string {
	data, err := os.ReadFile(w.log)
	if err != nil {
		return nil
	}
	var runs [][]string
	var cur []string
	for _, line := range strings.Split(strings.TrimSuffix(string(data), "\n"), "\n") {
		if line == "confined" {
			if cur != nil {
				runs = append(runs, cur)
			}
			cur = []string{line}
			continue
		}
		cur = append(cur, line)
	}
	if cur != nil {
		runs = append(runs, cur)
	}
	return runs
}
