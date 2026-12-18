package workflows

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/usage"
)

// gateRun is a run of plan, implement, review, tests, docs, approve that
// waits at its gate.
func gateRun() Run {
	steps := []Step{
		{ID: "plan", Title: "Plan", Kind: KindAgent},
		{ID: "implement", Title: "Implement", Kind: KindAgent},
		{ID: "review", Title: "Review", Kind: KindReview},
		{ID: "tests", Title: "Tests", Kind: KindScript},
		{ID: "docs", Title: "Docs", Kind: KindAgent},
		{ID: "approve", Title: "Approve", Kind: KindGate},
		{ID: "after", Title: "After", Kind: KindReview},
	}
	r := NewRun("r1", "feature", steps, "Add a flag", "claude", "/repo", 1)
	r.Task = "t1"
	for i := range 5 {
		r.Records[i].State = StepDone
	}
	r.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", Kept: true}, {Path: "big.bin"}}
	r.Records[1].SentBack = 2
	r.Records[3].Skipped = true
	r.Records[4].NotRun = true
	r.Records[6].SentBack = 1 // after the gate: a later step does not count as having run
	r.Current, r.State = 5, StateWaiting
	return r
}

func TestGateSummaryRecords(t *testing.T) {
	r := gateRun()
	cost := RunCost{Total: totals(1000, 200, 1.5, 0), Partial: true}
	s := gateSummary(r, []GateRepo{{Task: "t1"}}, cost)
	if s.Gate != "approve" || len(s.Repos) != 1 {
		t.Fatalf("summary %+v", s)
	}
	if want := []GateReview{{Index: 2, Step: "review", Title: "Review", Verdict: "pass"}}; !reflect.DeepEqual(s.Reviews, want) {
		t.Errorf("reviews %+v", s.Reviews)
	}
	if want := []GateStep{{Index: 1, Step: "implement", Title: "Implement", Count: 2}}; !reflect.DeepEqual(s.SentBack, want) {
		t.Errorf("sent back %+v", s.SentBack)
	}
	if len(s.Continued) != 1 || s.Continued[0].Step != "tests" || len(s.NotRun) != 1 || s.NotRun[0].Step != "docs" {
		t.Errorf("continued %+v, not run %+v", s.Continued, s.NotRun)
	}
	if want := []GateStep{{Index: 0, Step: "plan", Title: "Plan", Count: 1, Missed: 1}}; !reflect.DeepEqual(s.Artifacts, want) {
		t.Errorf("artifacts %+v", s.Artifacts)
	}
	if s.Cost.Total.CostUSD != 1.5 || !s.Cost.Partial {
		t.Errorf("cost %+v", s.Cost)
	}

	// A review the user continued past failed.
	r.Records[2].Skipped = true
	s = gateSummary(r, nil, RunCost{})
	if s.Reviews[0].Verdict != "fail" || len(s.Continued) != 2 {
		t.Errorf("continued review: %+v, %+v", s.Reviews, s.Continued)
	}
}

func TestGateRepoBounds(t *testing.T) {
	var outside []string
	var overlaps []feature.FileOverlap
	for i := range 7 {
		outside = append(outside, fmt.Sprintf("dir/f%d.go", i))
		overlaps = append(overlaps, feature.FileOverlap{Task: fmt.Sprint("o", i), Title: strings.Repeat("x", 500), Files: []string{"a", "b"}, More: 3})
	}
	g := gateRepo("web", "t1", feature.ChangedFiles{Files: 12, Added: 340, Deleted: 25, Reviewed: 4, Scoped: true, Outside: outside, Overlaps: overlaps}, nil)
	if g.Files != 12 || g.Added != 340 || g.Reviewed != 4 || g.OutsideCount != 7 || len(g.Outside) != gateNames || g.OverlapCount != 7 || len(g.Overlaps) != gateNames {
		t.Fatalf("repo %+v", g)
	}
	if g.Overlaps[0].Files != 5 || len([]rune(g.Overlaps[0].Title)) != gateName {
		t.Errorf("overlap %+v", g.Overlaps[0])
	}
	// What could not be read is said, not shown as zero.
	g = gateRepo("", "t1", feature.ChangedFiles{}, errors.New("the worktree is gone"))
	if g.Note != "could not read the changes: the worktree is gone" || g.Outside == nil || g.Overlaps == nil {
		t.Errorf("unreadable %+v", g)
	}
	if text := gateCLIText(GateSummary{Repos: []GateRepo{g}}); !strings.Contains(text, "Changes: could not read the changes: the worktree is gone") || strings.Contains(text, "no files") {
		t.Errorf("unreadable text:\n%s", text)
	}
}

