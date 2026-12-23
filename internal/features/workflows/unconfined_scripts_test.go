//go:build darwin || linux

package workflows

import (
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/feature/featuretest"
)

// The precedence for script steps (docs/design/windows.md, stage c): where
// there is no sandbox, the sandbox is asked for and the user has not allowed
// running without it, a workflow with a script step is refused as a whole
// with the way out; allowed, it runs like workflows.sandbox off, after the
// per-checkout OK; where nothing can be allowed it fails closed as before.
func TestScriptStepsWithoutASandboxFollowTheSwitch(t *testing.T) {
	refusal := "This workflow has script steps, which Flint runs in a sandbox, and Flint has no sandbox for Windows. To run them anyway, turn on Settings ▸ Windows ▸ Run without a sandbox ▸ Workflow script steps."
	for _, tc := range []struct {
		name    string
		support feature.SandboxSupport
		sandbox string
		state   string
		refused string // the start error, "" when it starts
		asked   bool
	}{
		{"off: refused with the how-to", feature.SandboxSupport{UnconfinedRefusal: refusal}, SandboxOn, SandboxUnavailable, refusal, false},
		{"on: starts after the per-checkout OK", feature.SandboxSupport{Unconfined: true}, SandboxOn, SandboxUnconfined, "", true},
		{"no switch on this system: unchanged, fails closed later", feature.SandboxSupport{}, SandboxOn, SandboxUnavailable, "", false},
		{"sandbox setting off: the switch is not needed", feature.SandboxSupport{UnconfinedRefusal: refusal}, SandboxOff, SandboxOff, "", true},
		{"a sandbox that exists confines, whatever the rest says", feature.SandboxSupport{Available: true, Unconfined: true, UnconfinedRefusal: refusal}, SandboxOn, SandboxOn, "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := consentFixture(t)
			f.settings(base(func(s *Settings) { s.Sandbox = tc.sandbox }))
			f.h.SetScriptSandbox(tc.support)
			f.h.Choice = unsandboxedButton
			l, err := f.api.List(f.root)
			if err != nil {
				t.Fatal(err)
			}
			if l.Sandbox != tc.state {
				t.Errorf("Listing.Sandbox = %q, want %q", l.Sandbox, tc.state)
			}
			_, err = f.startCheck(f.root)
			switch {
			case tc.refused != "":
				if err == nil || err.Error() != tc.refused {
					t.Fatalf("start error = %v, want the refusal", err)
				}
				if len(f.api.Runs()) != 0 || len(f.h.Requested()) != 0 || len(f.h.Asked()) != 0 {
					t.Errorf("a refused start made something: %d runs, %d asks", len(f.api.Runs()), len(f.h.Asked()))
				}
			case err != nil:
				t.Fatal(err)
			}
			if tc.refused == "" && (len(f.h.Asked()) > 0) != tc.asked {
				t.Errorf("asked = %v, want %v", f.h.Asked(), tc.asked)
			}
		})
	}
}

// A workflow without a script step is not affected by the script switch.
func TestWorkflowWithoutScriptsIgnoresTheScriptSwitch(t *testing.T) {
	f := consentFixture(t)
	writeFile(t, ProjectDir(f.root)+"/plain.md", plainWorkflow)
	f.h.SetScriptSandbox(feature.SandboxSupport{UnconfinedRefusal: "turn it on"})
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "plain", Description: "Fix it"}); err != nil {
		t.Fatalf("a workflow without script steps: %v", err)
	}
}

// Allowed, the step runs with no sandbox and says so to the host, which
// checks the permission again.
func TestUnconfinedScriptStepRunsWithoutSandbox(t *testing.T) {
	f := newFixture(t)
	writeFile(t, ProjectDir(f.root)+"/check.md", scriptWorkflow)
	f.h.SetScriptSandbox(feature.SandboxSupport{Unconfined: true})
	f.allowUnsandboxed()
	f.h.SetRunResult("test", feature.RunResult{ID: "run-1", Code: 1, Output: "FAIL"}, nil)
	v := f.start("check")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.chatOf(v.ID, 0)
	if runs := f.h.Runs(); len(runs) != 1 || runs[0] != (featuretest.RunCall{Task: v.Task, Name: "test", Unconfined: true}) {
		t.Errorf("runs %+v", runs)
	}
	if !strings.Contains(scriptLinesFor(t, f), "WITHOUT a sandbox") {
		t.Error("the confirmation does not say the script runs without a sandbox")
	}
}

func scriptLinesFor(t *testing.T, f *fixture) string {
	t.Helper()
	c, err := f.api.checkRun(runRequest{dir: f.root, workflow: "check", description: "x"})
	if err != nil {
		t.Fatal(err)
	}
	return f.api.scriptLines(c)
}
