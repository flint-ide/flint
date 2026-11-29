package workflows

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/testrun"
)

// atTest takes the run through plan and code to a started test step.
func atTest(t *testing.T) Run {
	t.Helper()
	r := newTestRun()
	for range 2 {
		r = start(t, r, 101).Passed("ok", 102)
	}
	return start(t, r, 103)
}

func TestFailureText(t *testing.T) {
	many := make([]testrun.Failure, 25)
	for i := range many {
		many[i] = testrun.Failure{Kind: testrun.FailureTest, Name: fmt.Sprintf("TestN%d", i)}
	}
	long := []testrun.Failure{{Kind: testrun.FailureTest, Name: "TestLong", Detail: []string{strings.Repeat("x", 290)}}}
	for range 20 {
		long = append(long, long[0])
	}
	tests := []struct {
		name  string
		fs    []testrun.Failure
		want  string
		has   []string
		lacks []string
	}{
		{name: "none", fs: nil, want: ""},
		{
			name: "a test with its package and detail, a build",
			fs: []testrun.Failure{
				{Kind: testrun.FailureTest, Name: "TestParse/blocked", Package: "flint/internal/x", Detail: []string{"    run_test.go:212: got 1, want 2"}},
				{Kind: testrun.FailureBuild, Name: "flint/internal/y", Package: "flint/internal/y", Detail: []string{"y.go:41:9: undefined: z"}},
				{Kind: testrun.FailurePackage, Name: "flint/internal/z", Package: "flint/internal/z"},
			},
			want: "TestParse/blocked  (flint/internal/x)\n    run_test.go:212: got 1, want 2\nbuild failed: flint/internal/y\n    y.go:41:9: undefined: z\npackage failed: flint/internal/z",
		},
		{name: "at most 20 named", fs: many, has: []string{"TestN19", "and 5 more failures"}, lacks: []string{"TestN20"}},
		{name: "bounded in bytes", fs: long, has: []string{"TestLong"}},
		{name: "control characters made plain", fs: []testrun.Failure{{Name: "Test\x1b[31mX", Detail: []string{"a\x07b"}}}, lacks: []string{"\x1b", "\x07"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := failureText(tt.fs)
			if tt.want != "" || tt.fs == nil {
				if got != tt.want {
					t.Errorf("failureText =\n%s\nwant\n%s", got, tt.want)
				}
			}
			if len(got) > MaxFailures || hasHidden(got) {
				t.Errorf("%d bytes, hidden %v", len(got), hasHidden(got))
			}
			for _, s := range tt.has {
				if !strings.Contains(got, s) {
					t.Errorf("lacks %q in\n%s", s, got)
				}
			}
			for _, s := range tt.lacks {
				if strings.Contains(got, s) {
					t.Errorf("holds %q", s)
				}
			}
		})
	}
}

func TestFailureFeedback(t *testing.T) {
	const failures = "--- FAIL: TestX (0.00s)  (flint/x)\n    x_test.go:3: boom"
	tests := []struct {
		name     string
		failures string
		output   string
		outputs  []OutputFile
		budget   int
		want     string
		has      []string
		lacks    []string
	}{
		{
			name: "no failures, no kept output: today's text", output: "ok a\nFAIL", budget: maxStoredLogText,
			want: "The step \"Test\" failed: it exited with code 1\nWhat it said:\nok a\nFAIL",
		},
		{
			name: "failures first, then the end, then the command", failures: failures, output: "ok a\nFAIL",
			outputs: []OutputFile{{Attempt: 1, Size: 10, Kept: true}}, budget: maxStoredLogText,
			want: "The step \"Test\" failed: it exited with code 1\nFailures Flint found in its output:\n" + failures +
				"\nThe end of what it printed:\nok a\nFAIL\nThe whole output: flint run log r1 test --attempt 1",
		},
		{
			name: "a kept output without failures adds the command", output: "FAIL",
			outputs: []OutputFile{{Attempt: 1, Size: 4, Kept: true}}, budget: maxStoredLogText,
			want: "The step \"Test\" failed: it exited with code 1\nWhat it said:\nFAIL\nThe whole output: flint run log r1 test --attempt 1",
		},
		{
			name: "an output not kept is not offered", output: "FAIL",
			outputs: []OutputFile{{Attempt: 1, Size: 4}}, budget: maxStoredLogText,
			want: "The step \"Test\" failed: it exited with code 1\nWhat it said:\nFAIL",
		},
		{
			name: "the budget cuts the tail first", failures: failures, output: strings.Repeat("ok line\n", 200) + "LAST",
			outputs: []OutputFile{{Attempt: 1, Size: 10, Kept: true}}, budget: 400,
			has:   []string{"x_test.go:3: boom", "LAST", "flint run log r1 test --attempt 1"},
			lacks: []string{strings.Repeat("ok line\n", 50)},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := atTest(t)
			r.Records[2].Failures, r.Records[2].Output, r.Records[2].Outputs = tt.failures, tt.output, tt.outputs
			got := r.failureFeedback(2, "it exited with code 1", tt.budget)
			if tt.want != "" && got != tt.want {
				t.Errorf("feedback =\n%s\nwant\n%s", got, tt.want)
			}
			if len(got) > tt.budget {
				t.Errorf("%d bytes over the budget %d", len(got), tt.budget)
			}
			for _, s := range tt.has {
				if !strings.Contains(got, s) {
					t.Errorf("lacks %q in\n%s", s, got)
				}
			}
			for _, s := range tt.lacks {
				if strings.Contains(got, s) {
					t.Errorf("holds %q", s)
				}
			}
		})
	}
}

