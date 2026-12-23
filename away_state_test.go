package main

import (
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/settings"
)

func TestAwayFromAChat(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	f.a.ctx = t.Context()
	left := time.Now()
	later := left.Add(5 * time.Minute)
	f.start()
	f.a.leaveChat("s", left)
	f.tool("1", as.ToolExecute, "Run: go test ./a", "go test ./a", "ok", false)
	f.tool("2", as.ToolExecute, "Run: go test ./a", "go test ./a", "--- FAIL: TestA (0.00s)\nFAIL", true)
	f.totals(&as.Usage{InputTokens: 10, OutputTokens: 5, CostUSD: 0.25})
	f.end(as.StopEndTurn)
	got := f.a.backAtChat(t.Context(), "s", later)
	if got == nil || got.Turns != 1 || got.Tests.Runs != 2 || !got.Tests.Failed || got.Tests.Names[0] != "TestA" || got.CostUSD != 0.25 || got.Tokens != 15 {
		t.Fatalf("%+v", got)
	}
	if f.a.backAtChat(t.Context(), "s", later) != nil {
		t.Error("told twice")
	}

	f.a.leaveChat("s", left)
	if got := f.a.backAtChat(t.Context(), "s", later); got != nil {
		t.Errorf("nothing happened: %+v", got)
	}
	f.a.leaveChat("s", left)
	f.a.forgetChat("s")
	if f.a.away.Get("s") != nil {
		t.Error("a chat that ended is kept")
	}
	f.a.leaveChat("nope", left)
	if f.a.away.Get("nope") != nil {
		t.Error("an unknown chat is remembered")
	}
}
