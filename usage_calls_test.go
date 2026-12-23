package main

import (
	"sync"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/orchestrate"
	"flint/internal/settings"
	"flint/internal/usage"
)

// usageFake plays what a driver emits for one turn through agentEvent: the
// per-call usage as it streams, then (when the engine gets to it) the turn's
// totals, then the turn's end.
type usageFake struct {
	a   *App
	sid string
}

func (f usageFake) call(model string, in, out, read, write int) {
	f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindUsageCall, Usage: &as.Usage{
		InputTokens: in + read + write, OutputTokens: out, CacheReadTokens: read, CacheWriteTokens: write, Model: model,
	}})
}

func (f usageFake) totals(u *as.Usage) {
	f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindUsage, Usage: u})
	f.a.usageAnnounce.Wait()
}

func (f usageFake) end(stop string) {
	f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindTurnEnd, StopReason: stop})
	f.a.usageAnnounce.Wait()
}

// usageFakeApp binds a Claude chat "s" and counts what reaches the web view.
func usageFakeApp(t *testing.T, change func(*settings.Usage)) (usageFake, *[]string) {
	t.Helper()
	a := usageApp(t, change)
	a.orch = orchestrate.New()
	var mu sync.Mutex
	var emitted []string
	a.emitHook = func(name string, data ...any) {
		mu.Lock()
		defer mu.Unlock()
		if name == eventAgentEvent {
			if e, ok := data[0].(as.Event); ok {
				name += ":" + e.Kind
			}
		}
		emitted = append(emitted, name)
	}
	a.usageChats.bind("s", usageChat{chat: "s", agent: "claude", cwd: "/work/repo", model: "claude-haiku-5-5"})
	return usageFake{a: a, sid: "s"}, &emitted
}

func (f usageFake) today(t *testing.T) usage.Totals {
	t.Helper()
	return (&UsageAPI{app: f.a}).Summary(usage.Query{}).Summary.Today
}

const haikuCallCost = (2*0.10 + 1*0.5 + 27781*0.01 + 5154*0.125) / 1e6 // 2 fresh + 27781 read + 5154 written (5-minute rate, no split reported) in, 1 out

func near(a, b float64) bool { d := a - b; return d < 1e-9 && d > -1e-9 }

// A turn with the engine's totals: the calls are replaced by them, nothing
// is counted twice and the cost is the reported one.
func TestUsageEndingResult(t *testing.T) {
	f, emitted := usageFakeApp(t, func(*settings.Usage) {})
	f.call("claude-haiku-5-5", 2, 20, 27781, 5154)
	f.call("claude-haiku-5-5", 2, 30, 33000, 0)
	f.totals(&as.Usage{InputTokens: 2 + 27781 + 5154 + 2 + 33000, OutputTokens: 50, CacheReadTokens: 27781 + 33000, CacheWriteTokens: 5154, CostUSD: 0.04, Model: "claude-haiku-5-5"})
	f.end(as.StopEndTurn)
	got := f.today(t)
	if got.Tokens() != 2+27781+5154+2+33000+50 || got.Turns != 1 || got.CutTurns != 0 || !near(got.CostUSD, 0.04) || got.UnpricedInputTokens != 0 {
		t.Errorf("today = %+v", got)
	}
	for _, name := range *emitted {
		if name == eventAgentEvent+":"+as.KindUsageCall {
			t.Error("a usage_call reached the web view")
		}
	}
}

// A cancelled turn: the engine's result is all zeros, the calls stay and the
// cost is an estimate.
func TestUsageEndingCancel(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
	f.totals(&as.Usage{Model: "claude-haiku-5-5"})
	f.end(as.StopCancelled)
	got := f.today(t)
	if got.Tokens() != 2+27781+5154+1 || got.Turns != 1 || got.CutTurns != 1 || got.CostUSD != 0 || !near(got.EstimatedUSD, haikuCallCost) {
		t.Errorf("today = %+v, want the call's tokens and an estimate of %v", got, haikuCallCost)
	}
}