func TestGateCLIText(t *testing.T) {
	r := gateRun()
	repo := GateRepo{
		Repo: "web", Task: "t1", Files: 12, Added: 340, Deleted: 25, Reviewed: 2, Scoped: true, Truncated: true,
		Outside: []string{"a.go", "b.go", "c.go"}, OutsideCount: 5,
		Overlaps: []GateOverlap{{Task: "t2", Title: "Fix login", Files: 3}}, OverlapCount: 1,
	}
	text := gateCLIText(gateSummary(r, []GateRepo{repo}, RunCost{Total: totals(412000, 38000, 3.1, 0)}))
	for _, want := range []string{
		"\nAt this gate:\n",
		"Changes in web: 12 files, +340 −25\n  Reviewed by you in web: 2 of 12 files\n",
		`Outside the requested scope in web: 5 files: "a.go", "b.go", "c.go" and 2 more`,
		"Scope in web: only the first files were checked",
		`Also changed by other tasks in web: 1 task: "Fix login" (3 files)`,
		`"Review": review passed`,
		`Sent back: "Implement" 2 times`,
		`Continued past a failure: "Tests"`,
		`Not run (condition did not hold): "Docs"`,
		`Files kept: "Plan" 1 (1 not kept)`,
		"Cost so far: in 412k, out 38k, $3.10",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in:\n%s", want, text)
		}
	}
	// Lines with nothing to say are left out.
	quiet := gateCLIText(GateSummary{Repos: []GateRepo{{Task: "t1", Files: 1, Added: 2}}})
	if quiet != "\nAt this gate:\n  Changes: 1 file, +2 −0\n  Reviewed by you: 0 of 1 file\n" {
		t.Errorf("quiet summary %q", quiet)
	}
}

// API.GateSummary reads the run's tasks through the host, and only at a gate.
func TestAPIGateSummary(t *testing.T) {
	f := newFixture(t)
	v := f.start("feature")
	if _, err := f.api.GateSummary(v.ID); !errors.Is(err, errNotAtGate) {
		t.Fatalf("before the gate: %v", err)
	}
	f.finishFirst(v.ID, "RESULT: DONE")
	f.finishChat(v.ID, 1, "RESULT: DONE")
	f.finishChat(v.ID, 2, "RESULT: PASS")
	f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
	f.h.SetChangedFiles(v.Task, feature.ChangedFiles{Files: 4, Added: 10, Deleted: 2, Scoped: true, Outside: []string{"x.go"},
		Overlaps: []feature.FileOverlap{{Task: "other", Title: "Other", Files: []string{"x.go"}}}}, nil)
	f.h.SetTaskUsage(v.Task, usage.TaskUsage{Total: totals(10, 5, 0.5, 0)})
	s, err := f.api.GateSummary(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if s.Gate != "approve" || len(s.Repos) != 1 || s.Repos[0].Files != 4 || s.Repos[0].OutsideCount != 1 || s.Repos[0].Overlaps[0].Title != "Other" {
		t.Fatalf("summary %+v", s)
	}
	if len(s.Reviews) != 1 || s.Reviews[0].Verdict != "pass" || s.Cost.Total.CostUSD != 0.5 {
		t.Errorf("reviews %+v cost %+v", s.Reviews, s.Cost)
	}
	// Reading it changes nothing: the run still waits for the user.
	if r, _ := f.e.get(v.ID); r.State != StateWaiting || r.Current != 3 {
		t.Errorf("the run moved: %s at %d", r.State, r.Current)
	}
	f.h.SetChangedFiles(v.Task, feature.ChangedFiles{}, errors.New("the worktree is gone"))
	if s, err := f.api.GateSummary(v.ID); err != nil || !strings.Contains(s.Repos[0].Note, "the worktree is gone") {
		t.Errorf("gone: %+v, %v", s.Repos, err)
	}
}
