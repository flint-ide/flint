package claude

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"flint/internal/agentsession"
)

func TestUsageContextFromLastIteration(t *testing.T) {
	line := `{"type":"result","subtype":"success","total_cost_usd":0.1,
	 "usage":{"input_tokens":30,"cache_creation_input_tokens":100,"cache_read_input_tokens":900,"output_tokens":50,
	  "iterations":[{"input_tokens":10,"cache_creation_input_tokens":100,"cache_read_input_tokens":0},
	                {"input_tokens":20,"cache_creation_input_tokens":0,"cache_read_input_tokens":900}]},
	 "modelUsage":{"main":{"costUSD":0.1,"contextWindow":200000},"sub":{"contextWindow":100000}}}`
	var r resultMsg
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatal(err)
	}
	u := (&translator{}).usage(&r)
	if u == nil {
		t.Fatal("no usage")
	}
	if u.InputTokens != 1030 || u.OutputTokens != 50 {
		t.Errorf("tokens = %+v", u)
	}
	if u.CacheReadTokens != 900 || u.CacheWriteTokens != 100 {
		t.Errorf("cache tokens = %+v", u)
	}
	if u.ContextTokens != 920 || u.ContextWindow != 200000 {
		t.Errorf("context = %+v (want last iteration 920 of 200000)", u)
	}
}

func TestUsageContextFallsBackToTurnInput(t *testing.T) {
	var r resultMsg
	line := `{"type":"result","usage":{"input_tokens":5,"cache_read_input_tokens":95,"output_tokens":1}}`
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatal(err)
	}
	u := (&translator{}).usage(&r)
	if u.ContextTokens != 100 || u.ContextWindow != 0 {
		t.Errorf("context = %+v", u)
	}
}

func result(t *testing.T, line string) *resultMsg {
	t.Helper()
	var r resultMsg
	if err := json.Unmarshal([]byte(line), &r); err != nil {
		t.Fatal(err)
	}
	return &r
}

// After --resume the first total_cost_usd may include earlier runs: without a
// per-turn figure that turn's cost is unknown (tokens only), never the total.
func TestResumedFirstTotalIsNotTheTurnCost(t *testing.T) {
	tr := newTranslator(true)
	u := tr.usage(result(t, `{"total_cost_usd":12.5,"usage":{"input_tokens":10,"output_tokens":5}}`))
	if u.CostUSD != 0 || u.InputTokens != 10 {
		t.Errorf("first result after resume: %+v", u)
	}
	u = tr.usage(result(t, `{"total_cost_usd":12.75,"usage":{"input_tokens":10,"output_tokens":5}}`))
	if u.CostUSD < 0.2499 || u.CostUSD > 0.2501 {
		t.Errorf("second result: cost %v, want the difference 0.25", u.CostUSD)
	}
	fresh := newTranslator(false)
	if u := fresh.usage(result(t, `{"total_cost_usd":0.3,"usage":{"input_tokens":1}}`)); u.CostUSD != 0.3 {
		t.Errorf("a new session's first total is its first turn: %+v", u)
	}
	since := newTranslator(true)
	u = since.usage(result(t, `{"total_cost_usd":9,"usage":{"input_tokens":1},"model_usage_since_last_result":{"m":{"costUSD":0.1}}}`))
	if u.CostUSD != 0.1 {
		t.Errorf("a per-turn figure is exact even after resume: %+v", u)
	}
}

func TestTurnSplitByModel(t *testing.T) {
	r := result(t, `{"total_cost_usd":1,"usage":{"input_tokens":30,"output_tokens":20},"model_usage_since_last_result":{
		"claude-haiku":{"inputTokens":5,"outputTokens":5,"cacheReadInputTokens":100,"cacheCreationInputTokens":0,"costUSD":0.01},
		"claude-opus":{"inputTokens":10,"outputTokens":15,"cacheReadInputTokens":1000,"cacheCreationInputTokens":50,"costUSD":0.5}}}`)
	tr := newTranslator(false)
	u := tr.usage(r)
	if len(u.Models) != 2 || u.Models[0].Model != "claude-opus" {
		t.Fatalf("models = %+v", u.Models)
	}
	m := u.Models[0]
	if m.InputTokens != 1060 || m.CacheReadTokens != 1000 || m.CacheWriteTokens != 50 || m.OutputTokens != 15 || m.CostUSD != 0.5 {
		t.Errorf("opus part = %+v", m)
	}
	plain := newTranslator(false)
	if one := plain.usage(result(t, `{"total_cost_usd":1,"usage":{"input_tokens":3}}`)); one.Models != nil {
		t.Errorf("no per-turn split without model_usage_since_last_result: %+v", one.Models)
	}
}

