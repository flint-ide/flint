//go:build darwin || linux

package workflows

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// A run's expected paths reach its agent task; bad ones refuse the start
// before any task is asked for.
func TestStartPassesExpectedPaths(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "do.md"), "## Do\n\nDo it.\n")
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "do", Description: "x", ExpectedPaths: []string{"/abs"}}); err == nil ||
		!strings.Contains(err.Error(), "expected paths") {
		t.Fatalf("bad expected paths: %v", err)
	}
	if n := len(f.h.Requested()); n != 0 {
		t.Fatalf("a refused start asked for %d tasks", n)
	}
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "do", Description: "x", ExpectedPaths: []string{" src/** ", "src/**", "*.go"}}); err != nil {
		t.Fatal(err)
	}
	if req := f.h.Requested(); len(req) != 1 || !slices.Equal(req[0][0].ExpectedPaths, []string{"src/**", "*.go"}) {
		t.Errorf("requested %+v", req)
	}
}

// flint workflow run --expect gives every repository of a joint run the same
// expected paths.
func TestCLIRunExpect(t *testing.T) {
	f := newCLIFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	rel, err := filepath.Rel(f.root, web)
	if err != nil {
		t.Fatal(err)
	}
	if _, errs, code := f.flint("", "workflow", "run", "multi", "--task", "Add it", "--repos", rel, "--expect", "src/**, docs"); code != 0 {
		t.Fatalf("workflow run --expect = %d %s", code, errs)
	}
	calls := f.h.JointRequested()
	if len(calls) != 1 || len(calls[0].Reqs) != 2 {
		t.Fatalf("joint calls %+v", calls)
	}
	for _, r := range calls[0].Reqs {
		if !slices.Equal(r.ExpectedPaths, []string{"src/**", "docs"}) {
			t.Errorf("%s: expected paths %q", r.Dir, r.ExpectedPaths)
		}
	}
}
