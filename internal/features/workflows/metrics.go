package workflows

import (
	"cmp"
	"context"
	"fmt"
	"slices"

	"flint/internal/cli"
	"flint/internal/usage"
)

// Per-step metrics: what the stored runs say about how a step goes, by
// workflow, step and agent. Only the runs Flint still keeps (maxRuns) and
// the usage it still has (its retention window) are covered; nothing here
// is stored of its own.

// StepMetrics is one row: a step of a workflow, taken by one agent.
type StepMetrics struct {
	Workflow string `json:"workflow"`
	Step     string `json:"step"`
	Title    string `json:"title"`
	Agent    string `json:"agent"`
	// Runs is how many runs took the step (or had work sent back to it).
	Runs int `json:"runs"`
	// Attempts is how many times it was started in them, retries included.
	Attempts int `json:"attempts"`
	// SentBack is how many times work was sent back to it; SentBackRuns the
	// runs where that happened at least once, and SentBackRate that over
	// Runs (0 to 1).
	SentBack     int     `json:"sentBack"`
	SentBackRuns int     `json:"sentBackRuns"`
	SentBackRate float64 `json:"sentBackRate"`
	// AvgSeconds is the average time a run spent running the step, over the
	// DurationRuns runs that recorded it: a run stored before durations
	// existed is left out, not counted as zero.
	AvgSeconds   int64 `json:"avgSeconds"`
	DurationRuns int   `json:"durationRuns"`
	// Usage is what the step's chats used in these runs, every field of
	// usage.Totals kept. Estimated: some money is an estimate; Unpriced:
	// some tokens have no price; Partial: a run forgot its oldest chats.
	Usage     usage.Totals `json:"usage"`
	Estimated bool         `json:"estimated"`
	Unpriced  bool         `json:"unpriced"`
	Partial   bool         `json:"partial"`
}

// Metrics is the answer of API.Metrics.
type Metrics struct {
	// Runs is how many stored runs the rows come from.
	Runs int           `json:"runs"`
	Rows []StepMetrics `json:"rows"`
}

type metricsKey struct{ workflow, step, agent string }

// stepMetrics aggregates runs into rows, ordered by workflow, then by the
// step's place in the newest run that has it, then by agent. usageOf gives
// a run's usage rows. A gate is left out: it is never taken by an agent,
// and the time it waits for the user is not the step's work.
func stepMetrics(runs []Run, usageOf func(Run) usage.TaskUsage) Metrics {
	runs = slices.Clone(runs)
	slices.SortStableFunc(runs, func(a, b Run) int { return cmp.Or(cmp.Compare(b.Created, a.Created), cmp.Compare(a.ID, b.ID)) })
	type acc struct {
		StepMetrics
		pos     int
		durSum  int64
		hasCost bool
	}
	rows := map[metricsKey]*acc{}
	var order []*acc
	for _, r := range runs {
		var cost RunCost
		costDone := false
		for i, s := range r.Steps {
			rec := r.Records[i]
			if s.Kind == KindGate || (rec.Attempts == 0 && rec.SentBack == 0) {
				continue
			}
			k := metricsKey{r.Workflow, s.ID, r.memberAgent(i)}
			a := rows[k]
			if a == nil {
				a = &acc{StepMetrics: StepMetrics{Workflow: k.workflow, Step: k.step, Title: s.Title, Agent: k.agent}, pos: i}
				rows[k] = a
				order = append(order, a)
			}
			a.Runs++
			a.Attempts += rec.Attempts
			a.SentBack += rec.SentBack
			if rec.SentBack > 0 {
				a.SentBackRuns++
			}
			if rec.Duration > 0 {
				a.durSum += rec.Duration
				a.DurationRuns++
			}
			if !costDone {
				cost, costDone = runCost(r, usageOf(r)), true
			}
			for _, sc := range cost.Steps {
				if sc.Step == s.ID {
					a.Usage = addTotals(a.Usage, sc.Totals)
					a.Estimated = a.Estimated || sc.Estimated
				}
			}
			a.Partial = a.Partial || cost.Partial
		}
	}
	out := Metrics{Runs: len(runs), Rows: make([]StepMetrics, 0, len(order))}
	for _, a := range order {
		a.SentBackRate = float64(a.SentBackRuns) / float64(a.Runs)
		if a.DurationRuns > 0 {
			a.AvgSeconds = a.durSum / int64(a.DurationRuns)
		}
		a.Unpriced = a.Usage.UnpricedInputTokens+a.Usage.UnpricedOutputTokens+a.Usage.UnpricedCacheReadTokens+a.Usage.UnpricedCacheWriteTokens > 0
		out.Rows = append(out.Rows, a.StepMetrics)
	}
	pos := map[metricsKey]int{}
	for k, a := range rows {
		pos[k] = a.pos
	}
	slices.SortStableFunc(out.Rows, func(x, y StepMetrics) int {
		kx, ky := metricsKey{x.Workflow, x.Step, x.Agent}, metricsKey{y.Workflow, y.Step, y.Agent}
		return cmp.Or(cmp.Compare(x.Workflow, y.Workflow), cmp.Compare(pos[kx], pos[ky]), cmp.Compare(x.Agent, y.Agent))
	})
	return out
}

// Metrics aggregates the stored runs per step; read-only, and nothing of it
// goes to an agent.
func (a *API) Metrics() Metrics {
	return stepMetrics(a.engine.list(), a.runUsage)
}

// cliMetrics is workflow metrics.
func (a *API) cliMetrics(context.Context, *cli.Call) (cli.Result, error) {
	m := a.Metrics()
	return cli.Result{Text: metricsText(m), JSON: m}, nil
}

func metricsText(m Metrics) string {
	if len(m.Rows) == 0 {
		return "No workflow runs to measure.\n"
	}
	rows := make([][]string, len(m.Rows))
	for i, r := range m.Rows {
		avg := "-"
		if r.DurationRuns > 0 {
			avg = durationText(r.AvgSeconds)
		}
		rows[i] = []string{
			r.Workflow, cli.Cut(r.Title, 24), cmp.Or(r.Agent, "-"), fmt.Sprint(r.Runs), fmt.Sprint(r.Attempts),
			fmt.Sprintf("%d (%d%%)", r.SentBack, int(r.SentBackRate*100+0.5)), avg, totalsText(r.Usage),
		}
	}
	text := cli.Table([]string{"WORKFLOW", "STEP", "AGENT", "RUNS", "ATTEMPTS", "SENT BACK", "AVG TIME", "USAGE"}, rows)
	return text + fmt.Sprintf("From the %d stored runs only; \"SENT BACK\" counts the times work was sent back to the step, the percentage the runs where that happened.\n", m.Runs)
}

// durationText is "45s", "12m 05s" or "2h 03m".
func durationText(s int64) string {
	switch {
	case s >= 3600:
		return fmt.Sprintf("%dh %02dm", s/3600, s%3600/60)
	case s >= 60:
		return fmt.Sprintf("%dm %02ds", s/60, s%60)
	}
	return fmt.Sprintf("%ds", s)
}
