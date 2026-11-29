package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/orchestrate"
	"flint/internal/settings"
	"flint/internal/usage"
)

func usageApp(t *testing.T, change func(*settings.Usage)) *App {
	t.Helper()
	s := settings.Default()
	change(&s.Usage)
	a := &App{configDir: t.TempDir(), settings: s, roots: []string{"/work/repo"}}
	a.openUsage()
	t.Cleanup(a.closeUsage) // writes are batched: stop the timer before the folder goes
	return a
}

func TestRecordUsageCountsChatsPerProjectAndTask(t *testing.T) {
	a := usageApp(t, func(*settings.Usage) {})
	a.state.AgentTasks = agenttask.Store{"repo.git": {{ID: "0123456789abcdef", Title: "Rate limits", Worktree: "/wt/rate", Checkout: "/work/repo"}}}
	a.usageChats.bind("s1", usageChat{chat: "s1", agent: "claude", cwd: "/work/repo/sub", model: "opus"})
	a.usageChats.prompted("s1", "Explain the parser")
	a.usageChats.prompted("s1", "and then this")
	a.usageChats.bind("s3", usageChat{chat: "s3", agent: "claude", cwd: "/work/repo"})
	a.usageChats.prompted("s3", "use token ghp_0123456789abcdefghijklmnopqrstuvwxyzAB please")
	if c, _ := a.usageChats.get("s3"); strings.Contains(c.label, "ghp_0123") {
		t.Errorf("credentials must not reach usage.json: %q", c.label)
	}
	a.usageChats.bind("s2", usageChat{chat: "s2", agent: "codex", cwd: "/wt/rate", model: "gpt-5"})

	a.recordUsage("s1", mustChat(t, a, "s1"), &as.Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 0.2, Model: "opus-4"})
	a.recordUsage("s2", mustChat(t, a, "s2"), &as.Usage{InputTokens: 50, OutputTokens: 5})

	view := (&UsageAPI{app: a}).Summary(usage.Query{})
	sum := view.Summary
	if len(sum.Projects) != 1 || sum.Projects[0].Key != "/work/repo" || sum.Projects[0].Totals.Turns != 2 {
		t.Errorf("both chats count for the repository: %+v", sum.Projects)
	}
	if len(sum.Tasks) != 1 || view.TaskTitles["0123456789abcdef"] != "Rate limits" {
		t.Errorf("tasks %+v titles %+v", sum.Tasks, view.TaskTitles)
	}
	models := []string{}
	for _, m := range sum.Models {
		models = append(models, m.Key)
	}
	if strings.Join(models, ",") != "opus-4,gpt-5" {
		t.Errorf("the turn's model wins over the session's: %v", models)
	}
	if sum.Chats[0].Label != "Explain the parser" {
		t.Errorf("chats are named after their first message: %+v", sum.Chats[0])
	}
}

func TestBudgetAlertAndPause(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.DailyBudgetTokens = 100; u.PauseOverBudget = true })
	api := &UsageAPI{app: a}
	a.usageChats.bind("s1", usageChat{chat: "s1", agent: "claude", cwd: "/work/repo"})
	if err := a.usageGate("s1"); err != nil {
		t.Fatalf("under budget: %v", err)
	}
	a.recordUsage("s1", mustChat(t, a, "s1"), &as.Usage{InputTokens: 90, OutputTokens: 20})
	err := a.usageGate("s1")
	if err == nil || !strings.Contains(err.Error(), "today's budget of 100 tokens") {
		t.Fatalf("over budget should pause: %v", err)
	}
	st := api.Budget("s1")
	if len(st.Alerts) != 1 || !st.Pause || st.Alerts[0].Overridden {
		t.Errorf("budget status = %+v", st)
	}
	if err := api.Override("s1"); err != nil {
		t.Fatal(err)
	}
	if err := a.usageGate("s1"); err != nil {
		t.Errorf("continue anyway must unpause: %v", err)
	}
}

func TestUsageCSV(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.Prices = map[string]usage.Price{"gpt-5": {In: 1, Out: 1}} })
	a.usageChats.bind("s", usageChat{chat: "s", agent: "codex", cwd: "/work/repo", model: "gpt-5"})
	a.recordUsage("s", mustChat(t, a, "s"), &as.Usage{InputTokens: 1_000_000})
	out, err := (&UsageAPI{app: a}).CSV(usage.Query{})
	if err != nil || !strings.Contains(out, "codex,gpt-5,,1,1000000,0,0,0,0.000000,1.000000") {
		t.Errorf("csv = %q %v", out, err)
	}
}