func TestWithOutput(t *testing.T) {
	r := atTest(t)
	for n := 1; n <= 7; n++ {
		r.Records[2].Attempts = n
		r = r.withOutput(2, OutputFile{Attempt: n, Size: 100, Kept: true}, "")
	}
	outs := r.Records[2].Outputs
	if len(outs) != maxStepOutputs || outs[0].Attempt != 3 || outs[4].Attempt != 7 {
		t.Fatalf("outputs %+v", outs)
	}
	// Counted in the run's bound with the artifacts.
	r.Records[1].Artifacts = []Artifact{{Path: "a", Size: maxRunArtifacts - 450, Kept: true}}
	r.Records[2].Attempts = 8
	r = r.withOutput(2, OutputFile{Attempt: 8, Size: 100, Kept: true}, "boom")
	if last := r.Records[2].Outputs[4]; last.Kept || last.Attempt != 8 {
		t.Errorf("past the bound: %+v", last)
	}
	if r.Records[2].Failures != "boom" {
		t.Errorf("failures %q", r.Records[2].Failures)
	}
	// A new start carries the outputs and clears the failures.
	r = r.Failed("it exited with code 1", "FAIL", false, 3, 104)
	if err := validRecord(r.Records[2]); err != nil {
		t.Fatalf("invalid: %v", err)
	}
	r, err := r.Retry(105)
	if err != nil {
		t.Fatal(err)
	}
	r = r.Started(106)
	if rec := r.Records[2]; len(rec.Outputs) != maxStepOutputs || rec.Failures != "" {
		t.Errorf("after a new start: %d outputs, failures %q", len(rec.Outputs), rec.Failures)
	}
	// boundKept marks outputs past the bound not kept.
	r.Records[2].Outputs[0].Size = maxRunArtifacts
	b, changed := boundKept(r)
	if !changed || b.Records[2].Outputs[0].Kept || !b.Records[1].Artifacts[0].Kept {
		t.Errorf("boundKept changed %v: %+v %+v", changed, b.Records[2].Outputs, b.Records[1].Artifacts)
	}
	if !r.Records[2].Outputs[0].Kept {
		t.Error("boundKept changed the run in place")
	}
}

func TestValidRecordOutputs(t *testing.T) {
	tests := []struct {
		name string
		rec  Record
		ok   bool
	}{
		{name: "an old record without them", rec: Record{State: StepDone, Attempts: 1}, ok: true},
		{name: "kept outputs", rec: Record{State: StepFailed, Attempts: 2, Failures: "TestX", Outputs: []OutputFile{{Attempt: 1, Size: 5, Kept: true}, {Attempt: 2, Size: maxOutputFile}}}, ok: true},
		{name: "an attempt past the record's", rec: Record{State: StepFailed, Attempts: 1, Outputs: []OutputFile{{Attempt: 2}}}},
		{name: "attempts out of order", rec: Record{State: StepFailed, Attempts: 3, Outputs: []OutputFile{{Attempt: 2}, {Attempt: 1}}}},
		{name: "a size past the bound", rec: Record{State: StepFailed, Attempts: 1, Outputs: []OutputFile{{Attempt: 1, Size: maxOutputFile + 1}}}},
		{name: "too many", rec: Record{State: StepFailed, Attempts: 9, Outputs: []OutputFile{{Attempt: 1}, {Attempt: 2}, {Attempt: 3}, {Attempt: 4}, {Attempt: 5}, {Attempt: 6}}}},
		{name: "failures past the bound", rec: Record{State: StepFailed, Attempts: 1, Failures: strings.Repeat("x", MaxFailures+1)}},
		{name: "hidden characters in the failures", rec: Record{State: StepFailed, Attempts: 1, Failures: "a\x1bb"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := validRecord(tt.rec); (err == nil) != tt.ok {
				t.Errorf("validRecord = %v, want ok %v", err, tt.ok)
			}
		})
	}
}

const goTestFailure = "--- FAIL: TestEarly (0.00s)\n    early_test.go:9: got 1, want 2\nFAIL\nFAIL\tflint/early\t0.01s\n"

