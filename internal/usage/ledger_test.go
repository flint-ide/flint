package usage

import (
	as "flint/internal/agentsession"
	"path/filepath"
	"testing"
	"time"
)

const (
	haiku  = "claude-haiku-5-5"
	sonnet = "claude-sonnet-5-5"
)

func call(in, out, read, write int64) Totals {
	return Totals{InputTokens: in, OutputTokens: out, CacheReadTokens: read, CacheWriteTokens: write}
}

func addCall(t *testing.T, s *Store, turn, model string, c Totals) {
	t.Helper()
	must(t, s.AddCall(turn, entry("chat", "/p", "claude", model, "", c)))
}

// totalsOf sums every row.
func totalsOf(s *Store) Totals {
	var sum Totals
	for _, r := range s.rows() {
		sum = sum.add(r.Totals)
	}
	return sum
}

func settle(t *testing.T, s *Store, turn, model string, tot Totals) bool {
	t.Helper()
	used, err := s.Settle(turn, []Entry{entry("chat", "/p", "claude", model, "", tot)})
	must(t, err)
	return used
}

func TestResultReplacesTheCallsWithoutDoubleCounting(t *testing.T) {
	complete := FromEvent(&as.Usage{InputTokens: 1000, OutputTokens: 70, CacheReadTokens: 800, CacheWriteTokens: 150, CostUSD: 0.02})
	tests := []struct {
		name   string
		totals Totals
	}{
		{"equal to the calls", complete},
		{"larger than the calls", FromEvent(&as.Usage{InputTokens: 1100, OutputTokens: 90, CacheReadTokens: 800, CacheWriteTokens: 150, CostUSD: 0.03})},
	}
	for _, tt := range tests {
		s, _, _ := newStore(t, "2026-11-01 10:00")
		addCall(t, s, "s1", haiku, call(600, 20, 500, 50))
		addCall(t, s, "s1", haiku, call(400, 50, 300, 100))
		if got := totalsOf(s); got.Tokens() != 1070 || got.Turns != 1 || got.CostUSD != 0 || got.UnpricedOutputTokens != 70 {
			t.Fatalf("%s: calls = %+v", tt.name, got)
		}
		if !settle(t, s, "s1", haiku, tt.totals) {
			t.Fatalf("%s: totals not used", tt.name)
		}
		got := totalsOf(s)
		want := tt.totals
		if got != want {
			t.Errorf("%s: rows %+v, want exactly the totals %+v", tt.name, got, want)
		}
		if got.UnpricedInputTokens != 0 || got.CutTurns != 0 || got.Turns != 1 {
			t.Errorf("%s: %+v", tt.name, got)
		}
		must(t, s.EndTurn("s1")) // after Settle: no-op
		if again := totalsOf(s); again != want {
			t.Errorf("%s: EndTurn after Settle changed %+v", tt.name, again)
		}
	}
}

func TestSeveralTurnsAndModelsDoNotDoubleCount(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	var want Totals
	for i := range 3 {
		addCall(t, s, "s1", haiku, call(100, 10, 50, 0))
		addCall(t, s, "s1", sonnet, call(200, 20, 100, 0))
		tot := Totals{InputTokens: 300, OutputTokens: 30, CacheReadTokens: 150, CostUSD: 0.01, Turns: 1}
		parts := []Entry{
			entry("chat", "/p", "claude", haiku, "", Totals{InputTokens: 100, OutputTokens: 10, CacheReadTokens: 50, CostUSD: 0.004, Turns: 1}),
			entry("chat", "/p", "claude", sonnet, "", Totals{InputTokens: 200, OutputTokens: 20, CacheReadTokens: 100, CostUSD: 0.006}),
		}
		if used, err := s.Settle("s1", parts); err != nil || !used {
			t.Fatalf("turn %d: used=%v err=%v", i, used, err)
		}
		want = want.add(tot)
	}
	got := totalsOf(s)
	if !near(got.CostUSD, want.CostUSD) {
		t.Errorf("cost %v, want %v", got.CostUSD, want.CostUSD)
	}
	got.CostUSD, want.CostUSD = 0, 0
	if got != want {
		t.Errorf("rows %+v, want %+v", got, want)
	}
	if n := s.Turns("chat"); n != 3 {
		t.Errorf("turns = %d", n)
	}
}

func TestSettleWithoutCallsAddsLikeBefore(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	tot := turn(100, 10, 0.5)
	if !settle(t, s, "s1", haiku, tot) {
		t.Fatal("not used")
	}
	if got := totalsOf(s); got != tot {
		t.Errorf("rows %+v, want %+v", got, tot)
	}
}

func TestCancelledTurnKeepsItsCallsAsAnEstimate(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(2+5154+27781, 1, 27781, 5154))
	// Claude Code's result of an interrupted turn: all zeros.
	if settle(t, s, "s1", haiku, FromEvent(&as.Usage{})) {
		t.Fatal("zero totals replaced the calls")
	}
	got := totalsOf(s)
	if got.Tokens() != 2+5154+27781+1 || got.CutTurns != 1 || got.Turns != 1 || got.CostUSD != 0 {
		t.Errorf("rows %+v", got)
	}
	sum := s.Summary(Query{}, nil)
	if !sum.Estimated || sum.Unpriced || sum.CutTurns != 1 || sum.Today.EstimatedUSD <= 0 {
		t.Errorf("summary: estimated=%v unpriced=%v cut=%d est=%v", sum.Estimated, sum.Unpriced, sum.CutTurns, sum.Today.EstimatedUSD)
	}
	want := (2*0.10 + 1*0.5 + 27781*0.01 + 5154*0.125) / 1e6 // no 5m/1h split reported: the 5-minute rate
	if !near(sum.Today.EstimatedUSD, want) {
		t.Errorf("estimate = %v, want %v", sum.Today.EstimatedUSD, want)
	}
}

