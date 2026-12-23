package main

import (
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/settings"
	"flint/internal/usage"
)

func planReport(used float64, status string) *as.PlanLimits {
	return &as.PlanLimits{Engine: "claude", Windows: []as.PlanWindow{{ID: "five_hour", Minutes: 300, Used: &used, ResetsAt: time.Now().Add(2 * time.Hour).Unix(), Status: status}}}
}

// What an engine says about its plan is kept and told once; the chat's window
// gets only the event's number, so the order of its events holds.
func TestPlanLimitsAreRecordedAndWarnedOnce(t *testing.T) {
	f, emitted := usageFakeApp(t, func(*settings.Usage) {})
	report := func(used float64) string {
		*emitted = nil
		f.a.agentEvent(as.Event{SessionID: "s", Seq: 7, Kind: as.KindPlanLimits, PlanLimits: planReport(used, "")})
		return strings.Join(*emitted, " ")
	}
	if got := report(50); got != "usage:changed agent:event:" {
		t.Errorf("first report: %s", got)
	}
	if got := report(50.2); got != "agent:event:" {
		t.Errorf("the same figure: %s", got)
	}
	if got := report(85); got != "usage:changed usage:plan agent:event:" {
		t.Errorf("nearly used up: %s", got)
	}
	if got := report(90); got != "usage:changed agent:event:" {
		t.Errorf("warned again: %s", got)
	}
	ws := (&UsageAPI{app: f.a}).Plan().Windows
	if len(ws) != 1 || ws[0].Name != "5-hour" || ws[0].Used == nil || *ws[0].Used != 90 || !ws[0].Low {
		t.Errorf("windows = %+v", ws)
	}
}

func TestLowPlanNote(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	f.a.agentEvent(as.Event{SessionID: "s", Kind: as.KindPlanLimits, PlanLimits: planReport(60, "")})
	if got := f.a.lowPlanNote("claude"); got != "" {
		t.Errorf("enough left: %q", got)
	}
	f.a.agentEvent(as.Event{SessionID: "s", Kind: as.KindPlanLimits, PlanLimits: planReport(100, as.PlanReached)})
	if got := f.a.lowPlanNote("codex", "claude", "claude"); !strings.HasPrefix(got, "Claude Code, 5-hour window: used up, resets ") || strings.Contains(got, "\n") {
		t.Errorf("note = %q", got)
	}
	if got := f.a.lowPlanNote("codex", "no-such-agent"); got != "" {
		t.Errorf("another engine's window: %q", got)
	}
}

func TestUsageShow(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	reg, err := cli.NewRegistry((&UsageAPI{app: f.a}).cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	show := func() string {
		res := cli.Dispatch(t.Context(), reg, cli.Request{Args: []string{"usage", "show"}}, nil)
		if res.Exit != 0 {
			t.Fatalf("%+v", res)
		}
		return res.Stdout
	}
	f.totals(&as.Usage{InputTokens: 900, OutputTokens: 100, CostUSD: 1.5, Model: "opus"})
	if out := show(); !strings.Contains(out, "1000 tokens, $1.50") || strings.Contains(out, "% used") || !strings.Contains(out, "not reported") {
		t.Errorf("without a report:\n%s", out)
	}
	f.a.agentEvent(as.Event{SessionID: "s", Kind: as.KindPlanLimits, PlanLimits: planReport(42, "")})
	if out := show(); !strings.Contains(out, "  Claude Code, 5-hour window: 42% used, resets ") || !strings.Contains(out, "(reported just now)") {
		t.Errorf("with a report:\n%s", out)
	}
}

func TestPlanText(t *testing.T) {
	now := time.Date(2026, 11, 2, 10, 0, 0, 0, time.Local)
	used := 42
	got := planText(PlanStatus{
		Windows: []usage.PlanWindow{{Engine: "claude", Name: "weekly", Used: &used, ReportedAt: now.Add(-3 * time.Hour).Unix()}},
		Silent:  []string{"codex"},
	}, now)
	if want := "Plan:\n  Claude Code, weekly window: 42% used (reported 3 h ago)\n  Codex: not reported\n"; got != want {
		t.Errorf("got\n%swant\n%s", got, want)
	}
	if got := planText(PlanStatus{}, now); got != "Plan:\n  not reported\n" {
		t.Errorf("nothing known: %q", got)
	}
}
