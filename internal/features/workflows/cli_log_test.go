//go:build darwin || linux

package workflows

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/cli"
	"flint/internal/feature"
)

func TestCLIRunLog(t *testing.T) {
	f := newCLIFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "tested.md"), "## Code\n\nCode it.\n\n## Test\ntype: script\nrun: test\non-fail: Code\n")
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Code: 1, Output: "FAIL", Log: goTestFailure, LogCut: true}, nil)
	v := f.start("tested")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.chatOf(v.ID, 0)

	tests := []struct {
		name   string
		args   []string
		code   int
		stdout string
		stderr string
	}{
		{name: "the step that failed last", args: []string{"run", "log", v.ID}, stdout: goTestFailure},
		{name: "a step and attempt", args: []string{"run", "log", v.ID, "test", "--attempt", "1"}, stdout: goTestFailure},
		{name: "by title", args: []string{"run", "log", v.ID, "Test"}, stdout: goTestFailure},
		{name: "an attempt not kept", args: []string{"run", "log", v.ID, "test", "--attempt", "2"}, code: 1, stderr: "keeps no output of attempt 2"},
		{name: "a step without output", args: []string{"run", "log", v.ID, "code"}, code: 1, stderr: "keeps no output"},
		{name: "an unknown step", args: []string{"run", "log", v.ID, "nope"}, code: 1, stderr: `no step "nope"`},
		{name: "a bad attempt", args: []string{"run", "log", v.ID, "--attempt", "0"}, code: cli.ExitUsage, stderr: "--attempt must be"},
		{name: "an unknown run", args: []string{"run", "log", "0123456789abcdef"}, code: 1},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out, errs, code := f.flint("", tt.args...)
			if code != tt.code || !strings.Contains(errs, tt.stderr) || tt.stdout != "" && !strings.HasPrefix(out, tt.stdout) {
				t.Errorf("flint %q = %d\n%s\n%s", tt.args, code, out, errs)
			}
		})
	}
	if _, errs, _ := f.flint("", "run", "log", v.ID); !strings.Contains(errs, "middle was left out") {
		t.Errorf("no note for a cut output: %q", errs)
	}
	out, _, code := f.flint("", "run", "log", v.ID, "--json")
	var got struct {
		Run, Step, Text string
		Attempt         int
		Size            int64
		Cut             bool
	}
	if code != 0 || json.Unmarshal([]byte(out), &got) != nil || got.Run != v.ID || got.Step != "test" || got.Attempt != 1 || !got.Cut || got.Text != goTestFailure {
		t.Errorf("--json = %d %s", code, out)
	}
	// A reading command: an agent may run it.
	f.agent.Store(true)
	if _, errs, code := f.flint("", "run", "log", v.ID); code != 0 {
		t.Errorf("an agent's run log = %d %q", code, errs)
	}
}