func TestEngineKeepsScriptOutput(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "tested.md"), "## Code\n\nCode it.\n\n## Test\ntype: script\nrun: test\non-fail: Code\n")
	log := goTestFailure + strings.Repeat("ok  \tflint/later\t0.01s\n", 400) + "FAIL\n"
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Code: 1, Output: "ok  \tflint/later\t0.01s\nFAIL", Log: log}, nil)
	v := f.start("tested")
	f.finishFirst(v.ID, "RESULT: DONE")
	f.chatOf(v.ID, 0) // sent back to Code
	r, _ := f.e.get(v.ID)
	rec := r.Records[1]
	if len(rec.Outputs) != 1 || !rec.Outputs[0].Kept || rec.Outputs[0].Attempt != 1 || rec.Outputs[0].Size != int64(len(log)) {
		t.Fatalf("outputs %+v", rec.Outputs)
	}
	if !strings.Contains(rec.Failures, "TestEarly  (flint/early)") || !strings.Contains(rec.Failures, "early_test.go:9: got 1, want 2") {
		t.Errorf("failures %q", rec.Failures)
	}
	for _, want := range []string{"Failures Flint found in its output:\nTestEarly", "The end of what it printed:", "flint run log " + v.ID + " test --attempt 1"} {
		if !strings.Contains(r.Feedback, want) {
			t.Errorf("feedback lacks %q:\n%s", want, r.Feedback)
		}
	}
	path := outputPath(filepath.Join(f.h.Dir, artifactsDirName), v.ID, "test", 1)
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("file %v %v", info, err)
	}
	for _, step := range []string{"test", "Test", ""} {
		c, err := f.api.StepOutput(v.ID, step, 0)
		if err != nil || c.Text != log || c.Attempt != 1 || c.Step != "test" {
			t.Errorf("StepOutput(%q) = %d bytes, attempt %d, %v", step, len(c.Text), c.Attempt, err)
		}
	}
	for _, bad := range []struct {
		step string
		n    int
	}{{"test", 2}, {"code", 0}, {"nope", 0}, {"../test", 0}, {"test", -1}} {
		if _, err := f.api.StepOutput(v.ID, bad.step, bad.n); err == nil {
			t.Errorf("StepOutput(%q, %d) served a file", bad.step, bad.n)
		}
	}
	view := runView(r, "")
	if s := view.Steps[1]; s.Failures != rec.Failures || len(s.Outputs) != 1 {
		t.Errorf("view %+v", s)
	}
	if text := runCLIText(view); !strings.Contains(text, "Output kept for attempts 1 (flint run log "+v.ID+" test)") || !strings.Contains(text, "TestEarly") {
		t.Errorf("run show:\n%s", text)
	}
	// The second attempt keeps its own; a passing one has no failures.
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t2", Output: "ok", Log: "ok\n"}, nil)
	f.finishChat(v.ID, 0, "RESULT: DONE")
	r = f.waitFor(v.ID, "done", func(r Run) bool { return r.State == StateDone })
	if rec := r.Records[1]; len(rec.Outputs) != 2 || rec.Failures != "" || rec.latestOutput() != 2 {
		t.Errorf("after the pass: %+v %q", rec.Outputs, rec.Failures)
	}
	if c, err := f.api.StepOutput(v.ID, "test", 1); err != nil || c.Text != log {
		t.Errorf("attempt 1 after attempt 2: %v", err)
	}
	// Removed with the run.
	if err := f.api.Remove(v.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the output outlived the run: %v", err)
	}
}

// An output keepOutput wrote that the step's record does not list as kept
// (the step's own artifacts from an earlier attempt fill the run's bound,
// or the end was not recorded) is removed, not left until the run is.
func TestDropUnlistedOutput(t *testing.T) {
	f := newFixture(t)
	writeFile(t, filepath.Join(ProjectDir(f.root), "tested.md"), "## Code\n\nCode it.\n\n## Test\ntype: script\nrun: test\non-fail: Code\n")
	v := f.start("tested")
	r, err := f.e.change(v.ID, func(r Run) (Run, error) {
		r = r.clone() // the stored run is shared: change it on a copy
		r.Records[1].Artifacts = []Artifact{{Path: "report.txt", Size: maxRunArtifacts - 10, Kept: true}}
		return r, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	listed := func(rec Record, n int) *Record {
		rec.Outputs = []OutputFile{{Attempt: n, Size: 5, Kept: true}}
		return &rec
	}
	tests := []struct {
		name string
		rec  func(o OutputFile) *Record
		kept bool
	}{
		{name: "past the bound once recorded", rec: func(o OutputFile) *Record {
			rec := r.withOutput(1, o, "").Records[1]
			return &rec
		}},
		{name: "the end was not recorded", rec: func(OutputFile) *Record { return nil }},
		{name: "listed as kept", rec: func(o OutputFile) *Record { return listed(r.Records[1], o.Attempt) }, kept: true},
	}
	for n, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			o, release := f.e.keepOutput(r, 1, n+1, strings.Repeat("x", 20), false)
			defer release()
			path := outputPath(filepath.Join(f.h.Dir, artifactsDirName), v.ID, "test", n+1)
			if _, err := os.Stat(path); err != nil || !o.Kept {
				t.Fatalf("not written: %+v %v", o, err)
			}
			rec := tt.rec(o)
			if rec != nil && !tt.kept && rec.latestOutput() != 0 {
				t.Fatalf("listed as kept: %+v", rec.Outputs)
			}
			f.e.dropUnlisted(r, 1, o, rec)
			if _, err := os.Stat(path); (err == nil) != tt.kept {
				t.Errorf("file exists %v, want %v", err == nil, tt.kept)
			}
		})
	}
}
