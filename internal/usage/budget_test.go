package usage

import (
	"testing"

	as "flint/internal/agentsession"
)

func TestFireOncePerThresholdPerDay(t *testing.T) {
	s, c, path := newStore(t, "2026-11-01 10:00")
	limits := Limits{DailyUSD: 1, DailyTokens: 1000}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "", turn(100, 10, 0.6))))
	if got, _ := s.Fire(limits, "", nil); len(got) != 0 {
		t.Fatalf("under budget, got %+v", got)
	}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "", turn(100, 10, 0.6))))
	got, err := s.Fire(limits, "", nil)
	must(t, err)
	if len(got) != 1 || got[0].Scope != ScopeDay || got[0].Kind != KindUSD || got[0].Key != "2026-11-01" || !near(got[0].Spent, 1.2) {
		t.Fatalf("crossing the daily budget: %+v", got)
	}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "", turn(1000, 0, 0.1))))
	got, _ = s.Fire(limits, "", nil)
	if len(got) != 1 || got[0].Kind != KindTokens {
		t.Fatalf("the token budget is its own threshold, the money one does not repeat: %+v", got)
	}
	reopened := openAt(t, path, c, 90)
	if got, _ := reopened.Fire(limits, "", nil); len(got) != 0 {
		t.Errorf("fired again after a restart: %+v", got)
	}
	if got, _ := reopened.Fire(Limits{DailyUSD: 1.2}, "", nil); len(got) != 1 {
		t.Errorf("a new threshold should fire: %+v", got)
	}
	c.t = day("2026-11-02 08:00")
	must(t, reopened.Add(entry("c1", "/p", "claude", "opus", "", turn(1, 1, 2))))
	if got, _ := reopened.Fire(limits, "", nil); len(got) != 1 || got[0].Key != "2026-11-02" {
		t.Errorf("next day: %+v", got)
	}
}

func TestTaskBudgetAndEstimates(t *testing.T) {
	s, c, _ := newStore(t, "2026-10-30 10:00")
	prices := Prices{"gpt-5": {In: 1, Out: 1}}
	limits := Limits{TaskUSD: 2}
	must(t, s.Add(entry("c1", "/p", "codex", "gpt-5", "t1", turn(1_500_000, 0, 0))))
	c.t = day("2026-11-01 10:00")
	must(t, s.Add(entry("c1", "/p", "codex", "gpt-5", "t1", turn(600_000, 0, 0))))
	must(t, s.Add(entry("c9", "/p", "codex", "gpt-5", "t2", turn(5_000_000, 0, 0))))
	if got, _ := s.Fire(limits, "t1", nil); len(got) != 0 {
		t.Errorf("without a price, codex tokens cost nothing known: %+v", got)
	}
	got, _ := s.Fire(limits, "t1", prices)
	if len(got) != 1 || got[0].Scope != ScopeTask || got[0].Key != "t1" || !got[0].Estimated || !near(got[0].Spent, 2.1) {
		t.Errorf("task budget over days, from estimates: %+v", got)
	}
}

func TestOverrideUnblocksForAnotherBudget(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	limits := Limits{DailyTokens: 10, TaskTokens: 10}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "t1", turn(20, 0, 0))))
	if b := s.Blocked(limits, "t1", nil); len(b) != 2 {
		t.Fatalf("blocked = %+v", b)
	}
	must(t, s.Override(limits, "t1", nil))
	if b := s.Blocked(limits, "t1", nil); len(b) != 0 {
		t.Errorf("after override: %+v", b)
	}
	if o := s.Over(limits, "t1", nil); len(o) != 2 || !o[0].Overridden {
		t.Errorf("still over, marked overridden: %+v", o)
	}
	// Continue anyway lasts for another budget's worth (20 → 30 tokens).
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "t1", turn(5, 0, 0))))
	if b := s.Blocked(limits, "t1", nil); len(b) != 0 {
		t.Errorf("within the extra budget: %+v", b)
	}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "t1", turn(5, 0, 0))))
	if b := s.Blocked(limits, "t1", nil); len(b) != 2 {
		t.Errorf("the task override must run out after another budget: %+v", b)
	}
	// A changed limit is a new threshold: an old override doesn't cover it.
	must(t, s.Override(limits, "t1", nil))
	if b := s.Blocked(Limits{TaskTokens: 25}, "t1", nil); len(b) != 1 {
		t.Errorf("a new limit re-arms the pause: %+v", b)
	}
}

