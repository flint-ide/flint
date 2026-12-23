package main

import (
	"context"
	"fmt"
	"strings"
	"time"

	"flint/internal/cli"
	"flint/internal/usage"
)

// usageShowJSON is usage show --json.
type usageShowJSON struct {
	Today  usage.Totals  `json:"today"`
	Week   usage.Totals  `json:"week"`
	Month  usage.Totals  `json:"month"`
	Agents []usage.Group `json:"agents"`
	Plan   PlanStatus    `json:"plan"`
}

func (u *UsageAPI) cliCommands() []cli.Command {
	return []cli.Command{{
		Path: "usage show", Summary: "Show what the agents used, and what is used of their plans", Kind: cli.Reads,
		Help: "Tokens and cost of the agent chats Flint counted, and the usage windows of the plans behind Claude Code\n" +
			"and Codex as they last reported them during a turn, with the age of the figure. Flint asks nobody.",
		Run: u.cliShow,
	}}
}

func (u *UsageAPI) cliShow(context.Context, *cli.Call) (cli.Result, error) {
	sum := u.Summary(usage.Query{}).Summary
	v := usageShowJSON{Today: sum.Today, Week: sum.Week, Month: sum.Month, Agents: sum.Agents, Plan: u.Plan()}
	rows := [][]string{{"Today", spentText(v.Today)}, {"7 days", spentText(v.Week)}, {"30 days", spentText(v.Month)}}
	for _, g := range v.Agents {
		rows = append(rows, []string{"  " + g.Key, spentText(g.Totals)})
	}
	return cli.Result{Text: cli.Table([]string{"AGENT USAGE", ""}, rows) + "\n" + planText(v.Plan, time.Now()), JSON: v}, nil
}

// spentText is "12345 tokens, $1.20", with "~" before a cost that is partly
// estimated.
func spentText(t usage.Totals) string {
	s := fmt.Sprintf("%d tokens", t.Tokens())
	if t.Spent() == 0 {
		return s
	}
	mark := ""
	if t.EstimatedUSD > 0 {
		mark = "~"
	}
	return fmt.Sprintf("%s, %s$%.2f", s, mark, t.Spent())
}

// planText lists the plan windows, and the engines that reported none.
func planText(p PlanStatus, now time.Time) string {
	var b strings.Builder
	b.WriteString("Plan:\n")
	for _, w := range p.Windows {
		fmt.Fprintf(&b, "  %s, %s\n", usage.EngineTitle(w.Engine), usage.PlanLine(w, now))
	}
	for _, e := range p.Silent {
		fmt.Fprintf(&b, "  %s: not reported\n", usage.EngineTitle(e))
	}
	if len(p.Windows)+len(p.Silent) == 0 {
		b.WriteString("  not reported\n")
	}
	return b.String()
}
