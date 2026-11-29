package workflows

import (
	"os"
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
	f.waitFor(v.ID, "the scripts", func(r Run) bool { return r.Records[1].State == StepDone && r.Records[2].State == StepDone })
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

// A stored run whose kept copies are over the bound (an engine that let
// them through) is not dropped: Start marks the copies past it not kept,
// in step order, and keeps the run and its other copies.
func TestStartBoundsKeptCopies(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "planned.md"), "## Plan\nartifacts: PLAN.md\n\nPlan it.\n\n## Do\nartifacts: a.bin, b.bin\n\nDo it.\n")
	v := f.start("planned")
	sum := strings.Repeat("a", 64)
	copyDir := filepath.Join(f.h.Dir, artifactsDirName, v.ID)
	writeFile(t, filepath.Join(copyDir, "plan", "0"), "plan")
	f.e.mu.Lock()
	i := f.e.index(v.ID)
	r := f.e.runs[i].clone()
	r.Records[0].Artifacts = []Artifact{{Path: "PLAN.md", Size: 4, SHA256: sum, Kept: true}}
	r.Records[1].Artifacts = []Artifact{
		{Path: "a.bin", Size: maxRunArtifacts - 4, SHA256: sum, Kept: true},
		{Path: "b.bin", Size: 1, SHA256: sum, Kept: true},
	}
	f.e.runs[i] = r
	f.e.version++
	f.e.mu.Unlock()
	if err := validRun(r); err != nil {
		t.Fatalf("a run over the bound is refused: %v", err)
	}
	f.e.persist()
	f.restart()
	got, ok := f.e.get(v.ID)
	if !ok {
		t.Fatal("the run was dropped")
	}
	if a := got.Records[1].Artifacts; !got.Records[0].Artifacts[0].Kept || !a[0].Kept || a[1].Kept {
		t.Errorf("kept %+v %+v", got.Records[0].Artifacts, a)
	}
	if _, err := os.Stat(filepath.Join(copyDir, "plan", "0")); err != nil {
		t.Errorf("the run's copies were swept: %v", err)
	}
}

func TestBoundKept(t *testing.T) {
	sum := strings.Repeat("a", 64)
	r := NewRun("0123456789abcdef", "w", groupSteps(), "Do it", "claude", "/repo", 1)
	r.Records[0].Artifacts = []Artifact{{Path: "x", Size: maxRunArtifacts, SHA256: sum, Kept: true}}
	r.Records[2].Artifacts = []Artifact{{Path: "y", Size: 1, SHA256: sum, Kept: true}, {Path: "z", Size: 1 << 62, SHA256: sum}}
	before := r.Records[2].Artifacts
	got, changed := boundKept(r)
	if !changed || !got.Records[0].Artifacts[0].Kept || got.Records[2].Artifacts[0].Kept {
		t.Errorf("bounded %v %+v", changed, got.Records)
	}
	if !before[0].Kept {
		t.Error("boundKept changed the stored slice in place")
	}
	if _, changed := boundKept(got); changed {
		t.Error("a bounded run changed again")
	}
	// withKept: the other steps count first; an overflowing size is refused.
	w := got.withKept(3, []Artifact{{Path: "w", Size: 1, SHA256: sum, Kept: true}})
	if w.Records[3].Artifacts[0].Kept {
		t.Error("withKept kept past the bound")
	}
	w = NewRun("0123456789abcdef", "w", groupSteps(), "Do it", "claude", "/repo", 1).withKept(3, []Artifact{{Path: "w", Size: 1 << 62, SHA256: sum, Kept: true}, {Path: "v", Size: 5, SHA256: sum, Kept: true}})
	if w.Records[3].Artifacts[0].Kept || !w.Records[3].Artifacts[1].Kept {
		t.Errorf("withKept %+v", w.Records[3].Artifacts)
	}
}

// A schedule's fingerprint leaves the step's model out: it is a cost
// choice that grants nothing.
func TestFingerprintIgnoresTheModel(t *testing.T) {
	f, sc := trustFixture(t)
	before, err := f.api.fingerprint(sc)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ProjectDir(f.root), "check.md"), strings.Replace(scriptWorkflow, "## Plan\n", "## Plan\nmodel: fast\n", 1))
	after, err := f.api.fingerprint(sc)
	if err != nil {
		t.Fatal(err)
	}
	if before != after {
		t.Error("a model changed the fingerprint")
	}
}
