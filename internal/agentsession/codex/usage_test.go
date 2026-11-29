package codex

import (
	"context"
	"testing"
	"time"

	"flint/internal/agentsession"
)

// A resumed thread's first usage total covers its whole history: the turn
// must count only what it used (the calls reported as "last" within it).
func TestResumedThreadCountsOnlyTheTurn(t *testing.T) {
	h := newHarness(t, "resume_usage.jsonl", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := h.d.Resume(ctx, h.cwd, "thr-old", h.rec.sink)
	if err != nil {
		t.Fatalf("Resume: %v", err)
	}
	if stop, err := h.prompt(t, info.ID, "go on"); err != nil || stop != agentsession.StopEndTurn {
		t.Fatalf("turn: stop=%q err=%v", stop, err)
	}
	usage := h.rec.ofKind(agentsession.KindUsage)
	if len(usage) != 1 {
		t.Fatalf("usage events = %d", len(usage))
	}
	u := usage[0].Usage
	if u.InputTokens != 2500 || u.OutputTokens != 50 || u.CacheReadTokens != 2200 {
		t.Fatalf("turn usage = %+v, want the two calls of this turn only (2500 in incl. 2200 cached, 50 out)", u)
	}
	if u.ContextTokens != 1300 {
		t.Fatalf("context = %+v", u)
	}
}

func TestTurnUsageSplitsCachedInput(t *testing.T) {
	s := newSession("/", func(agentsession.Event) {})
	s.usage, s.usageKnown = tokenBreakdown{InputTokens: 100, CachedInputTokens: 60, OutputTokens: 5}, true
	tr := &turn{usageBase: s.usage, lastTotal: s.usage, baseKnown: true}
	s.turn = tr
	s.onTokenUsage(tokenBreakdown{InputTokens: 300, CachedInputTokens: 200, CacheWriteInputTokens: 10, OutputTokens: 9},
		tokenBreakdown{InputTokens: 200, CachedInputTokens: 140, CacheWriteInputTokens: 10, OutputTokens: 4}, 1000)
	u := s.turnUsage(tr)
	if u.InputTokens != 200 || u.CacheReadTokens != 140 || u.CacheWriteTokens != 10 || u.OutputTokens != 4 {
		t.Fatalf("turn usage = %+v", u)
	}
}

// callSums adds the usage_call increments of evs and returns them with the
// turn totals (KindUsage events), in order.
func callSums(evs []agentsession.Event) (calls [][4]int, totals [][4]int) {
	var cur [4]int
	for _, ev := range evs {
		switch ev.Kind {
		case agentsession.KindUsageCall:
			u := ev.Usage
			cur[0] += u.InputTokens
			cur[1] += u.OutputTokens
			cur[2] += u.CacheReadTokens
			cur[3] += u.CacheWriteTokens
		case agentsession.KindUsage:
			u := ev.Usage
			totals = append(totals, [4]int{u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens})
			calls = append(calls, cur)
			cur = [4]int{}
		case agentsession.KindTurnEnd:
			if cur != ([4]int{}) { // a turn without totals: its calls are left over
				calls, totals = append(calls, cur), append(totals, [4]int{})
				cur = [4]int{}
			}
		}
	}
	return calls, totals
}

// A turn's increments add up to what its totals report, and the totals come
// before the turn's end.
func TestCallIncrementsAddUpToTheTurnTotals(t *testing.T) {
	h := newHarness(t, "text_two_turns.jsonl", map[string]string{"a.txt": "hello\n"})
	info := h.start(t)
	for _, text := range []string{"Reply with exactly the word: pong", "edit a.txt"} {
		if _, err := h.prompt(t, info.ID, text); err != nil {
			t.Fatal(err)
		}
	}
	evs := h.rec.all()
	calls, totals := callSums(evs)
	if len(totals) != 2 {
		t.Fatalf("%d turn totals", len(totals))
	}
	for i := range totals {
		if calls[i] != totals[i] || calls[i][0] == 0 {
			t.Errorf("turn %d: calls add up to %v, totals %v", i+1, calls[i], totals[i])
		}
	}
	if n := len(h.rec.ofKind(agentsession.KindUsageCall)); n < 3 {
		t.Errorf("%d increments over two turns, want one per token_count event", n)
	}
	lastUsage, lastEnd := -1, -1
	for i, ev := range evs {
		switch ev.Kind {
		case agentsession.KindUsage:
			lastUsage = i
		case agentsession.KindTurnEnd:
			if lastUsage < lastEnd || lastUsage < 0 {
				t.Errorf("turn_end at %d has no usage before it", i)
			}
			lastEnd = i
		}
	}
}

// After a resume the first total covers the whole history: the first
// increment is the last call only, and the turn's still add up.
func TestResumedTurnEmitsOnlyItsCalls(t *testing.T) {
	h := newHarness(t, "resume_usage.jsonl", nil)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	info, err := h.d.Resume(ctx, h.cwd, "thr-old", h.rec.sink)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.prompt(t, info.ID, "go on"); err != nil {
		t.Fatal(err)
	}
	var calls []*agentsession.Usage
	for _, ev := range h.rec.ofKind(agentsession.KindUsageCall) {
		calls = append(calls, ev.Usage)
	}
	if len(calls) != 2 || calls[0].InputTokens != 1200 || calls[1].InputTokens != 1300 {
		t.Fatalf("increments = %+v, want the first call's last (1200 in) and the second's difference (1300 in)", calls)
	}
	sums, totals := callSums(h.rec.all())
	if len(totals) != 1 || sums[0] != totals[0] {
		t.Errorf("calls %v, totals %v", sums, totals)
	}
}
