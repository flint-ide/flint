//go:build darwin || linux

package workflows

import (
	"encoding/json"
	"strings"
	"testing"

	"flint/internal/usage"
)

func TestWorkflowMetricsCommand(t *testing.T) {
	f := newCLIFixture(t)
	out, _, code := f.flint("", "workflow", "metrics")
	if code != 0 || !strings.Contains(out, "No workflow runs to measure") {
		t.Fatalf("no runs = %d\n%s", code, out)
	}

	v := f.start("feature")
	f.clock.Add(90) // the plan ran for 90 seconds
	f.finishFirst(v.ID, "Wrote PLAN.md\nRESULT: DONE")
	f.clock.Add(30)
	f.finishChat(v.ID, 1, "Implemented.\nRESULT: DONE")
	f.finishChat(v.ID, 2, "Looks good.\nRESULT: PASS")
	f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })
	r, _ := f.e.get(v.ID)
	impl := r.Steps[1].ID
	if err := f.api.SendBack(v.ID, impl, "again"); err != nil {
		t.Fatal(err)
	}
	f.h.SetTaskUsage(v.Task, usage.TaskUsage{
		Chats: map[string]usage.Totals{"task-chat-" + v.ID: totals(412000, 38000, 3.1, 0)},
		Total: totals(412000, 38000, 3.1, 0),
	})

	out, errs, code := f.flint("", "workflow", "metrics", "--json")
	if code != 0 {
		t.Fatalf("workflow metrics --json = %d %s", code, errs)
	}
	var m Metrics
	if err := json.Unmarshal([]byte(out), &m); err != nil || m.Runs != 1 {
		t.Fatalf("json: %v\n%s", err, out)
	}
	for _, name := range []string{`"workflow"`, `"step"`, `"agent"`, `"runs"`, `"attempts"`, `"sentBack"`, `"sentBackRate"`, `"avgSeconds"`, `"durationRuns"`, `"usage"`, `"inputTokens"`} {
		if !strings.Contains(out, name) {
			t.Errorf("json lacks %s:\n%s", name, out)
		}
	}
	var plan, back StepMetrics
	for _, row := range m.Rows {
		switch row.Step {
		case r.Steps[0].ID:
			plan = row
		case impl:
			back = row
		}
	}
	if plan.AvgSeconds != 90 || plan.Usage.InputTokens != 412000 || plan.Runs != 1 {
		t.Errorf("plan row %+v", plan)
	}
	if back.SentBack != 1 || back.SentBackRate != 1 || back.AvgSeconds != 30 {
		t.Errorf("sent-back row %+v", back)
	}

	out, _, code = f.flint("", "workflow", "metrics")
	if code != 0 || !strings.HasPrefix(out, "WORKFLOW") || !strings.Contains(out, "1m 30s") || !strings.Contains(out, "1 (100%)") || !strings.Contains(out, "in 412k, out 38k, $3.10") {
		t.Fatalf("workflow metrics = %d\n%s", code, out)
	}
	// Read-only: an agent may read it too.
	f.agent.Store(true)
	if _, errs, code := f.flint("", "workflow", "metrics"); code != 0 {
		t.Fatalf("an agent's read = %d %s", code, errs)
	}
}
