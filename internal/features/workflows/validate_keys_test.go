package workflows

import (
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/agenttask"
	"flint/internal/feature"
)

func TestValidRunKeys(t *testing.T) {
	steps := groupSteps()
	steps[0].Artifacts = []string{"PLAN.md"}
	steps = append(steps[:5], Step{ID: "docs", Title: "Docs", Kind: KindReview, If: &Condition{Changed: []string{"docs/**"}}}, steps[5])
	good := NewRun("0123456789abcdef", "w", steps, "Do it", "claude", "/repo", 1)
	good.Task = agenttask.NewID()
	good = good.Started(2)
	good.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", Size: 3, SHA256: strings.Repeat("a", 64), Kept: true}}
	good = good.Passed("RESULT: DONE", 3).Started(4).Passed("RESULT: DONE", 5).Started(6)
	if err := validRun(good); err != nil {
		t.Fatalf("a run this engine makes: %v", err)
	}
	for name, mutate := range map[string]func(r *Run){
		"current inside a group": func(r *Run) { r.Current = 3 },
		"gate in a group":        func(r *Run) { r.Steps[6].Parallel = "checks" },
		"agent in a group":       func(r *Run) { r.Steps[1].Parallel = "checks" },
		"lone member":            func(r *Run) { r.Steps[2].Parallel = "solo" },
		"bad group name":         func(r *Run) { r.Steps[2].Parallel = "A B" },
		"record exec":            func(r *Run) { r.Records[2].Exec = r.Exec + 1 },
		"artifact path":          func(r *Run) { r.Steps[0].Artifacts = []string{"../x"} },
		"artifact hash":          func(r *Run) { r.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", SHA256: "x"}} },
		"artifact not declared":  func(r *Run) { r.Records[0].Artifacts[0].Path = "other.md" },
		"artifacts over 32 MiB":  func(r *Run) { r.Records[0].Artifacts[0].Size = maxRunArtifacts + 1 },
		"artifacts on a review":  func(r *Run) { r.Steps[4].Artifacts = []string{"a.md"} },
		"if on a gate":           func(r *Run) { r.Steps[6].If = &Condition{Step: "plan", Outcome: OutcomePassed} },
		"if on the first step":   func(r *Run) { r.Steps[0].If = &Condition{Changed: []string{"a"}} },
		"if naming a later step": func(r *Run) { r.Steps[5].If = &Condition{Step: "approve", Outcome: OutcomePassed} },
		"if with a bad outcome":  func(r *Run) { r.Steps[5].If = &Condition{Step: "plan", Outcome: "failed"} },
		"if with a bad pattern":  func(r *Run) { r.Steps[5].If = &Condition{Changed: []string{"[a]"}} },
		"if with nothing":        func(r *Run) { r.Steps[5].If = &Condition{} },
		"record limit":           func(r *Run) { r.Records[2].Limit = "forever" },
		"record reason too long": func(r *Run) { r.Records[2].Reason = strings.Repeat("r", MaxNote+1) },
	} {
		r := good
		r.Steps = slices.Clone(good.Steps)
		r.Records = slices.Clone(good.Records)
		r.Records[0].Artifacts = slices.Clone(good.Records[0].Artifacts)
		mutate(&r)
		if validRun(r) == nil {
			t.Errorf("%s: an invalid run validated", name)
		}
	}
}

// A stored run whose group was running when Flint quit comes back failed,
// each running member failed, and Retry starts them again.
func TestRestartWithARunningGroup(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "checks.md"), groupWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t"}, nil)
	f.h.SetRunResult("lint", feature.RunResult{ID: "run-l"}, nil)
	v := f.start("checks")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.memberChat(v.ID, 3)
	f.waitFor(v.ID, "the scripts", func(r Run) bool { return r.Records[2].State == StepDone })
	f.restart()
	r, _ := f.e.get(v.ID)
	if r.State != StateFailed || r.Records[3].State != StepFailed || r.Records[1].State != StepDone {
		t.Fatalf("after restart: %s %v", r.State, states(r))
	}
	if err := f.api.Retry(v.ID); err != nil {
		t.Fatal(err)
	}
	r = f.waitFor(v.ID, "the review again", func(r Run) bool { return r.Records[3].State == StepRunning && r.Records[3].Chat != "" })
	if r.Records[1].Attempts != 1 || r.Records[3].Attempts != 2 {
		t.Errorf("attempts %d %d", r.Records[1].Attempts, r.Records[3].Attempts)
	}
}

// A schedule's fingerprint counts the new keys only when they are set.
func TestFingerprintCountsTheNewKeysOnlyWhenSet(t *testing.T) {
	f, sc := trustFixture(t)
	before, err := f.api.fingerprint(sc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ProjectDir(f.root), "check.md"), strings.Replace(scriptWorkflow, "on-fail: Plan\n", "on-fail: Plan\nartifacts: report.xml\n", 1))
	after, err := f.api.fingerprint(sc)
	if err != nil {
		t.Fatal(err)
	}
	if before == after {
		t.Error("an artifact did not change the fingerprint")
	}
}
