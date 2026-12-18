package workflows

import (
	"slices"

	"flint/internal/usage"
)

// What a run cost (docs/design/workflows.md, "Models and cost"): the usage
// rows of the run's task, split by the chats each step opened.

// StepCost is what one step's chats used, every attempt included.
type StepCost struct {
	Step   string       `json:"step"`
	Totals usage.Totals `json:"totals"`
	// Chats is how many chats the step opened.
	Chats int `json:"chats"`
	// Models are the models its chats spent on, biggest spender first.
	Models []string `json:"models"`
	// Estimated: some of its money is an estimate from the settings' prices.
	Estimated bool `json:"estimated"`
}

// RunCost is what a run cost.
type RunCost struct {
	// Steps has the steps that opened chats, in the run's order.
	Steps []StepCost `json:"steps"`
	// Other is what the task's other chats used: chats a user or an agent
	// opened in the task's worktree, and a step's sub-agents.
	Other usage.Totals `json:"other"`
	// Total is everything recorded for the run's task.
	Total usage.Totals `json:"total"`
	// Estimated: some money is an estimate from the settings' prices (the
	// agent reported no cost); Unpriced: some tokens have neither.
	Estimated bool `json:"estimated"`
	Unpriced  bool `json:"unpriced"`
	// Partial: the run forgot its oldest chats (Run.ChatsCut), so a step's
	// share is incomplete.
	Partial bool `json:"partial"`
}

// runCost splits the task's usage u by the chats of r. A run stored before
// Run.Chats existed falls back to each record's latest chat.
func runCost(r Run, u usage.TaskUsage) RunCost {
	chats := r.Chats
	if len(chats) == 0 {
		for i, rec := range r.Records {
			if rec.Chat != "" {
				chats = append(chats, StepChat{Step: r.Steps[i].ID, Chat: rec.Chat, Model: rec.Model})
			}
		}
	}
	out := RunCost{Steps: []StepCost{}, Total: u.Total, Estimated: u.Estimated, Unpriced: u.Unpriced, Partial: r.ChatsCut}
	byStep := map[string]*StepCost{}
	seen := map[string]bool{}
	var inSteps usage.Totals
	for _, c := range chats {
		if seen[c.Chat] {
			continue
		}
		seen[c.Chat] = true
		t, ok := u.Chats[c.Chat]
		sc := byStep[c.Step]
		if sc == nil {
			sc = &StepCost{Step: c.Step, Models: []string{}}
			byStep[c.Step] = sc
		}
		sc.Chats++
		if !ok {
			continue
		}
		sc.Totals = addTotals(sc.Totals, t)
		sc.Estimated = sc.Estimated || t.EstimatedUSD > 0
		inSteps = addTotals(inSteps, t)
		for _, m := range u.ChatModels[c.Chat] {
			if !slices.Contains(sc.Models, m) {
				sc.Models = append(sc.Models, m)
			}
		}
	}
	for _, s := range r.Steps {
		if sc := byStep[s.ID]; sc != nil {
			out.Steps = append(out.Steps, *sc)
		}
	}
	out.Other = subTotals(u.Total, inSteps)
	if out.Other.CostUSD < 1e-9 {
		out.Other.CostUSD = 0 // a difference of floats
	}
	if out.Other.EstimatedUSD < 1e-9 {
		out.Other.EstimatedUSD = 0
	}
	return out
}

// addTotals and subTotals add and subtract usage totals field by field.
func addTotals(a, b usage.Totals) usage.Totals { return combine(a, b, 1) }
func subTotals(a, b usage.Totals) usage.Totals { return combine(a, b, -1) }

func combine(a, b usage.Totals, sign int64) usage.Totals {
	f := float64(sign)
	return usage.Totals{
		InputTokens:             a.InputTokens + sign*b.InputTokens,
		OutputTokens:            a.OutputTokens + sign*b.OutputTokens,
		CacheReadTokens:         a.CacheReadTokens + sign*b.CacheReadTokens,
		CacheWriteTokens:        a.CacheWriteTokens + sign*b.CacheWriteTokens,
		CostUSD:                 a.CostUSD + f*b.CostUSD,
		UnpricedInputTokens:     a.UnpricedInputTokens + sign*b.UnpricedInputTokens,
		UnpricedOutputTokens:    a.UnpricedOutputTokens + sign*b.UnpricedOutputTokens,
		UnpricedCacheReadTokens: a.UnpricedCacheReadTokens + sign*b.UnpricedCacheReadTokens,
		// Every field of usage.Totals: the sums feed metrics.go as well.
		UnpricedCacheWriteTokens:   a.UnpricedCacheWriteTokens + sign*b.UnpricedCacheWriteTokens,
		UnpricedCacheWrite1hTokens: a.UnpricedCacheWrite1hTokens + sign*b.UnpricedCacheWrite1hTokens,
		CutTurns:                   a.CutTurns + int(sign)*b.CutTurns,
		Turns:                      a.Turns + int(sign)*b.Turns,
		EstimatedUSD:               a.EstimatedUSD + f*b.EstimatedUSD,
	}
}

// RunCost is what the run cost, from the usage rows of its task; the task
// may be gone, the rows stay. Nothing of it goes to an agent.
func (a *API) RunCost(id string) (RunCost, error) {
	r, err := a.run(id)
	if err != nil {
		return RunCost{}, err
	}
	return runCost(r, a.runUsage(r)), nil
}

// runUsage is the usage rows of the run's task, and of every other
// repository's task for a run across several.
func (a *API) runUsage(r Run) usage.TaskUsage {
	u := a.host.TaskUsage(r.Task)
	for _, t := range r.tasks()[1:] {
		u = mergeUsage(u, a.host.TaskUsage(t))
	}
	return u
}

// mergeUsage adds the chats of more that base does not have to base: a chat
// shared by a joint group's tasks has rows under each of them and counts
// once.
func mergeUsage(base, more usage.TaskUsage) usage.TaskUsage {
	chats := make(map[string]usage.Totals, len(base.Chats))
	for c, t := range base.Chats {
		chats[c] = t
	}
	models := make(map[string][]string, len(base.ChatModels))
	for c, m := range base.ChatModels {
		models[c] = m
	}
	base.Chats, base.ChatModels = chats, models
	for c, t := range more.Chats {
		if _, seen := base.Chats[c]; seen {
			continue
		}
		base.Chats[c] = t
		base.ChatModels[c] = more.ChatModels[c]
		base.Total = addTotals(base.Total, t)
	}
	base.Estimated = base.Estimated || more.Estimated
	base.Unpriced = base.Unpriced || more.Unpriced
	return base
}
