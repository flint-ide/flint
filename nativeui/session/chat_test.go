package session

import (
	"encoding/json"
	"strings"
	"testing"

	as "flint/internal/agentsession"
)

func TestChatJSONAsTheWebUI(t *testing.T) {
	raw := `{"items":[{"type":"user","text":"hi","attachments":[{"path":"/p/a"}],"from":"codex"},{"type":"assistant","text":"yo"},` +
		`{"type":"tool","call":{"id":"t","status":"completed"}},{"type":"permission","request":{"id":"r","toolCall":{"id":"t"},"options":[]},"answer":null,"settled":true},` +
		`{"type":"end","stopReason":"end_turn","usage":{"inputTokens":1,"outputTokens":2,"costUsd":0.5}}],"plan":[],"busy":false,` +
		`"totals":{"inputTokens":1,"outputTokens":2,"costUsd":0.5,"contextTokens":0,"contextWindow":0}}`
	var c ChatState
	if err := json.Unmarshal([]byte(raw), &c); err != nil {
		t.Fatal(err)
	}
	if len(c.Items) != 5 || c.Items[0].From != "codex" || c.Items[3].Answer != nil || !c.Items[3].Settled || c.Items[4].Usage.OutputTokens != 2 {
		t.Fatalf("read %+v", c)
	}
	out, _ := json.Marshal(c)
	if string(out) != raw {
		t.Errorf("written\n%s\nwant\n%s", out, raw)
	}
	if out, _ := json.Marshal(ChatState{Items: []ChatItem{{Type: "user", Text: "x"}}}); string(out) != `{"items":[{"type":"user","text":"x","attachments":[]}],"plan":[],"busy":false}` {
		t.Errorf("empty lists: %s", out)
	}
}

func TestTrimChatAndLevels(t *testing.T) {
	long := strings.Repeat("é", 9000)
	var c ChatState
	c.Busy = true
	for i := 0; i < 250; i++ {
		c.Items = append(c.Items, ChatItem{Type: "assistant", Text: "a"})
	}
	c.Items = append(c.Items, ChatItem{Type: "tool", Call: as.ToolCall{ID: "t", Output: long,
		Diffs: []as.Diff{{Path: "/a", NewText: strings.Repeat("x", 40_001)}, {Path: "/b", NewText: "y"}}}})
	tr := TrimChat(c)
	last := tr.Items[len(tr.Items)-1].Call
	if tr.Busy || len(tr.Items) != 200 || len([]rune(last.Output)) != 8000+2 || len(last.Diffs) != 1 || last.Diffs[0].Path != "/b" {
		t.Fatalf("trimmed busy %v items %d output %d diffs %v", tr.Busy, len(tr.Items), len([]rune(last.Output)), len(last.Diffs))
	}
	if c.Items[len(c.Items)-1].Call.Output != long {
		t.Error("trimming changed the chat")
	}
	l0, changed := ChatAtLevel(tr, 0)
	if !changed || len(l0.Items) != 50 || len(l0.Items[49].Call.Output) > 2000*2+4 || l0.Items[49].Call.Diffs != nil {
		t.Errorf("level 0: %d items", len(l0.Items))
	}
	if l2, changed := ChatAtLevel(tr, 2); !changed || len(l2.Items) != 0 {
		t.Errorf("level 2: %d items", len(l2.Items))
	}
	small := ChatState{Items: []ChatItem{{Type: "user", Text: "hi"}}}
	if _, changed := ChatAtLevel(small, 1); changed {
		t.Error("a short chat changed")
	}
	if s, cut := cutText("a😀b", 2); !cut || s != "a\n…" {
		t.Errorf("cut %q", s) // the pair is not split
	}
}
