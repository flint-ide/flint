package workflows

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
)

// plainWorkflow has no script step, in any project.
const plainWorkflow = "## Do\n\nDo it.\n\n## Approve\ntype: gate\n"

func joined[S any](steps []S, title func(S) string) string {
	var out []string
	for _, s := range steps {
		out = append(out, title(s))
	}
	return strings.Join(out, " ")
}

// A built-in's Test step is there where it can run, and left out, saying
// why, where it cannot: in the list, in a run and in its log.
func TestBuiltinTestStepFitsTheProject(t *testing.T) {
	for _, tc := range []struct {
		name    string
		tests   bool
		sandbox feature.SandboxSupport
		steps   string
		left    string
	}{
		{"a project with tests", true, feature.SandboxSupport{Available: true}, "Plan Implement Test Review Approve", ""},
		{"a project without", false, feature.SandboxSupport{Available: true}, "Plan Implement Review Approve", `no run configuration named "test"`},
		{"no sandbox", true, feature.SandboxSupport{UnconfinedRefusal: "turn it on"}, "Plan Implement Review Approve", "this system has none"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t)
			if tc.tests {
				f.h.SetRunLaunch(f.root, "test", feature.RunLaunch{Name: "test", Commands: []feature.RunCommand{{Line: "make test"}}})
			}
			f.h.SetScriptSandbox(tc.sandbox)
			l, err := f.api.List(f.root)
			if err != nil {
				t.Fatal(err)
			}
			i := slices.IndexFunc(l.Workflows, func(w WorkflowView) bool { return w.Name == "feature" })
			w := l.Workflows[i]
			if got := joined(w.Steps, func(s StepView) string { return s.Title }); got != tc.steps {
				t.Errorf("listed steps %s", got)
			}
			if (w.LeftOut == "") != (tc.left == "") || !strings.Contains(w.LeftOut, tc.left) {
				t.Errorf("left out: %q", w.LeftOut)
			}
			r, _ := f.e.get(f.start("feature").ID)
			if got := joined(r.Steps, func(s Step) string { return s.Title }); got != tc.steps {
				t.Errorf("run steps %s", got)
			}
			logged := slices.ContainsFunc(r.Log, func(e LogEntry) bool { return tc.left != "" && strings.Contains(e.Text, tc.left) })
			if logged != (tc.left != "") {
				t.Errorf("log %+v", r.Log)
			}
		})
	}
}

// The same holds inside a workflow that names a built-in; the script step
// the user wrote stays, to fail and say what is missing.
func TestOnlyBuiltinScriptStepsAreLeftOut(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "mine.md"), "## Ship\ntype: workflow\nworkflow: feature\n\n## Check\ntype: script\nrun: test\n")
	r, _ := f.e.get(f.start("mine").ID)
	if got := joined(r.Steps, func(s Step) string { return s.ID }); got != "ship-plan ship-implement ship-review ship-approve check" {
		t.Errorf("steps %s", got)
	}
}

// In a run across repositories the step runs in the first, as the review.
func TestBuiltinTestStepAcrossRepositories(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	f.h.SetRunLaunch(f.root, "test", feature.RunLaunch{Name: "test"})
	r, _ := f.e.get(f.startMulti("feature", web).ID)
	i := slices.IndexFunc(r.Steps, func(s Step) bool { return s.ID == "test" })
	if i < 0 || r.Steps[i].Repo != "api" {
		t.Errorf("steps %+v", r.Steps)
	}
}

// In Restricted Mode Flint cannot tell whether the step fits: it is listed,
// and nothing claims that the project has no tests.
func TestBuiltinTestStepInRestrictedMode(t *testing.T) {
	f := newFixture(t)
	f.h.SetUntrusted(f.root)
	l, err := f.api.List(f.root)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range l.Workflows {
		if w.LeftOut != "" || len(w.Steps) != 5 {
			t.Errorf("%s: left out %q, %d steps", w.Name, w.LeftOut, len(w.Steps))
		}
	}
}
