//go:build darwin || linux

package workflows

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
)

// flint workflow run --repos starts one run across several repositories; run
// show lists them; run pr creates the pull requests.
func TestCLIRunAcrossRepositories(t *testing.T) {
	f := newCLIFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	rel, err := filepath.Rel(f.root, web) // resolved against the client's directory (the fixture's folder)
	if err != nil {
		t.Fatal(err)
	}

	out, errs, code := f.flint("", "workflow", "run", "multi", "--task", "Add it", "--repos", rel, "--json")
	if code != 0 {
		t.Fatalf("workflow run --repos = %d %s", code, errs)
	}
	var v RunView
	if err := json.Unmarshal([]byte(out), &v); err != nil || len(v.Repos) != 2 || v.Repos[0].Name != "api" || v.Repos[1].Name != "web" {
		t.Fatalf("workflow run --repos --json: %v\n%s", err, out)
	}
	calls := f.h.JointRequested()
	if len(calls) != 1 || len(calls[0].Reqs) != 2 || calls[0].Reqs[0].Dir != f.root || calls[0].Reqs[1].Dir != web {
		t.Fatalf("joint calls %+v", calls)
	}

	// A comma-separated list, absolute folders too; a bad folder starts nothing.
	if _, errs, code := f.flint("", "workflow", "run", "multi", "--task", "x", "--repos", filepath.Join(t.TempDir(), "nope")); code != 1 || !strings.Contains(errs, "is not in an open workspace folder") {
		t.Errorf("a folder outside the workspace = %d %q", code, errs)
	}
	if n := len(f.h.JointRequested()); n != 1 {
		t.Errorf("%d joint calls", n)
	}

	text, _, code := f.flint("", "run", "show", v.ID)
	if code != 0 || !strings.Contains(text, "Repositories:\n") || !strings.Contains(text, "api ") || !strings.Contains(text, "web ") || !strings.Contains(text, "task working") {
		t.Fatalf("run show = %d\n%s", code, text)
	}
	out, _, code = f.flint("", "run", "show", v.ID, "--json")
	var shown struct {
		Repos []RepoView `json:"repos"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &shown) != nil || len(shown.Repos) != 2 {
		t.Fatalf("run show --json = %d\n%s", code, out)
	}

	// A run in one repository shows no such block.
	single := f.runJSON("workflow", "run", "feature", "--task", "x")
	if out, _, _ := f.flint("", "run", "show", single.ID); strings.Contains(out, "Repositories:") || len(single.Repos) != 0 {
		t.Errorf("a run in one repository:\n%s", out)
	}

	// run pr: an acting command, refused to an agent's process and to a run in one repository.
	f.agent.Store(true)
	if _, errs, code := f.flint("", "run", "pr", v.ID); code != 1 || !strings.Contains(errs, "run by an agent") {
		t.Errorf("run pr by an agent = %d %q", code, errs)
	}
	f.agent.Store(false)
	if _, errs, code := f.flint("", "run", "pr", single.ID); code != 1 || !strings.Contains(errs, "one repository") {
		t.Errorf("run pr of a single run = %d %q", code, errs)
	}
	if _, errs, code := f.flint("", "run", "pr", single.ID, "--preview"); code != 1 || !strings.Contains(errs, "one repository") {
		t.Errorf("run pr --preview of a single run = %d %q", code, errs)
	}
	stored, _ := f.e.get(v.ID)
	if out, _, code := f.flint("", "run", "pr", v.ID, "--preview"); code != 0 || !strings.Contains(out, "==> web <==\n"+stored.Title+"\n\ndescription of "+stored.Repos[1].Task+"\n") {
		t.Errorf("run pr --preview = %d\n%s", code, out)
	}
	f.e.change(v.ID, func(r Run) (Run, error) { return r.Stop("test", f.clock.Load()) })
	r, _ := f.e.get(v.ID)
	f.h.SetPullRequests([]feature.PullRequestResult{{Task: r.Repos[0].Task, URL: "https://github.com/acme/api/pull/3"}, {Task: r.Repos[1].Task, Error: "push rejected"}}, nil)
	out, _, code = f.flint("", "run", "pr", v.ID)
	if code != 0 || !strings.Contains(out, "api: https://github.com/acme/api/pull/3") || !strings.Contains(out, "web: failed: push rejected") {
		t.Errorf("run pr = %d\n%s", code, out)
	}
}
