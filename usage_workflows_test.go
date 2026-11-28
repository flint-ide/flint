package main

import (
	"strconv"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/features/workflows"
	"flint/internal/settings"
	"flint/internal/usage"
)

// A workflow step refused by the usage budget holds its run instead of
// failing it: workflows.LimitKind recognises usageGate's wording. Rewording
// the refusal must update the pattern there (budgetText in limits.go).
func TestUsageGateIsAWorkflowHold(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.DailyBudgetTokens = 100; u.PauseOverBudget = true })
	a.usageChats.bind("s1", usageChat{chat: "s1", agent: "claude", cwd: "/work/repo"})
	a.recordUsage("s1", mustChat(t, a, "s1"), &as.Usage{InputTokens: 90, OutputTokens: 20})
	err := a.usageGate("s1")
	if err == nil {
		t.Fatal("over budget should pause")
	}
	if got := workflows.LimitKind("start Claude for task 0123: " + err.Error()); got != workflows.LimitBudget {
		t.Errorf("LimitKind(%q) = %q", err.Error(), got)
	}
	// The other wordings of describeAlert, after usageGate's prefix.
	for _, al := range []usage.Alert{
		{Scope: usage.ScopeTask, Kind: usage.KindUSD, Limit: 5, Spent: 5.1, Estimated: true},
		{Scope: usage.ScopeTask, Kind: usage.KindTokens, Limit: 1000, Spent: 1200},
		{Scope: usage.ScopeDay, Kind: usage.KindUSD, Limit: 20, Spent: 21},
	} {
		text := "paused: " + describeAlert(al) + ". Choose Continue anyway"
		if got := workflows.LimitKind(text); got != workflows.LimitBudget {
			t.Errorf("LimitKind(%q) = %q", text, got)
		}
	}
	// A defined agent's own limits: its turn limit and its daily budget, in
	// usd and in tokens, refused by agentGate.
	b := usageApp(t, func(u *settings.Usage) {})
	for _, p := range []*as.Profile{
		{Agent: "reviewer", MaxTurns: 1},
		{Agent: "reviewer", DailyUSD: 0.01},
		{Agent: "reviewer", DailyTokens: 10},
	} {
		chat := "c" + strconv.Itoa(p.MaxTurns) + strconv.FormatInt(p.DailyTokens, 10)
		b.usageChats.bind(chat, usageChat{chat: chat, agent: "reviewer", cwd: "/work/repo", profile: p})
		b.recordUsage(chat, mustChat(t, b, chat), &as.Usage{InputTokens: 90, OutputTokens: 20, CostUSD: 0.5})
		err := b.usageGate(chat)
		if err == nil {
			t.Fatalf("%+v: the agent's limit should pause", p)
		}
		if got := workflows.LimitKind("start reviewer for step 2: " + err.Error()); got != workflows.LimitBudget {
			t.Errorf("LimitKind(%q) = %q", err.Error(), got)
		}
	}
}
