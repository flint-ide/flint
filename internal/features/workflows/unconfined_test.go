package workflows

import (
	"errors"
	"testing"
)

// Where the system refuses to run agents (Windows today), a run does not
// start: no run is created, whatever started it.
func TestStartRefusedWhereAgentsMayNotRun(t *testing.T) {
	refusal := errors.New("no workflows here")
	old := checkUnconfined
	checkUnconfined = func() error { return refusal }
	t.Cleanup(func() { checkUnconfined = old })

	f := newFixture(t)
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "nothing", Description: "x"}); !errors.Is(err, refusal) {
		t.Errorf("Start error = %v, want the refusal", err)
	}
	if runs := f.api.Runs(); len(runs) != 0 {
		t.Errorf("runs = %v, want none", runs)
	}
}
