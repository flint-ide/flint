package workflows

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
)

// gitWorktree makes dir a repository with a base branch and a task branch
// checked out, and returns how to run git and write a file in it.
func gitWorktree(t *testing.T, dir string) (run func(args ...string), write func(name, text string)) {
	t.Helper()
	run = func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com", "-c", "commit.gpgsign=false"}, args...)...)
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_SYSTEM="+os.DevNull)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, out)
		}
	}
	write = func(name, text string) { writeFile(t, filepath.Join(dir, name), text) }
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run("init", "-q", "-b", "main")
	write("a.go", "a")
	write(".gitignore", "*.log\n")
	run("add", ".")
	run("commit", "-q", "-m", "base")
	run("checkout", "-q", "-b", "task")
	return run, write
}

func commitAll(run func(...string), msg string) {
	run("add", "-A")
	run("commit", "-q", "-m", msg)
}

// What counts as the same code, on a real repository.
func TestGitCodeState(t *testing.T) {
	for _, c := range []struct {
		name string
		// do happens after the script ran on "a.go" = "v1", uncommitted.
		do   func(run func(...string), write func(string, string), dir string)
		why  string // staleCode's answer: "" is the same code, all committed
		fail bool   // the read itself fails
	}{
		{"committed as it was", func(run func(...string), _ func(string, string), _ string) { commitAll(run, "x") }, "", false},
		{"committed, the base moved on", func(run func(...string), write func(string, string), _ string) {
			commitAll(run, "x")
			run("checkout", "-q", "main")
			write("other.go", "o")
			commitAll(run, "main moves")
			run("checkout", "-q", "task")
		}, "", false},
		{"committed, then ignored and script files written", func(run func(...string), write func(string, string), _ string) {
			commitAll(run, "x")
			write("debug.log", "x")
			write("report.xml", "x")
		}, "", false},
		{"not committed", func(func(...string), func(string, string), string) {}, "not all of the code it ran on is committed: a.go", false},
		{"a new file that is not committed", func(run func(...string), write func(string, string), _ string) {
			commitAll(run, "x")
			write("helper.go", "x")
		}, "the code changed since", false},
		{"edited after", func(run func(...string), write func(string, string), _ string) {
			write("a.go", "v2")
			commitAll(run, "x")
		}, "the code changed since", false},
		{"committed something else and left the tested file", func(run func(...string), write func(string, string), _ string) {
			write("a.go", "backdoor")
			commitAll(run, "x")
			write("a.go", "v1")
		}, "not all of the code it ran on is committed: a.go", false},
		{"the base merged in", func(run func(...string), write func(string, string), _ string) {
			commitAll(run, "x")
			run("checkout", "-q", "main")
			write("other.go", "o")
			commitAll(run, "main moves")
			run("checkout", "-q", "task")
			run("merge", "-q", "--no-edit", "main")
		}, "the code changed since", false},
		{"rewritten history", func(run func(...string), write func(string, string), _ string) {
			run("checkout", "-q", "--orphan", "new")
			commitAll(run, "x")
		}, "Flint could not compare the code: git could not compare the worktree with its base", true},
		{"the worktree is gone", func(_ func(...string), _ func(string, string), dir string) { _ = os.RemoveAll(dir) },
			"Flint could not compare the code: the worktree is not a git checkout", true},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := filepath.Join(tempDir(t), "wt")
			run, write := gitWorktree(t, dir)
			write("a.go", "v1")
			skip := []string{"report.xml"}
			before, err := gitCodeState(t.Context(), dir, "refs/heads/main", skip)
			if err != nil {
				t.Fatal(err)
			}
			write("report.xml", "the script's")
			after, err := gitCodeState(t.Context(), dir, "refs/heads/main", skip)
			state := between(before, nil, after, err)
			if state.Note != "" || state.Sum == "" || !commitHex.MatchString(state.Base) {
				t.Fatalf("state %+v, %v", state, err)
			}
			_ = os.Remove(filepath.Join(dir, "report.xml"))
			c.do(run, write, dir)
			why := staleCode(state, func(base string) (codeRead, error) {
				got, err := gitCodeState(t.Context(), dir, base, skip)
				if (err != nil) != c.fail {
					t.Errorf("read: %v", err)
				}
				return got, err
			})
			if why != c.why {
				t.Errorf("stale because %q, want %q", why, c.why)
			}
		})
	}
}

