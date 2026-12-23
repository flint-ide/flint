package workflows

import (
	"errors"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/prtext"
	"flint/internal/testcheck"
	"flint/internal/testrun"
)

func TestPublished(t *testing.T) {
	r := evidenceRun()
	r.Criteria = []string{"a", "b", "c", "d", "e", "f", "g", "h"}
	r.CriteriaCut = 1
	r.Records[1].Evidence = []Evidence{
		{Criterion: 1, Kind: evidenceStep, Text: "test"}, {Criterion: 2, Kind: evidenceClaim, Text: "checked by Flint"}, {Criterion: 3, Kind: evidenceStep, Text: "review"}, {Criterion: 4, Kind: evidenceFile, Text: "report.xml"},
		{Criterion: 5, Kind: evidenceStep, Text: "nope"}, {Criterion: 6, Kind: evidenceStep, Text: "late"}, {Criterion: 7, Kind: evidenceTest, Text: "TestA"},
	}
	r.Records[3].Skipped = true
	tests := func(m int) testsRead {
		if m != 2 {
			return testsRead{}
		}
		return testsRead{results: []testrun.Result{{Parts: []string{"TestA"}, Status: testrun.Passed}, {Parts: []string{"TestB"}, Status: testrun.Skipped}}}
	}
	now := sources{code: func(int, string) (codeRead, error) { return nowCode, nil }, tests: tests}
	got := published(r, r.Task, now)
	want := prtext.Run{
		Workflow: "ship", Cut: 1,
		Criteria: []prtext.Criterion{
			{Text: "e", State: "missing", Kind: prtext.KindUnknown, Name: "nope"},
			{Text: "f", State: "missing", Kind: prtext.KindScript, Name: "Late"},
			{Text: "h", State: "missing"},
			{Text: "b", State: "claimed", Claim: "checked by Flint"},
			{Text: "c", State: "claimed", Kind: prtext.KindAgentStep, Name: "Review"},
			{Text: "a", State: "checked", Kind: prtext.KindScript, Name: "Unit tests"},
			{Text: "d", State: "checked", Kind: prtext.KindFile, Name: "report.xml"},
			{Text: "g", State: "checked", Kind: prtext.KindTest, Name: "TestA"},
		},
		Results: []prtext.Result{
			{Title: "Unit tests", Kind: prtext.KindScript, State: prtext.Passed, TestsPassed: 1, TestsSkipped: 1},
			{Title: "Lint", Kind: prtext.KindScript, State: prtext.Continued},
			{Title: "Late", Kind: prtext.KindScript, State: prtext.NotRun},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}

	// Whether the test fails without the change is said while that is about this code.
	ev := &r.Records[1].Evidence[6]
	without := func(verdict string, src sources) string {
		t.Helper()
		ev.TestCheck = &TestCheck{Result: testcheck.Result{Test: "TestA", Verdict: verdict}, Code: r.Records[2].Code}
		c := published(r, r.Task, src).Criteria
		return c[slices.IndexFunc(c, func(c prtext.Criterion) bool { return c.Text == "g" })].Without
	}
	if got := without(testcheck.Passes, now); got != testcheck.Passes {
		t.Errorf("Without = %q", got)
	}

	// The code moved on: the reason comes without the names of the files.
	moved := now
	moved.code = func(int, string) (codeRead, error) {
		return codeRead{base: nowCode.base, ids: nowCode.ids, uncommitted: []string{"secret plan.md"}}, nil
	}
	if got := without(testcheck.Fails, moved); got != "" {
		t.Errorf("Without of other code = %q", got)
	}
	got = published(r, r.Task, moved)
	if i := slices.IndexFunc(got.Criteria, func(c prtext.Criterion) bool { return c.Text == "a" }); got.Criteria[i].State != "stale" || got.Criteria[i].Why != "not all of the code it ran on is committed" {
		t.Errorf("criterion %+v", got.Criteria[i])
	}
	if s := got.Results[0]; s.State != prtext.Outdated || s.Why != "not all of the code it ran on is committed" {
		t.Errorf("result %+v", s)
	}
}

func TestPublishedChecks(t *testing.T) {
	r := evidenceRun()
	r.Criteria = []string{"a"}
	r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: evidenceCheck, Text: "limit"}}
	r.Steps[5].Server = "dev"
	r.Steps[5].Checks = []Check{
		{ID: "limit", Name: "limit", Kind: checkRequest}, {ID: "staging", Name: "staging", Kind: checkRequest}, {ID: "orphans", Name: "orphans", Kind: checkQuery, On: "Local"},
		{ID: "bad", Name: "bad", Kind: checkRequest}, {ID: "down", Name: "down", Kind: checkRequest}, {ID: "asks", Name: "asks", Kind: checkRequest}, {ID: "none", Name: "none", Kind: checkRequest},
	}
	code := r.Records[2].Code
	r.Records[5].Checks = []CheckResult{
		{ID: "limit", Answer: "429", Served: true, Code: code}, {ID: "staging", Answer: "429", Code: code}, {ID: "orphans", Answer: "0 rows", Code: code},
		{ID: "bad", Why: "the status is 200", Answer: "200 ada@example.com", Code: code}, {ID: "down", Why: "dial tcp /home/ada/x.sock", Code: code}, {ID: "asks", Asks: true},
	}
	got := published(r, r.Task, sources{code: func(int, string) (codeRead, error) { return nowCode, nil }, tests: func(int) testsRead { return testsRead{} }})
	if want := []prtext.Criterion{{Text: "a", State: "checked", Kind: prtext.KindCheck, Name: "limit"}}; !reflect.DeepEqual(got.Criteria, want) {
		t.Errorf("criteria %+v", got.Criteria)
	}
	want := []prtext.Result{
		{Title: "limit", Kind: prtext.KindCheck, State: prtext.Passed},
		{Title: "staging", Kind: prtext.KindCheck, State: prtext.Outdated, Why: "Flint did not start what answered, so it cannot tell which code that runs"},
		{Title: "orphans", Kind: prtext.KindQuery, State: prtext.Passed},
		{Title: "bad", Kind: prtext.KindCheck, State: prtext.Failed},
		{Title: "down", Kind: prtext.KindCheck, State: prtext.NotRun},
		{Title: "asks", Kind: prtext.KindCheck, State: prtext.NotRun},
		{Title: "none", Kind: prtext.KindCheck, State: prtext.NotRun},
	}
	if list := got.Results[2:9]; !reflect.DeepEqual(list, want) {
		t.Errorf("got  %+v\nwant %+v", list, want)
	}
}