// replay runs the lines of a recorded stdout through a session's translator
// and returns the events it emitted. A result line gets a running turn, as
// Prompt would have made one.
func replay(t *testing.T, lines [][]byte) []agentsession.Event {
	t.Helper()
	var mu sync.Mutex
	var got []agentsession.Event
	s := &session{
		id: "s", events: newEventQueue(func(ev agentsession.Event) { mu.Lock(); got = append(got, ev); mu.Unlock() }),
		perms: map[string]*pendingPerm{}, ctlWait: map[string]chan controlResponseBody{}, tr: newTranslator(false),
	}
	for _, line := range lines {
		var m inbound
		if json.Unmarshal(line, &m) != nil || m.Type == msgControlReq || m.Type == msgControlResp {
			continue
		}
		if m.Type == msgResult {
			s.mu.Lock()
			s.turn = &turn{done: make(chan struct{})}
			s.mu.Unlock()
		}
		s.handleLine(line)
	}
	s.events.close()
	<-s.events.drained()
	mu.Lock()
	defer mu.Unlock()
	return got
}

func outLines(t *testing.T, name string) [][]byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return bytes.Split(bytes.TrimSpace(data), []byte("\n"))
}

type tokens struct{ in, out, read, write int }

func (k *tokens) add(u *agentsession.Usage) {
	k.in += u.InputTokens
	k.out += u.OutputTokens
	k.read += u.CacheReadTokens
	k.write += u.CacheWriteTokens
}

// The increments of every recorded turn add up to the figures of its result;
// calls are never counted twice although a message is seen several times.
func TestCallIncrementsAddUpToEachResult(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("testdata", "*.out.jsonl"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no transcripts: %v", err)
	}
	for _, f := range files {
		name := filepath.Base(f)
		var calls tokens
		turns := 0
		for _, ev := range replay(t, outLines(t, name)) {
			switch ev.Kind {
			case agentsession.KindUsageCall:
				if ev.Usage.CostUSD != 0 || ev.Usage.InputTokens < 0 || ev.Usage.OutputTokens < 0 {
					t.Fatalf("%s: increment %+v", name, ev.Usage)
				}
				calls.add(ev.Usage)
			case agentsession.KindUsage:
				u := ev.Usage
				want := tokens{u.InputTokens, u.OutputTokens, u.CacheReadTokens, u.CacheWriteTokens}
				if want == (tokens{}) {
					calls = tokens{} // an interrupted turn's result: all zeros (see the test below)
					continue
				}
				turns++
				if calls != want {
					t.Errorf("%s: calls add up to %+v, the result says %+v", name, calls, want)
				}
				calls = tokens{}
			}
		}
		t.Logf("%s: %d turns checked", name, turns)
	}
}

// The model call cut by Stop was billed, but the result that follows reports
// zero: only the calls know what it spent.
func TestInterruptedCallIsCounted(t *testing.T) {
	evs := replay(t, outLines(t, "interrupt.out.jsonl"))
	var calls tokens
	for _, ev := range evs {
		if ev.Kind == agentsession.KindUsage {
			break
		}
		if ev.Kind == agentsession.KindUsageCall {
			calls.add(ev.Usage)
			if ev.Usage.Model != "claude-haiku-5-5" {
				t.Errorf("model = %q", ev.Usage.Model)
			}
		}
	}
	if want := (tokens{in: 2 + 5154 + 27781, out: 1, read: 27781, write: 5154}); calls != want {
		t.Errorf("interrupted turn calls = %+v, want %+v", calls, want)
	}
	var result *agentsession.Usage
	for _, ev := range evs {
		if ev.Kind == agentsession.KindUsage {
			result = ev.Usage
			break
		}
	}
	if result == nil || result.InputTokens != 0 || result.OutputTokens != 0 {
		t.Errorf("result usage = %+v, want zeros", result)
	}
}

