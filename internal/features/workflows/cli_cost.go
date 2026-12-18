package workflows

import (
	"context"
	"fmt"
	"strings"

	"flint/internal/cli"
	"flint/internal/usage"
)

// runShow is run show: the run, what it cost, and at a gate what the user
// is asked to approve (GateSummary, the run tab's summary).
func (a *API) runShow(_ context.Context, c *cli.Call) (cli.Result, error) {
	id := c.Arg(0)
	v, err := a.viewOf(id)
	if err != nil {
		return cli.Result{}, err
	}
	cost, err := a.RunCost(id)
	if err != nil {
		return cli.Result{}, err
	}
	out := runShowJSON{RunView: v, Cost: cost}
	text := runCLIText(v)
	// errNotAtGate is the only error after the run was found: no summary.
	if g, err := a.GateSummary(id); err == nil {
		out.Gate = &g
		text += gateCLIText(g)
	}
	return cli.Result{Text: text + costText(v, cost), JSON: out}, nil
}

// runShowJSON is run show's JSON: the run view and its cost (the other
// commands leave the cost out: it reads the usage rows), and the gate
// summary while the run waits at a gate (git in the worktrees, likewise).
type runShowJSON struct {
	RunView
	Cost RunCost      `json:"cost"`
	Gate *GateSummary `json:"gate,omitempty"`
}

// costText is the "Cost:" part of run show; "" when nothing was spent.
func costText(v RunView, c RunCost) string {
	if len(c.Steps) == 0 && c.Total.Tokens() == 0 {
		return ""
	}
	var b strings.Builder
	b.WriteString("\nCost:\n")
	title := map[string]string{}
	model := map[string]string{}
	for _, s := range v.Steps {
		title[s.ID], model[s.ID] = s.Title, s.ModelUsed
	}
	for _, s := range c.Steps {
		models := strings.Join(s.Models, ", ")
		if models == "" {
			models = model[s.Step]
		}
		fmt.Fprintf(&b, "  %-24s %-24s %s\n", cli.Cut(title[s.Step], 24), cli.Cut(models, 24), totalsText(s.Totals))
	}
	if c.Other.Tokens() > 0 {
		fmt.Fprintf(&b, "  %-24s %-24s %s\n", "Other chats", "", totalsText(c.Other))
	}
	fmt.Fprintf(&b, "  %-24s %-24s %s\n", "Total", "", totalsText(c.Total))
	var notes []string
	if c.Estimated {
		notes = append(notes, "~ marks an estimate from the prices in Settings ▸ Usage")
	}
	if c.Unpriced {
		notes = append(notes, "some tokens have no price (Settings ▸ Usage)")
	}
	if c.Partial {
		notes = append(notes, "partial: the run forgot its oldest chats")
	}
	if len(notes) > 0 {
		b.WriteString("  (" + strings.Join(notes, "; ") + ")\n")
	}
	return b.String()
}

// totalsText is "in 412k, out 38k, $3.10" ("~$" when estimated).
func totalsText(t usage.Totals) string {
	return fmt.Sprintf("in %s, out %s, %s", tokensText(t.InputTokens), tokensText(t.OutputTokens), moneyText(t))
}

func moneyText(t usage.Totals) string {
	switch {
	case t.EstimatedUSD > 0 && t.CostUSD > 0:
		return fmt.Sprintf("~$%.2f", t.Spent())
	case t.EstimatedUSD > 0:
		return fmt.Sprintf("~$%.2f", t.EstimatedUSD)
	}
	return fmt.Sprintf("$%.2f", t.CostUSD)
}

func tokensText(n int64) string {
	switch {
	case n >= 1_000_000:
		return fmt.Sprintf("%.1fM", float64(n)/1e6)
	case n >= 1000:
		return fmt.Sprintf("%dk", n/1000)
	}
	return fmt.Sprint(n)
}

// showModels adds to workflow show what each agent and review step would run
// on now with the agent named by --agent.
func (a *API) showModels(c *cli.Call, w WorkflowView) (string, []StepModelView, error) {
	if w.Problem != "" {
		return "", nil, nil
	}
	models, err := a.StepModels(c.Folder, w.Name, c.String("agent"))
	if err != nil {
		return "", nil, err
	}
	title := map[string]string{}
	for _, s := range w.Steps {
		title[s.ID] = s.Title
	}
	var b strings.Builder
	b.WriteString("\nModels now:\n")
	for _, m := range models {
		what := cmpOr(m.Model, "the agent's own")
		fmt.Fprintf(&b, "  %-24s %s on %s (%s)", cli.Cut(title[m.Step], 24), what, cmpOr(m.Agent, "?"), m.From)
		if m.Note != "" {
			b.WriteString(": " + m.Note)
		}
		b.WriteString("\n")
	}
	return b.String(), models, nil
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}