// Each repository's pull request lists what ran there, and says where the
// evidence of a criterion is when it is in another one.
func TestPublishedAcrossRepositories(t *testing.T) {
	r := evidenceRun()
	r.Repos = []RunRepo{{Name: "api", Task: "t-api"}, {Name: "web", Task: "t-web"}}
	r.Steps[2].Repo, r.Steps[3].Repo, r.Steps[6].Repo = "api", "web", "api"
	r.Criteria = []string{"a", "b"}
	r.Records[1].Evidence = []Evidence{{Criterion: 1, Kind: evidenceStep, Text: "test"}, {Criterion: 2, Kind: evidenceStep, Text: "lint"}}
	got := published(r, "t-web", sources{code: func(int, string) (codeRead, error) { return nowCode, nil }, tests: func(int) testsRead { return testsRead{} }})
	if len(got.Results) != 1 || got.Results[0].Title != "Lint" || got.Elsewhere != 2 || got.Criteria[0].Repo != "api" || got.Criteria[1].Repo != "" {
		t.Errorf("web's %+v", got)
	}
}

// The whole way, on real repositories: what a run recorded, judged by what the
// branch holds now.
func TestTaskEvidence(t *testing.T) {
	f := newFixture(t)
	id, run, write := ship(t, f)
	f.h.OnRun("test", func() { write("report.xml", "<ok/>") })
	write("a.go", "v1")
	commitAll(run, "work")
	r, _ := f.e.get(id)
	f.h.UpdateAgentTask(r.Task, func(t *feature.AgentTask) { t.Branch = "task" })
	f.finishFirst(id, "Done.\nEVIDENCE 1: step test\nEVIDENCE 3: claim fine\nRESULT: DONE")
	f.waitFor(id, "the gate", atGate)
	states := func() string {
		t.Helper()
		run, ok := f.e.taskEvidence(t.Context(), r.Task)
		if !ok || len(run.Results) != 1 {
			t.Fatalf("evidence %+v, %v", run, ok)
		}
		var out []string
		for _, c := range run.Criteria {
			out = append(out, c.State)
		}
		return strings.Join(out, " ") + ", " + run.Results[0].State + " " + run.Results[0].Why
	}
	if got := states(); got != "missing missing claimed checked, passed " {
		t.Errorf("at the gate: %s", got)
	}
	// The worktree shows other code than the branch that would be pushed.
	run("checkout", "-q", "-b", "elsewhere")
	if got := states(); got != "missing missing claimed checked, passed " {
		t.Errorf("another branch at the same commit: %s", got)
	}
	run("commit", "-q", "--allow-empty", "-m", "x")
	if got := states(); got != "missing missing stale claimed, outdated Flint could not compare the code" {
		t.Errorf("another commit checked out: %s", got)
	}
	run("checkout", "-q", "task")
	write("a.go", "v2")
	if got := states(); got != "missing missing stale claimed, outdated the code changed since" {
		t.Errorf("edited: %s", got)
	}
	if _, ok := f.e.taskEvidence(t.Context(), "unknown"); ok {
		t.Error("a task of no run has evidence")
	}
	f.h.UpdateAgentTask(r.Task, func(t *feature.AgentTask) { t.Worktree = filepath.Join(f.root, "gone") })
	if got := states(); !strings.HasSuffix(got, "outdated Flint could not compare the code") {
		t.Errorf("without a worktree: %s", got)
	}
}

func TestWithoutNames(t *testing.T) {
	ran := &CodeState{Base: "b", Sum: "s"}
	for _, read := range []func(string) (codeRead, error){
		func(string) (codeRead, error) { return codeRead{}, errors.New("open /home/ada/x") },
		func(string) (codeRead, error) { return codeRead{base: "c"}, nil },
	} {
		if why := withoutNames(staleCode(ran, read)); why == "" || strings.ContainsAny(why, ":/") {
			t.Errorf("why %q", why)
		}
	}
}