// A turn the agent split by model counts each model's share under it, and
// the turn once.
func TestRecordUsageSplitsByModel(t *testing.T) {
	a := usageApp(t, func(*settings.Usage) {})
	a.usageChats.bind("s", usageChat{chat: "s", agent: "claude", cwd: "/work/repo", model: "opus"})
	a.recordUsage("s", mustChat(t, a, "s"), &as.Usage{InputTokens: 30, CostUSD: 0.6, Model: "opus", Models: []as.ModelUsage{
		{Model: "opus", InputTokens: 20, CostUSD: 0.5}, {Model: "haiku", InputTokens: 10, CostUSD: 0.1},
	}})
	sum := (&UsageAPI{app: a}).Summary(usage.Query{}).Summary
	if len(sum.Models) != 2 || sum.Models[1].Key != "haiku" || sum.Models[1].Totals.InputTokens != 10 || sum.Today.Turns != 1 {
		t.Errorf("models %+v, turns %d", sum.Models, sum.Today.Turns)
	}
}

func mustChat(t *testing.T, a *App, id string) usageChat {
	t.Helper()
	c, ok := a.usageChats.get(id)
	if !ok {
		t.Fatalf("chat %s not bound", id)
	}
	return c
}

// A defined agent's turn limit and daily budget pause it whatever
// pauseOverBudget says, leave other agents running, and Continue anyway
// lifts the budget (not the turn limit).
func TestAgentLimits(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	reviewer := &as.Profile{Agent: "reviewer", MaxTurns: 2, DailyUSD: 1}
	a.usageChats.bind("r1", usageChat{chat: "r1", agent: "reviewer", cwd: "/work/repo", profile: reviewer})
	a.usageChats.bind("w1", usageChat{chat: "w1", agent: "writer", cwd: "/work/repo", profile: &as.Profile{Agent: "writer", DailyUSD: 1}})
	a.usageChats.bind("c1", usageChat{chat: "c1", agent: "claude", cwd: "/work/repo"})
	a.recordUsage("r1", mustChat(t, a, "r1"), &as.Usage{InputTokens: 1, OutputTokens: 1, CostUSD: 0.6})
	if err := a.usageGate("r1"); err != nil {
		t.Fatalf("under the limits: %v", err)
	}
	a.recordUsage("r1", mustChat(t, a, "r1"), &as.Usage{InputTokens: 1, OutputTokens: 1, CostUSD: 0.6})
	err := a.usageGate("r1")
	if err == nil || !strings.Contains(err.Error(), "reached reviewer's limit of 2 turns") {
		t.Fatalf("turn limit: %v", err)
	}
	// A new chat of the same agent starts from 0 turns, but the agent's
	// budget is spent.
	a.usageChats.bind("r2", usageChat{chat: "r2", agent: "reviewer", cwd: "/work/repo", profile: reviewer})
	err = a.usageGate("r2")
	if err == nil || !strings.Contains(err.Error(), "reviewer's daily budget of $1.00 is spent ($1.20)") || !strings.Contains(err.Error(), "daily-usd") {
		t.Fatalf("agent budget: %v", err)
	}
	if err := a.usageGate("w1"); err != nil {
		t.Errorf("another agent is paused: %v", err)
	}
	if err := a.usageGate("c1"); err != nil {
		t.Errorf("a plain chat is paused: %v", err)
	}
	if err := a.budgetPause("", "claude"); err != nil {
		t.Errorf("budgetPause for a native agent: %v", err)
	}
	api := &UsageAPI{app: a}
	st := api.Budget("r2")
	if len(st.Alerts) != 1 || st.Alerts[0].Scope != usage.ScopeAgent {
		t.Fatalf("the warning shows the agent budget: %+v", st)
	}
	if err := api.Override("r2"); err != nil {
		t.Fatal(err)
	}
	if err := a.usageGate("r2"); err != nil {
		t.Errorf("Continue anyway did not lift the agent budget: %v", err)
	}
	if err := a.usageGate("r1"); err == nil {
		t.Error("Continue anyway lifted the turn limit")
	}
}

