package workflows

import (
	"reflect"
	"testing"
	"time"

	"flint/internal/away"
	"flint/internal/usage"
)

func TestAwayFromARun(t *testing.T) {
	f := newFixture(t)
	id, run, write := ship(t, f)
	f.h.OnRun("test", func() { write("report.xml", "<ok/>\n") })
	r, _ := f.e.get(id)
	left := time.Now()
	f.h.SetTaskUsage(r.Task, usage.TaskUsage{Total: usage.Totals{CostUSD: 1}})
	f.api.leaveRun(id, left)
	f.api.away.list.Get(id).Wait(t.Context())
	write("a.go", "v1\n")
	commitAll(run, "work")
	f.finishFirst(id, "Done.\nRESULT: DONE")
	r = f.waitFor(id, "the gate", atGate)
	f.h.SetTaskUsage(r.Task, usage.TaskUsage{Total: usage.Totals{CostUSD: 1.5}})
	got := f.api.backAtRun(t.Context(), id, left.Add(time.Hour))
	if got == nil {
		t.Fatal("nothing happened")
	}
	if want := []away.Step{{Title: r.Steps[0].Title}, {Title: r.Steps[1].Title}}; !reflect.DeepEqual(got.Steps, want) {
		t.Errorf("steps %+v, want %+v", got.Steps, want)
	}
	if got.CostUSD != 0.5 || got.FileCount != 2 || got.Files[0].Path != "a.go" || got.Added != 3 || got.Deleted != 1 {
		t.Errorf("%+v", got)
	}
	if f.api.backAtRun(t.Context(), id, left.Add(time.Hour)) != nil || len(f.api.away.steps) != 0 {
		t.Error("told twice")
	}
	// Leaving again at the gate: nothing goes on there.
	f.api.leaveRun(id, left)
	if s := f.api.backAtRun(t.Context(), id, left.Add(time.Hour)); s != nil {
		t.Errorf("at the gate: %+v", s)
	}
	f.api.leaveRun("nope", left)
	if len(f.api.away.steps) != 0 {
		t.Error("an unknown run is remembered")
	}
}

func TestEndedSince(t *testing.T) {
	r := Run{Steps: []Step{{Title: "Plan"}, {Title: "Build"}, {Title: "Test"}, {Title: "Docs"}, {Title: "Gate"}}}
	r.Records = []Record{{State: StepDone, Attempts: 1}, {State: StepDone, Attempts: 2}, {State: StepFailed, Attempts: 1}, {State: StepDone, NotRun: true}, {State: StepRunning, Attempts: 1}}
	was := []stepMark{{StepDone, 1}, {StepDone, 1}, {StepRunning, 1}, {StepPending, 0}, {StepPending, 0}}
	want := []away.Step{{Title: "Build"}, {Title: "Test", Failed: true}}
	if got := endedSince(r, was); !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}