func TestObserveCallDedupesSightingsAndCountsSubagents(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_start","message":{"id":"m1","model":"main","usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":1}}}}`),
		[]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"main","content":[],"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":1}}}`),
		[]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"main","content":[],"usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":1}}}`),
		[]byte(`{"type":"stream_event","parent_tool_use_id":null,"event":{"type":"message_delta","usage":{"input_tokens":10,"cache_read_input_tokens":90,"output_tokens":40}}}`),
		[]byte(`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"id":"sub1","model":"other","content":[],"usage":{"input_tokens":5,"cache_creation_input_tokens":7,"output_tokens":3}}}`),
	}
	var got []agentsession.Usage
	for _, ev := range replay(t, lines) {
		if ev.Kind != agentsession.KindUsageCall {
			t.Fatalf("unexpected %s", ev.Kind)
		}
		got = append(got, *ev.Usage)
	}
	want := []agentsession.Usage{
		{InputTokens: 100, OutputTokens: 1, CacheReadTokens: 90, Model: "main"},
		{OutputTokens: 39, Model: "main"}, // message_delta names no model: the call's is kept
		{InputTokens: 12, OutputTokens: 3, CacheWriteTokens: 7, Model: "other"},
	}
	if len(got) != len(want) {
		t.Fatalf("increments = %+v, want %+v", got, want)
	}
	for i := range want {
		if got[i].InputTokens != want[i].InputTokens || got[i].OutputTokens != want[i].OutputTokens ||
			got[i].CacheReadTokens != want[i].CacheReadTokens || got[i].CacheWriteTokens != want[i].CacheWriteTokens || got[i].Model != want[i].Model {
			t.Errorf("increment %d = %+v, want %+v", i, got[i], want[i])
		}
	}
}

func TestCallMemoryIsCapped(t *testing.T) {
	s := &session{events: newEventQueue(func(agentsession.Event) {}), tr: newTranslator(false)}
	for i := range maxCalls + 10 {
		s.observeCall(fmt.Sprintf("m%d", i), "m", &apiUsage{InputTokens: 1})
	}
	if len(s.tr.calls) != maxCalls || len(s.tr.callOrder) != maxCalls {
		t.Errorf("remembered %d calls, want %d", len(s.tr.calls), maxCalls)
	}
	if _, ok := s.tr.calls["m0"]; ok {
		t.Error("the oldest call was kept")
	}
	s.tr.resetCalls()
	if len(s.tr.calls) != 0 {
		t.Error("a result must forget the turn's calls")
	}
	s.events.close()
}

func TestCacheWriteSplitByLifetime(t *testing.T) {
	lines := [][]byte{
		[]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"main","content":[],"usage":{"input_tokens":1,"cache_creation_input_tokens":300,"cache_read_input_tokens":10,"output_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}}}`),
		// Another sighting of the same call: nothing new, nothing emitted.
		[]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m1","model":"main","content":[],"usage":{"input_tokens":1,"cache_creation_input_tokens":300,"cache_read_input_tokens":10,"output_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}}}`),
		// A call without the split reports none.
		[]byte(`{"type":"assistant","parent_tool_use_id":null,"message":{"id":"m2","model":"main","content":[],"usage":{"input_tokens":1,"cache_creation_input_tokens":50,"output_tokens":1}}}`),
	}
	var got []agentsession.Usage
	for _, ev := range replay(t, lines) {
		got = append(got, *ev.Usage)
	}
	if len(got) != 2 || got[0].CacheWriteTokens != 300 || got[0].CacheWrite1hTokens != 200 || got[1].CacheWriteTokens != 50 || got[1].CacheWrite1hTokens != 0 {
		t.Errorf("increments = %+v", got)
	}
	r := result(t, `{"type":"result","usage":{"input_tokens":1,"cache_creation_input_tokens":300,"output_tokens":2,"cache_creation":{"ephemeral_5m_input_tokens":100,"ephemeral_1h_input_tokens":200}}}`)
	if u := (&translator{}).usage(r); u.CacheWriteTokens != 300 || u.CacheWrite1hTokens != 200 {
		t.Errorf("result usage = %+v", u)
	}
}