// A turn cut by a kill (the chat closed) or an error (no totals at all).
func TestUsageEndingKillAndError(t *testing.T) {
	t.Run("error", func(t *testing.T) {
		f, _ := usageFakeApp(t, func(*settings.Usage) {})
		f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
		f.end(as.StopError)
		if got := f.today(t); got.CutTurns != 1 || got.Tokens() != 2+27781+5154+1 || !near(got.EstimatedUSD, haikuCallCost) {
			t.Errorf("today = %+v", got)
		}
	})
	t.Run("kill", func(t *testing.T) {
		f, _ := usageFakeApp(t, func(*settings.Usage) {})
		f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
		f.a.forgetChat("s") // the session is gone: no turn_end, no totals
		f.a.usageAnnounce.Wait()
		if got := f.today(t); got.CutTurns != 1 || got.Tokens() != 2+27781+5154+1 {
			t.Errorf("today = %+v", got)
		}
	})
	t.Run("quit", func(t *testing.T) {
		f, _ := usageFakeApp(t, func(*settings.Usage) {})
		f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
		f.a.closeUsage()
		if got := f.today(t); got.CutTurns != 1 || got.Tokens() != 2+27781+5154+1 {
			t.Errorf("today = %+v", got)
		}
	})
}

// The spend of a cancelled turn counts for the budget, and the cut turn
// counts once for max-turns.
func TestCancelledTurnCountsForBudgetAndMaxTurns(t *testing.T) {
	f, _ := usageFakeApp(t, func(u *settings.Usage) { u.DailyBudgetTokens = 5000; u.PauseOverBudget = true })
	p := &as.Profile{Agent: "claude", MaxTurns: 2}
	f.a.usageChats.bind("s", usageChat{chat: "s", agent: "claude", cwd: "/work/repo", model: "claude-haiku-5-5", profile: p})
	if err := f.a.usageGate("s"); err != nil {
		t.Fatal(err)
	}
	f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
	f.totals(&as.Usage{})
	f.end(as.StopCancelled)
	if err := f.a.usageGate("s"); err == nil {
		t.Error("the tokens of a cancelled turn did not count for the daily budget")
	}
	if n := f.a.usageChats.turnCount("s", f.a.usage.Turns("s")); n != 1 {
		t.Errorf("the cut turn counts %d times for max-turns", n)
	}
}

func TestCancelledTurnSpendPausesOnMoney(t *testing.T) {
	f, _ := usageFakeApp(t, func(u *settings.Usage) { u.DailyBudgetUSD = 0.0005; u.PauseOverBudget = true })
	f.call("claude-haiku-5-5", 2, 1, 27781, 5154)
	f.totals(&as.Usage{})
	f.end(as.StopCancelled)
	if err := f.a.usageGate("s"); err == nil {
		t.Error("the estimated spend of a cancelled turn did not pause")
	}
}

// Prices of settings override the built-in table; a model nobody prices
// stays in tokens.
func TestEstimateUsesSettingsAndLeavesUnknownModelsUnpriced(t *testing.T) {
	f, _ := usageFakeApp(t, func(u *settings.Usage) {
		u.Prices = map[string]usage.Price{"claude-haiku-5-5": {In: 1000, Out: 1000}}
	})
	f.call("claude-haiku-5-5", 1000, 0, 0, 0)
	f.end(as.StopError)
	if got := f.today(t); !near(got.EstimatedUSD, 1) {
		t.Errorf("settings price not used: %+v", got)
	}
	g, _ := usageFakeApp(t, func(*settings.Usage) {})
	g.call("some-model", 1000, 5, 0, 0)
	g.end(as.StopError)
	sum := (&UsageAPI{app: g.a}).Summary(usage.Query{}).Summary
	if !sum.Unpriced || sum.Today.EstimatedUSD != 0 || sum.Today.Tokens() != 1005 {
		t.Errorf("unknown model: %+v", sum)
	}
}

// The chat waits for every number in an event's sequence: a gap delays what
// follows it, so a counted-only event still sends its number.
func TestUsageCallLeavesNoGapInTheChat(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	var got []as.Event
	f.a.emitHook = func(name string, data ...any) {
		if name == eventAgentEvent {
			got = append(got, data[0].(as.Event))
		}
	}
	f.a.agentEvent(as.Event{SessionID: "s", Seq: 1, Kind: as.KindMessageChunk, Text: "a"})
	f.a.agentEvent(as.Event{SessionID: "s", Seq: 2, Kind: as.KindUsageCall, Usage: &as.Usage{InputTokens: 5, Model: "claude-haiku-5-5"}})
	f.a.agentEvent(as.Event{SessionID: "s", Seq: 3, Kind: as.KindMessageChunk, Text: "b"})
	if len(got) != 3 || got[0].Seq != 1 || got[1].Seq != 2 || got[2].Seq != 3 || got[1].Kind != "" || got[1].Usage != nil {
		t.Errorf("the chat got %+v", got)
	}
}
