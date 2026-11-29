//go:build darwin || linux

package workflows

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
)

// Refusals and compatibility of a run across several repositories.

// A second folder that is a link out of its workspace folder is refused, as
// the first folder is, and nothing is made.
func TestSymlinkedSecondFolderLeadingOutIsRefused(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	outside := filepath.Join(tempDir(t), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	f.h.SetRepository(outside, "git@github.com:acme/outside.git")
	f.h.SetTrusted(outside)
	link := filepath.Join(web, "sneaky")
	if err := os.Symlink(outside, link); err != nil {
		t.Skip("no symbolic links:", err)
	}
	for _, repos := range [][]string{{link}, {web, link}} {
		_, err := f.api.Start(StartRequest{Dir: f.root, Repos: repos, Workflow: "multi", Description: "x"})
		if err == nil || !strings.Contains(err.Error(), "leads out of its workspace folder") {
			t.Errorf("repos %v: err = %v", repos, err)
		}
	}
	if len(f.h.JointRequested()) != 0 || len(f.h.AllAgentTasks()) != 0 || len(f.e.list()) != 0 {
		t.Errorf("something was made: %d joint calls, %d runs", len(f.h.JointRequested()), len(f.e.list()))
	}
}

// The unsandboxed-script consent is asked per checkout: a run across two
// repositories lists both, asks once, and an agent's start is refused until
// every one is allowed.
func TestUnsandboxedConsentAcrossRepositories(t *testing.T) {
	f := consentFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	for _, co := range []string{f.root, web} {
		f.h.SetRunLaunch(co, "test", feature.RunLaunch{Name: "test", Cwd: ".", Commands: []feature.RunCommand{{Line: "make test", Program: "make", Args: []string{"test"}}}})
	}
	req := runRequest{dir: f.root, repos: []string{web}, workflow: "multi", description: "x"}
	check := func(req runRequest) checkedRun {
		t.Helper()
		c, err := f.api.checkRun(req)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}

	c := check(req)
	if got := c.scriptCheckouts(); !slices.Equal(got, []string{f.root, web}) {
		t.Fatalf("scriptCheckouts = %v", got)
	}
	if got := f.api.unaccepted(c); !slices.Equal(got, []string{f.root, web}) {
		t.Fatalf("unaccepted = %v", got)
	}
	f.api.rememberUnsandboxed(f.root)
	if got := f.api.unaccepted(c); !slices.Equal(got, []string{web}) {
		t.Fatalf("unaccepted after api = %v", got)
	}
	if err := f.api.ForgetUnsandboxed(f.root); err != nil {
		t.Fatal(err)
	}

	// An agent's start is refused while any checkout is not allowed, and names it; it never asks.
	f.h.Choice = unsandboxedButton
	agent := req
	agent.origin, agent.consent = OriginAgent, consentAgent
	err := f.api.scriptConsent(check(agent))
	if err == nil || !strings.Contains(err.Error(), f.root) || !strings.Contains(err.Error(), web) {
		t.Fatalf("agent start with nothing allowed: %v", err)
	}
	f.api.rememberUnsandboxed(f.root)
	err = f.api.scriptConsent(check(agent))
	if err == nil || strings.Contains(err.Error(), "in "+f.root) || !strings.Contains(err.Error(), web) {
		t.Fatalf("agent start with api allowed: %v", err)
	}
	if len(f.h.Asked()) != 0 || len(f.h.Requested()) != 0 || len(f.h.JointRequested()) != 0 {
		t.Fatalf("an agent's start asked %q or made tasks", f.h.Asked())
	}
	if err := f.api.ForgetUnsandboxed(f.root); err != nil {
		t.Fatal(err)
	}

	// The user's start asks once, for both checkouts; yes remembers both.
	if _, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: "multi", Description: "x"}); err != nil {
		t.Fatal(err)
	}
	asked := f.h.Asked()
	if len(asked) != 1 || !strings.Contains(asked[0], f.root) || !strings.Contains(asked[0], web) {
		t.Fatalf("asked %q", asked)
	}
	if !f.api.unsandboxedOK(f.root) || !f.api.unsandboxedOK(web) {
		t.Error("yes was not remembered for both checkouts")
	}
	// Now an agent may start it.
	if err := f.api.scriptConsent(check(agent)); err != nil {
		t.Errorf("agent start after the user's yes: %v", err)
	}
}