// max-turns counts every turn_end as it is emitted: turns that report no
// usage (an error, a cancel) count too, and the gate after a turn sees it
// before its usage is written; a resumed chat starts from its stored turns.
func TestTurnLimitCountsEveryTurn(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	p := &as.Profile{Agent: "reviewer", MaxTurns: 2}
	a.usageChats.bind("r1", usageChat{chat: "r1", agent: "reviewer", cwd: "/work/repo", profile: p})
	a.observeUsage(as.Event{SessionID: "r1", Kind: as.KindTurnEnd, StopReason: as.StopCancelled})
	if err := a.usageGate("r1"); err != nil {
		t.Fatalf("one turn of two: %v", err)
	}
	// Its usage arrives, but is written later (a goroutine): not yet here.
	a.observeUsage(as.Event{SessionID: "r1", Kind: as.KindTurnEnd, StopReason: as.StopEndTurn})
	if err := a.usageGate("r1"); err == nil || !strings.Contains(err.Error(), "limit of 2 turns") {
		t.Fatalf("second turn without usage: %v", err)
	}
	// Recorded usage of those turns does not count them twice.
	b := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	b.usageChats.bind("r2", usageChat{chat: "r2", agent: "reviewer", cwd: "/work/repo", profile: p})
	b.recordUsage("r2", mustChat(t, b, "r2"), &as.Usage{InputTokens: 1})
	b.observeUsage(as.Event{SessionID: "r2", Kind: as.KindTurnEnd})
	if err := b.usageGate("r2"); err != nil {
		t.Fatalf("one turn with usage counted twice: %v", err)
	}
	// A resumed chat (a new session id) starts from what usage.json holds.
	c := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	c.usageChats.bind("old", usageChat{chat: "r3", agent: "reviewer", cwd: "/work/repo", profile: p})
	c.recordUsage("old", mustChat(t, c, "old"), &as.Usage{InputTokens: 1})
	restarted := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	restarted.usage = c.usage
	restarted.usageChats.bind("new", usageChat{chat: "r3", agent: "reviewer", cwd: "/work/repo", profile: p, turnsBefore: c.usage.Turns("r3")})
	restarted.observeUsage(as.Event{SessionID: "new", Kind: as.KindTurnEnd, StopReason: as.StopCancelled})
	if err := restarted.usageGate("new"); err == nil {
		t.Fatal("a resumed chat forgot its stored turn")
	}
}

// A queued task of a defined agent whose daily budget is spent does not
// start, with pauseOverBudget off: the profile is read from its file.
func TestBudgetPauseReadsTheAgentsProfile(t *testing.T) {
	a := usageApp(t, func(u *settings.Usage) { u.PauseOverBudget = false })
	dir := filepath.Join(a.configDir, "agents")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "reviewer.md"), []byte("---\ndaily-tokens: 10\n---\nReview.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := a.definedProfile("reviewer"); p == nil || p.DailyTokens != 10 || p.Agent != "reviewer" {
		t.Fatalf("definedProfile = %+v", p)
	}
	if err := a.budgetPause("", "reviewer"); err != nil {
		t.Fatalf("nothing spent yet: %v", err)
	}
	a.usageChats.bind("r", usageChat{chat: "r", agent: "reviewer", cwd: "/work/repo"})
	a.recordUsage("r", mustChat(t, a, "r"), &as.Usage{InputTokens: 20, OutputTokens: 1})
	if err := a.budgetPause("", "reviewer"); err == nil || !strings.Contains(err.Error(), "reviewer's daily budget of 10 tokens") {
		t.Errorf("budgetPause = %v", err)
	}
	if err := a.budgetPause("", "writer"); err != nil {
		t.Errorf("another agent: %v", err)
	}
}

// The turn_end that reaches a defined agent's max-turns is counted before
// anything it sets off can start a turn: a notice waiting for the chat is
// delivered on its own goroutine as soon as observeChat sees the end, and
// must meet the limit. Before the order was fixed, the scheduler sometimes
// ran that goroutine first and the chat got one turn too many, so the end
// is repeated.
func TestTurnLimitIsCountedBeforeANoticeCanStartATurn(t *testing.T) {
	f := newFamily(t)
	f.openUsage()
	t.Cleanup(f.closeUsage)
	p := &as.Profile{Agent: "reviewer", MaxTurns: 1}
	for i := 0; i < 50; i++ {
		// A fresh chat each round (turns are counted per chat), working on
		// its first turn with a notice from its child waiting.
		f.usageChats.bind(f.parent, usageChat{chat: fmt.Sprintf("p%d", i), agent: "reviewer", cwd: "/x", profile: p})
		f.orch.Prompted(f.parent)
		f.notices.Add(f.parent, orchestrate.Notice{Child: f.child, State: agenttask.Finished})
		f.agentEvent(as.Event{SessionID: f.parent, Kind: as.KindTurnEnd, StopReason: as.StopEndTurn})

		var problem string
		for j := 0; j < 500 && problem == ""; j++ {
			if v, ok := f.noticeProblems.Load(f.parent); ok {
				problem = v.(string)
			} else {
				time.Sleep(10 * time.Millisecond)
			}
		}
		if !strings.Contains(problem, "limit of 1 turn") {
			t.Fatalf("round %d: the notice was not refused by the limit (problem %q, prompts %q)", i, problem, f.driver.got(f.parent))
		}
		f.noticeProblems.Delete(f.parent)
	}
	if got := f.driver.got(f.parent); len(got) != 0 {
		t.Fatalf("the chat got a turn past its limit: %q", got)
	}
}