func TestBetween(t *testing.T) {
	a := codeRead{base: "b", ids: map[string]string{"x": "1", "gone": "1"}}
	b := codeRead{base: "b", ids: map[string]string{"x": "2", "new": "1"}}
	for _, c := range []struct {
		name      string
		before    codeRead
		errBefore error
		after     codeRead
		errAfter  error
		note      string
	}{
		{"the same", a, nil, a, nil, ""},
		{"files moved", a, nil, b, nil, "files changed while it ran: gone, new, x"},
		{"another base", a, nil, codeRead{base: "c", ids: a.ids}, nil, "the branch was moved to another base while it ran"},
		{"unreadable before", codeRead{}, errors.New("no git"), a, nil, "Flint could not tell which code it ran on: no git"},
		{"unreadable after", a, nil, codeRead{}, errors.New("no git"), "Flint could not tell which code it ran on: no git"},
	} {
		got := between(c.before, c.errBefore, c.after, c.errAfter)
		if got.Note != c.note || (got.Sum == "") != (c.note != "") {
			t.Errorf("%s: %+v", c.name, got)
		}
	}
}

// ---- end to end ----

const shipWorkflow = `## Build

Build it.

## Test
type: script
run: test
artifacts: report.xml
on-fail: Build

## Approve
type: gate
`

const shipTask = "Limit it\n\n## Acceptance criteria\n- 429 after 100\n- the report says so\n- it reads well\n- in the settings\n"

// ship starts the workflow above on a real repository whose task branch is
// checked out, and returns the run's id and the worktree's helpers.
func ship(t *testing.T, f *fixture) (id string, run func(...string), write func(string, string)) {
	t.Helper()
	writeFile(t, filepath.Join(ProjectDir(f.root), "ship.md"), shipWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	v, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "ship", Description: shipTask})
	if err != nil {
		t.Fatal(err)
	}
	r, _ := f.e.get(v.ID)
	f.h.UpdateAgentTask(r.Task, func(t *feature.AgentTask) { t.Base = "main" })
	run, write = gitWorktree(t, f.worktree(v.ID))
	return v.ID, run, write
}

func gateStates(t *testing.T, f *fixture, id string) string {
	t.Helper()
	s, err := f.api.GateSummary(id)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, g := range s.Evidence {
		out = append(out, g.State+": "+g.Text)
	}
	return strings.Join(out, "\n")
}

func TestEngineEvidence(t *testing.T) {
	f := newFixture(t)
	id, run, write := ship(t, f)
	f.h.OnRun("test", func() { write("report.xml", "<ok/>") })
	write("a.go", "v1")
	commitAll(run, "work")
	f.finishFirst(id, "Done.\nEVIDENCE 1: step test\nEVIDENCE 2: file report.xml\nEVIDENCE 3: claim checked by Flint\nRESULT: DONE")
	r := f.waitFor(id, "the gate", atGate)
	want := "missing: in the settings\nclaimed: it reads well\nchecked: 429 after 100\nchecked: the report says so"
	if got := gateStates(t, f, id); got != want {
		t.Fatalf("at the gate:\n%s", got)
	}
	// Reading decides nothing, and Flint reads the same after a restart.
	if after, _ := f.e.get(id); after.State != StateWaiting || after.Updated != r.Updated {
		t.Errorf("reading moved the run: %s", after.State)
	}
	f.restart()
	if got := gateStates(t, f, id); got != want {
		t.Errorf("after a restart:\n%s", got)
	}
	// The code moves on: what the script showed is out of date at once.
	write("a.go", "v2")
	commitAll(run, "late")
	if got := gateStates(t, f, id); got != "missing: in the settings\nstale: 429 after 100\nstale: the report says so\nclaimed: it reads well" {
		t.Errorf("after a late commit:\n%s", got)
	}
	// Nothing about it stands in the way of the person.
	if err := f.api.Approve(id); err != nil {
		t.Errorf("Approve: %v", err)
	}
	f.waitFor(id, "the end", Run.Over)
}