// A run stored before repositories existed (no repos in its entry) loads
// and goes on as a run in one repository.
func TestRestartOfARunStoredBeforeRepositories(t *testing.T) {
	f := newFixture(t)
	id, chat := f.atStep(1)
	f.e.close()
	f.e.wg.Wait()
	var entries []map[string]json.RawMessage
	if err := json.Unmarshal(f.h.State(stateRuns), &entries); err != nil || len(entries) != 1 {
		t.Fatalf("stored runs: %v", err)
	}
	if _, ok := entries[0]["repos"]; ok {
		t.Fatal("a run in one repository stores a repos field")
	}
	raw, _ := json.Marshal(entries)
	if err := f.h.SaveState(stateRuns, json.RawMessage(raw)); err != nil {
		t.Fatal(err)
	}
	f.restart()
	r := f.waitLog(id, continuedText)
	calls := f.h.ContinuedChats()
	if len(calls) != 1 || calls[0].Chat != chat || calls[0].Task != r.Task || calls[0].Alone {
		t.Errorf("continued %+v", calls)
	}
	if len(r.Repos) != 0 || r.State != StateRunning || r.Records[1].State != StepRunning {
		t.Errorf("run %+v", r)
	}
}

// A project item that works in several repositories at once takes the same
// checks for each folder as Run Workflow…, and a refusal makes nothing.
func TestJointItemFoldersAreChecked(t *testing.T) {
	cases := []struct {
		name  string
		setup func(t *testing.T, f *fixture, web string) []string // the folders, the first the lead
		want  string
	}{
		{"outside the workspace", func(t *testing.T, f *fixture, web string) []string {
			return []string{f.root, filepath.Join(tempDir(t), "elsewhere")}
		}, "is not in an open workspace folder"},
		{"untrusted", func(t *testing.T, f *fixture, web string) []string {
			f.h.SetUntrusted(web)
			return []string{f.root, web}
		}, "Restricted Mode"},
		{"the lead untrusted", func(t *testing.T, f *fixture, web string) []string {
			f.h.SetUntrusted(f.root)
			return []string{f.root, web}
		}, "Restricted Mode"},
		{"a link out of the workspace", func(t *testing.T, f *fixture, web string) []string {
			outside := filepath.Join(tempDir(t), "outside")
			if err := os.MkdirAll(outside, 0o755); err != nil {
				t.Fatal(err)
			}
			link := filepath.Join(web, "link")
			if err := os.Symlink(outside, link); err != nil {
				t.Skip("no symbolic links:", err)
			}
			return []string{f.root, link}
		}, "leads out of its workspace folder"},
		{"the same repository twice", func(t *testing.T, f *fixture, web string) []string {
			return []string{f.root, f.root}
		}, "is the same repository as another folder"},
		{"too many", func(t *testing.T, f *fixture, web string) []string {
			dirs := []string{f.root}
			for range MaxRepos {
				dirs = append(dirs, web)
			}
			return dirs
		}, "at most"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			web := f.twoRepos()
			writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
			f.h.SetJointTaskWorkflow(f.api.jointTaskWorkflow)
			var reqs []feature.NewAgentTask
			for _, d := range c.setup(t, f, web) {
				r := f.itemRequest("multi")
				r.Dir = d
				reqs = append(reqs, r)
			}
			if _, err := f.h.CreateJointAgentTasks(t.Context(), reqs, "claude"); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("CreateJointAgentTasks = %v, want %q", err, c.want)
			}
			if err := f.h.CheckJointTaskWorkflow(t.Context(), reqs); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("CheckJointTaskWorkflow = %v, want %q", err, c.want)
			}
			if len(f.e.list()) != 0 || len(f.h.AllAgentTasks()) != 0 || len(f.h.JointRequested()) != 0 {
				t.Errorf("something was made: %d runs, %d tasks", len(f.e.list()), len(f.h.AllAgentTasks()))
			}
		})
	}
}

// Hostile --repos values are refused before anything starts.
func TestCLIRefusesHostileRepos(t *testing.T) {
	f := newCLIFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	many := make([]string, MaxRepos) // with the folder itself, one more than the most
	for i := range many {
		many[i] = web
	}
	cases := []struct {
		name string
		args []string
		want string
	}{
		// A value is a folder, never an option: it is looked up under the working directory.
		{"a leading dash", []string{"--repos", "-rf"}, "no such file"},
		{"a leading dash after a folder", []string{"--repos=" + web + ",--git-dir=/etc"}, "no such file"},
		{"a dash with an equals sign", []string{"--repos=-x"}, "no such file"},
		{"more than the most", []string{"--repos", strings.Join(many, ",")}, "at most 10 repositories"},
		{"far too long", []string{"--repos", strings.Repeat("a", maxArg*MaxRepos+1)}, "is longer than"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			args := append([]string{"workflow", "run", "multi", "--task", "x"}, c.args...)
			_, errs, code := f.flint("", args...)
			if code == 0 || !strings.Contains(errs, c.want) {
				t.Errorf("= %d %q, want %q", code, errs, c.want)
			}
			if len(f.h.JointRequested()) != 0 || len(f.h.AllAgentTasks()) != 0 || len(f.api.Runs()) != 0 {
				t.Errorf("something was made: %+v", f.h.JointRequested())
			}
		})
	}
}