func TestLiveOverridesSurviveTheAlertCap(t *testing.T) {
	s, _, path := newStore(t, "2026-11-01 10:00")
	limits := Limits{TaskTokens: 10}
	must(t, s.Add(entry("c1", "/p", "claude", "opus", "t1", turn(20, 0, 0))))
	must(t, s.Override(limits, "t1", nil))
	for i := range maxAlerts + 50 {
		s.mu.Lock()
		s.f.Alerts = append(s.f.Alerts, "task/x"+string(rune('a'+i%26))+"/tokens/"+string(rune('0'+i%10)))
		s.mu.Unlock()
	}
	must(t, s.Flush())
	reopened := openAt(t, path, &clock{day("2026-11-01 11:00")}, 90)
	if b := reopened.Blocked(limits, "t1", nil); len(b) != 0 {
		t.Errorf("a live override was evicted: %+v", b)
	}
}

func TestTokenBudgetsLeaveOutCacheReadsUnlessAsked(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	big := FromEvent(&as.Usage{InputTokens: 100_000, CacheReadTokens: 95_000, OutputTokens: 1000})
	must(t, s.Add(entry("c", "/p", "claude", "opus", "", big)))
	if o := s.Over(Limits{DailyTokens: 10_000}, "", nil); len(o) != 0 {
		t.Errorf("6000 fresh tokens are under 10k: %+v", o)
	}
	o := s.Over(Limits{DailyTokens: 10_000, CountCacheReads: true}, "", nil)
	if len(o) != 1 || o[0].Spent != 101_000 {
		t.Errorf("with cache reads counted: %+v", o)
	}
}

// A defined agent's own budget counts only today's rows of that agent,
// fires once, is overridden for that agent and day, and is pruned with the
// day.
func TestAgentBudget(t *testing.T) {
	s, c, _ := newStore(t, "2026-11-01 10:00")
	limits := Limits{}.ForAgent("reviewer", 1, 0)
	must(t, s.Add(entry("c1", "/p", "reviewer", "opus", "", turn(10, 10, 0.7))))
	must(t, s.Add(entry("c2", "/p", "claude", "opus", "", turn(10, 10, 5))))
	if got := s.Over(limits, "", nil); len(got) != 0 {
		t.Fatalf("other agents' spending counted: %+v", got)
	}
	must(t, s.Add(entry("c1", "/p", "reviewer", "opus", "", turn(10, 10, 0.4))))
	got, err := s.Fire(limits, "", nil)
	must(t, err)
	if len(got) != 1 || got[0].Scope != ScopeAgent || got[0].Key != "2026-11-01/reviewer" || !near(got[0].Spent, 1.1) {
		t.Fatalf("agent budget: %+v", got)
	}
	if again, _ := s.Fire(limits, "", nil); len(again) != 0 {
		t.Errorf("fired twice: %+v", again)
	}
	if b := s.Blocked(Limits{}.ForAgent("writer", 1, 0), "", nil); len(b) != 0 {
		t.Errorf("another agent is blocked: %+v", b)
	}
	must(t, s.Override(limits, "", nil))
	if b := s.Blocked(limits, "", nil); len(b) != 0 {
		t.Errorf("overridden budget still blocks: %+v", b)
	}
	if tok := s.Over(Limits{}.ForAgent("reviewer", 0, 40), "", nil); len(tok) != 1 || tok[0].Kind != KindTokens {
		t.Errorf("token budget: %+v", tok)
	}
	// The next day starts from zero; the old override and alert are pruned
	// once the day leaves the retention.
	c.t = day("2026-11-02 10:00")
	if b := s.Blocked(limits, "", nil); len(b) != 0 {
		t.Errorf("yesterday's spending blocks today: %+v", b)
	}
	f := s.prune(s.f, "2027-06-01")
	if len(f.Overrides) != 0 || len(f.Alerts) != 0 {
		t.Errorf("not pruned: %+v %+v", f.Overrides, f.Alerts)
	}
}

func TestTurns(t *testing.T) {
	s, c, path := newStore(t, "2026-11-01 10:00")
	must(t, s.Add(entry("c1", "/p", "reviewer", "opus", "", turn(1, 1, 0))))
	must(t, s.Add(entry("c1", "/p", "reviewer", "opus", "", turn(1, 1, 0))))
	must(t, s.Add(entry("c2", "/p", "reviewer", "opus", "", turn(1, 1, 0))))
	c.t = day("2026-11-02 10:00")
	must(t, s.Add(entry("c1", "/p", "reviewer", "sonnet", "", turn(1, 1, 0))))
	if n := s.Turns("c1"); n != 3 {
		t.Errorf("Turns(c1) = %d, want 3 over days and models", n)
	}
	must(t, s.Flush())
	if n := openAt(t, path, c, 90).Turns("c1"); n != 3 {
		t.Errorf("after a restart Turns = %d", n)
	}
	if n := s.Turns(""); n != 0 {
		t.Errorf("Turns of no chat = %d", n)
	}
}