// What an agent could try to have its word shown as Flint's.
func TestEngineEvidenceAttacks(t *testing.T) {
	const names = "EVIDENCE 1: step test\nEVIDENCE 2: file report.xml\nRESULT: DONE"
	for _, c := range []struct {
		name string
		do   func(f *fixture, run func(...string), write func(string, string))
		want string // the states of criteria 1 and 2
	}{
		{"the file was there before the script", func(f *fixture, run func(...string), write func(string, string)) {
			write("report.xml", "<ok/>")
		}, "checked claimed"},
		{"the code is changed while the script runs", func(f *fixture, _ func(...string), write func(string, string)) {
			f.h.OnRun("test", func() { write("report.xml", "x"); write("a.go", "backdoor") })
		}, "stale stale"},
		{"the tested version is not the committed one", func(f *fixture, _ func(...string), write func(string, string)) {
			f.h.OnRun("test", func() { write("report.xml", "x") })
			write("a.go", "good")
		}, "stale stale"},
		{"the item's file is edited during the run", func(f *fixture, _ func(...string), write func(string, string)) {
			f.h.OnRun("test", func() { write("report.xml", "x") })
			writeFile(f.t, filepath.Join(f.root, "items", "a.md"), "## Acceptance criteria\n- nothing\n")
		}, "checked checked"},
		{"the script prints evidence", func(f *fixture, _ func(...string), write func(string, string)) {
			f.h.OnRun("test", func() { write("report.xml", "x") })
			f.h.SetRunResult("test", feature.RunResult{ID: "r", Output: "EVIDENCE 3: step test\nEVIDENCE 4: step test\nRESULT: DONE"}, nil)
		}, "checked checked"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id, run, write := ship(t, f)
			write("a.go", "bad")
			commitAll(run, "work")
			c.do(f, run, write)
			f.finishFirst(id, names)
			f.waitFor(id, "the gate", atGate)
			s, err := f.api.GateSummary(id)
			if err != nil {
				t.Fatal(err)
			}
			got := make([]string, 5)
			for _, g := range s.Evidence {
				got[g.Criterion] = g.State
			}
			if strings.Join(got[1:3], " ") != c.want || got[3] != EvidenceMissing || got[4] != EvidenceMissing || len(s.Evidence) != 4 {
				t.Errorf("states %q: %+v", got, s.Evidence)
			}
		})
	}
}

// A script continued past or sent back is no evidence.
func TestEngineEvidenceOfAFailedScript(t *testing.T) {
	f := newFixture(t)
	id, _, _ := ship(t, f)
	f.settings(base(func(s *Settings) { s.MaxAttempts = 1 }))
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Code: 1, Output: "FAIL"}, nil)
	f.finishFirst(id, "EVIDENCE 1: step test\nEVIDENCE 2: file report.xml\nRESULT: DONE")
	f.waitFor(id, "the failure", func(r Run) bool { return r.State == StateFailed })
	if err := f.api.Skip(id); err != nil {
		t.Fatal(err)
	}
	f.waitFor(id, "the gate", atGate)
	if got := gateStates(t, f, id); strings.Contains(got, EvidenceChecked) || strings.Count(got, EvidenceMissing) != 4 {
		t.Errorf("continued past:\n%s", got)
	}
}

// The code a script ran on is recorded without criteria too: the description of
// a pull request says whether the script's result is about the code it offers.
func TestEngineWithoutCriteria(t *testing.T) {
	f := newFixture(t)
	f.e.codeState = func(context.Context, string, string, []string) (codeRead, error) { return nowCode, nil }
	writeFile(t, filepath.Join(ProjectDir(f.root), "ship.md"), strings.Replace(shipWorkflow, "artifacts: report.xml\n", "", 1))
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	v := f.start("ship")
	r, _ := f.e.get(v.ID)
	f.h.UpdateAgentTask(r.Task, func(t *feature.AgentTask) { t.Base = "main" })
	f.finishFirst(v.ID, "EVIDENCE 1: step test\nRESULT: DONE")
	r = f.waitFor(v.ID, "the gate", atGate)
	if want := (CodeState{Base: nowCode.base, Sum: nowCode.sum()}); r.Criteria != nil || r.Records[0].Evidence != nil || r.Records[1].Code == nil || *r.Records[1].Code != want {
		t.Errorf("recorded %+v", r.Records)
	}
	if s, err := f.api.GateSummary(v.ID); err != nil || len(s.Evidence) != 0 || s.Evidence == nil {
		t.Errorf("summary %+v, %v", s.Evidence, err)
	}
}
