package workflows

import (
	"reflect"
	"testing"

	"flint/internal/usage"
)

// metricsRun is a finished run of workflow w whose records are set by fix.
func metricsRun(id, w string, created int64, fix func(r *Run)) Run {
	r := NewRun(id, w, testSteps(), "x", "claude", "/repo", created)
	for i := range r.Records {
		r.Records[i].State = StepDone
	}
	r.State, r.Current = StateDone, len(r.Steps)
	fix(&r)
	return r
}

func TestStepMetrics(t *testing.T) {
	noUsage := func(Run) usage.TaskUsage { return usage.TaskUsage{} }
	row := func(m Metrics, wf, step, agent string) StepMetrics {
		t.Helper()
		for _, r := range m.Rows {
			if r.Workflow == wf && r.Step == step && r.Agent == agent {
				return r
			}
		}
		t.Fatalf("no row %s/%s/%s in %+v", wf, step, agent, m.Rows)
		return StepMetrics{}
	}
	tests := []struct {
		name string
		runs []Run
		want StepMetrics // the code step of workflow "full", agent claude
	}{
		{"one run, one attempt", []Run{metricsRun("a", "full", 1, func(r *Run) {
			r.Records[1] = Record{State: StepDone, Attempts: 1, Duration: 60}
		})}, StepMetrics{Runs: 1, Attempts: 1, AvgSeconds: 60, DurationRuns: 1}},
		{"sent back in one of two runs", []Run{
			metricsRun("a", "full", 1, func(r *Run) { r.Records[1] = Record{State: StepDone, Attempts: 3, SentBack: 2, Duration: 300} }),
			metricsRun("b", "full", 2, func(r *Run) { r.Records[1] = Record{State: StepDone, Attempts: 1, Duration: 100} }),
		}, StepMetrics{Runs: 2, Attempts: 4, SentBack: 2, SentBackRuns: 1, SentBackRate: 0.5, AvgSeconds: 200, DurationRuns: 2}},
		{"runs without a duration are left out of the average", []Run{
			metricsRun("a", "full", 1, func(r *Run) { r.Records[1] = Record{State: StepDone, Attempts: 1} }), // stored before durations
			metricsRun("b", "full", 2, func(r *Run) { r.Records[1] = Record{State: StepDone, Attempts: 1, Duration: 90} }),
		}, StepMetrics{Runs: 2, Attempts: 2, AvgSeconds: 90, DurationRuns: 1}},
		{"no run has a duration", []Run{
			metricsRun("a", "full", 1, func(r *Run) { r.Records[1] = Record{State: StepDone, Attempts: 2} }),
		}, StepMetrics{Runs: 1, Attempts: 2}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := row(stepMetrics(tt.runs, noUsage), "full", "code", "claude")
			tt.want.Workflow, tt.want.Step, tt.want.Title, tt.want.Agent = "full", "code", "Code", "claude"
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got  %+v\nwant %+v", got, tt.want)
			}
		})
	}

	t.Run("rows are per workflow and agent; gates and untouched steps are left out", func(t *testing.T) {
		a := metricsRun("a", "full", 1, func(r *Run) {
			r.Records[0].Attempts = 1
			r.Records[4].Attempts = 1 // a gate never counts
			r.Records[2].State = StepPending
		})
		b := metricsRun("b", "full", 2, func(r *Run) {
			r.Records[0] = Record{State: StepDone, Attempts: 1, Agent: "codex"} // an override still on the record
		})
		c := metricsRun("c", "other", 3, func(r *Run) { r.Records[0].Attempts = 1 })
		m := stepMetrics([]Run{c, a, b}, noUsage)
		if m.Runs != 3 {
			t.Errorf("runs %d", m.Runs)
		}
		var keys []string
		for _, r := range m.Rows {
			keys = append(keys, r.Workflow+"/"+r.Step+"/"+r.Agent)
		}
		if want := []string{"full/plan/claude", "full/plan/codex", "other/plan/claude"}; !reflect.DeepEqual(keys, want) {
			t.Errorf("rows %v, want %v", keys, want)
		}
	})

	t.Run("cost is split by step and keeps every field", func(t *testing.T) {
		r := metricsRun("a", "full", 1, func(r *Run) {
			r.Records[0].Attempts, r.Records[1].Attempts = 1, 2
		})
		r = r.withChat(0, "p1").withChat(1, "c1").withChat(1, "c2")
		pt := usage.Totals{InputTokens: 100, OutputTokens: 10, CacheReadTokens: 5, CacheWriteTokens: 4, CostUSD: 1, Turns: 2}
		ct1 := usage.Totals{InputTokens: 200, OutputTokens: 20, EstimatedUSD: 0.5, UnpricedInputTokens: 7, UnpricedOutputTokens: 3, UnpricedCacheReadTokens: 1, UnpricedCacheWriteTokens: 2, UnpricedCacheWrite1hTokens: 1, CutTurns: 1, Turns: 1}
		ct2 := usage.Totals{InputTokens: 300, OutputTokens: 30, CostUSD: 2, Turns: 1}
		u := usage.TaskUsage{Chats: map[string]usage.Totals{"p1": pt, "c1": ct1, "c2": ct2}, Total: addTotals(pt, addTotals(ct1, ct2))}
		m := stepMetrics([]Run{r, r}, func(Run) usage.TaskUsage { return u }) // the same usage for two runs
		code := m.Rows[1]
		want := addTotals(addTotals(ct1, ct2), addTotals(ct1, ct2))
		if code.Step != "code" || code.Usage != want {
			t.Errorf("code usage %+v, want %+v", code.Usage, want)
		}
		if !code.Estimated || !code.Unpriced || m.Rows[0].Estimated || m.Rows[0].Unpriced {
			t.Errorf("flags: code %+v plan %+v", code, m.Rows[0])
		}
	})

	t.Run("a run whose chats were cut is partial", func(t *testing.T) {
		r := metricsRun("a", "full", 1, func(r *Run) { r.Records[0].Attempts = 1; r.ChatsCut = true })
		if m := stepMetrics([]Run{r}, noUsage); !m.Rows[0].Partial {
			t.Errorf("not partial: %+v", m.Rows[0])
		}
	})

	t.Run("no runs: no rows, never nil", func(t *testing.T) {
		if m := stepMetrics(nil, noUsage); m.Rows == nil || len(m.Rows) != 0 || m.Runs != 0 {
			t.Errorf("metrics %+v", m)
		}
	})
}