func TestFailedTurnKeepsItsCalls(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	must(t, s.EndTurn("s1"))
	must(t, s.EndTurn("s1")) // twice: no-op
	got := totalsOf(s)
	if got.Tokens() != 110 || got.CutTurns != 1 || got.Turns != 1 {
		t.Errorf("rows %+v", got)
	}
	must(t, s.EndTurn("never-started"))
}

func TestKilledTurnSurvivesARestart(t *testing.T) {
	for _, closed := range []bool{false, true} {
		s, c, path := newStore(t, "2026-11-01 10:00")
		addCall(t, s, "s1", haiku, call(1000, 100, 900, 0))
		if closed {
			must(t, s.Close())
		} // else: the file was written by the last change (no debounce here), Flint is gone
		again := openAt(t, path, c, 90)
		got := totalsOf(again)
		if got.Tokens() != 1100 || got.UnpricedOutputTokens != 100 {
			t.Fatalf("closed=%v: rows after restart %+v", closed, got)
		}
		wantCut := 0
		if closed {
			wantCut = 1
		}
		if got.CutTurns != wantCut {
			t.Errorf("closed=%v: cut turns %d, want %d", closed, got.CutTurns, wantCut)
		}
		if sum := again.Summary(Query{}, nil); !sum.Estimated || sum.Today.EstimatedUSD <= 0 {
			t.Errorf("closed=%v: no estimate after restart: %+v", closed, sum.Today)
		}
	}
}

func TestCloseKeepsRunningTurnsAndLateTotalsAreNotLost(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	must(t, s.Close())
	// The agent's own end of turn after Close: nothing to close any more.
	must(t, s.EndTurn("s1"))
	if got := totalsOf(s); got.CutTurns != 1 {
		t.Errorf("rows %+v", got)
	}
}

func TestTurnAcrossMidnightIsSubtractedFromItsDay(t *testing.T) {
	s, c, _ := newStore(t, "2026-11-01 23:59")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	c.t = day("2026-11-02 00:01")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	settle(t, s, "s1", haiku, FromEvent(&as.Usage{InputTokens: 200, OutputTokens: 20, CostUSD: 0.01}))
	rows := s.rows()
	if len(rows) != 2 {
		t.Fatalf("rows = %+v", rows)
	}
	if r := rows[0]; r.Day != "2026-11-01" || r.Tokens() != 0 {
		t.Errorf("first day not emptied: %+v", r)
	}
	if r := rows[1]; r.Day != "2026-11-02" || r.Tokens() != 220 || r.Turns != 1 || r.UnpricedInputTokens != 0 {
		t.Errorf("second day: %+v", r)
	}
}

func TestSubtractionNeverGoesBelowZero(t *testing.T) {
	a := Totals{InputTokens: 5, Turns: 1, CostUSD: 0.1}
	b := Totals{InputTokens: 9, OutputTokens: 3, Turns: 2, CutTurns: 1, CostUSD: 1}
	if got := a.sub(b); got != (Totals{}) {
		t.Errorf("sub = %+v", got)
	}
}

func TestPerCallUsageIsWrittenAsItArrives(t *testing.T) {
	path := filepath.Join(t.TempDir(), "usage.json")
	s, err := Open(path, 90)
	must(t, err)
	s.flushDelay = 10 * time.Millisecond
	addCall(t, s, "s1", haiku, call(10, 1, 0, 0))
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if again, err := Open(path, 90); err == nil && totalsOf(again).Tokens() == 11 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("the call was not written by the debounced flush")
}

func TestResultAfterCloseDoesNotDoubleCount(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	must(t, s.Close())
	// A call after Close is not counted again (the turn is cut already).
	addCall(t, s, "s1", haiku, call(5, 5, 0, 0))
	if got := totalsOf(s); got.Tokens() != 110 || got.Turns != 1 || got.CutTurns != 1 {
		t.Fatalf("after Close and a late call: %+v", got)
	}
	// The result arrives late: it replaces the calls, the turn is no longer cut.
	tot := FromEvent(&as.Usage{InputTokens: 100, OutputTokens: 10, CostUSD: 0.01})
	if !settle(t, s, "s1", haiku, tot) {
		t.Fatal("totals not used")
	}
	if got := totalsOf(s); got != tot {
		t.Errorf("rows %+v, want exactly %+v", got, tot)
	}
	// And a second result or end finds nothing to change.
	must(t, s.EndTurn("s1"))
	if got := totalsOf(s); got != tot {
		t.Errorf("EndTurn changed %+v", got)
	}
}

func TestCutByCloseStaysCutWhenTheLateResultIsEmpty(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	must(t, s.Close())
	if settle(t, s, "s1", haiku, FromEvent(&as.Usage{})) {
		t.Fatal("zero totals replaced the calls")
	}
	if got := totalsOf(s); got.Tokens() != 110 || got.CutTurns != 1 {
		t.Errorf("rows %+v: cut counted twice or lost", got)
	}
}

func TestResultWithCostSettlesEvenWithFewerTokens(t *testing.T) {
	s, _, _ := newStore(t, "2026-11-01 10:00")
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	addCall(t, s, "s1", haiku, call(100, 10, 0, 0))
	tot := FromEvent(&as.Usage{InputTokens: 150, OutputTokens: 15, CostUSD: 0.02})
	if !settle(t, s, "s1", haiku, tot) {
		t.Fatal("a result with a reported cost was dropped")
	}
	if got := totalsOf(s); got != tot || got.CutTurns != 0 {
		t.Errorf("rows %+v, want %+v", got, tot)
	}
}
