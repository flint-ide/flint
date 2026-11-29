package remoteproto

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/features/workflows"
)

func TestCheckHello(t *testing.T) {
	for _, tc := range []struct {
		desktop, daemon int
		want            string // "" accepted
	}{
		{1, 1, ""},
		{1, 2, "update this Flint"},
		{2, 1, "update Flint on the machine"},
		{3, 0, "update Flint on the machine"},
	} {
		err := CheckHello(tc.desktop, tc.daemon)
		switch {
		case tc.want == "" && err != nil:
			t.Errorf("CheckHello(%d, %d) = %v", tc.desktop, tc.daemon, err)
		case tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want) ||
			!strings.Contains(err.Error(), itoa(tc.desktop)) || !strings.Contains(err.Error(), itoa(tc.daemon))):
			t.Errorf("CheckHello(%d, %d) = %v, want %q naming both versions", tc.desktop, tc.daemon, err, tc.want)
		}
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestHelloResultCheckAndMissing(t *testing.T) {
	ok := HelloResult{Protocol: Protocol, Version: "1.2.3", Folders: []Folder{{Path: "/srv/a", Trusted: true}}, Commands: []string{"run list", "run show"}}
	if err := ok.Check(); err != nil {
		t.Fatal(err)
	}
	if got := ok.Missing("run list", "run approve", "chat show"); len(got) != 2 || got[0] != "run approve" {
		t.Errorf("Missing = %v", got)
	}
	bad := []HelloResult{
		{Protocol: 2, Folders: ok.Folders},
		{Protocol: Protocol},
		{Protocol: Protocol, Folders: []Folder{{Path: ""}}},
		{Protocol: Protocol, Folders: ok.Folders, Commands: make([]string, 300)},
	}
	for i, h := range bad {
		if h.Check() == nil {
			t.Errorf("bad hello %d accepted", i)
		}
	}
}

func TestAllowed(t *testing.T) {
	for _, tc := range []struct {
		args []string
		ok   bool
	}{
		{[]string{"run", "list", "--json"}, true},
		{[]string{"run", "approve", "abc"}, true},
		{[]string{"chat", "allow", "a", "b"}, true},
		{[]string{"task", "stop", "x"}, true},
		{[]string{"help"}, false},
		{[]string{"project", "list"}, false},
		{[]string{"run", "continue", "x"}, false},
		{[]string{"run", "wait", "x"}, false},
		{[]string{"workflow", "new", "x"}, false},
		{[]string{"--folder", "x", "run", "list"}, false},
		{nil, false},
		{[]string{"run"}, false},
	} {
		err := Allowed(tc.args)
		if (err == nil) != tc.ok || (err != nil && !errors.Is(err, ErrNotAvailable)) {
			t.Errorf("Allowed(%v) = %v", tc.args, err)
		}
	}
}

func TestClipConfirm(t *testing.T) {
	p := ClipConfirm(ConfirmParams{Title: strings.Repeat("é", 300), Message: strings.Repeat("m", 5000), OK: strings.Repeat("o", 60)})
	if len(p.Title) > MaxTitle || len(p.Message) != MaxMessageText || len(p.OK) != MaxOK {
		t.Errorf("clip = %d %d %d", len(p.Title), len(p.Message), len(p.OK))
	}
	if strings.ContainsRune(p.Title, '�') {
		t.Error("a broken character at the cut")
	}
}

// The fixtures are the real types' output, so the decoders cannot drift from
// the commands.
func marshal(t *testing.T, v any) string {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func realRun() workflows.RunView {
	return workflows.RunView{
		ID: "0123456789abcdef", Workflow: "gate", Title: "Add a thing", Dir: "/srv/api", Agent: "claude",
		State: "waiting", Current: 1, NeedsUser: true, TaskState: "working", Actions: []string{"approve", "sendBack", "stop"},
		Steps: []workflows.StepView{
			{ID: "test", Title: "Test", Kind: "script", State: "done", Attempts: 1, Output: "ok", Outputs: []workflows.OutputFile{{Attempt: 1, Kept: true}}},
			{ID: "approve", Title: "Approve", Kind: "gate", State: "running"},
		},
		Log: []workflows.LogEntry{{At: 1, Text: "started"}}, Created: 1, Updated: 2,
	}
}

func TestDecodeRunsFromTheRealView(t *testing.T) {
	runs, err := DecodeRuns(marshal(t, []workflows.RunView{realRun()}))
	if err != nil || len(runs) != 1 {
		t.Fatalf("DecodeRuns = %v, %v", runs, err)
	}
	r := runs[0]
	if r.State != "waiting" || len(r.Steps) != 2 || r.Steps[0].Outputs[0].Attempt != 1 || r.Actions[0] != "approve" || r.Dir != "/srv/api" {
		t.Errorf("decoded %+v", r)
	}
	// An unknown field of a newer daemon is ignored.
	extra := strings.Replace(marshal(t, realRun()), `"id": "0123456789abcdef"`, `"id": "0123456789abcdef", "somethingNew": {"a": 1}`, 1)
	var one Run
	if err := Decode(extra, &one); err != nil || one.ID != "0123456789abcdef" {
		t.Errorf("unknown field: %v", err)
	}
}

func TestDecodeRefusals(t *testing.T) {
	mut := func(f func(*workflows.RunView)) string {
		r := realRun()
		f(&r)
		return marshal(t, r)
	}
	for name, out := range map[string]string{
		"bad id":         mut(func(r *workflows.RunView) { r.ID = "../etc" }),
		"empty id":       mut(func(r *workflows.RunView) { r.ID = "" }),
		"unknown state":  mut(func(r *workflows.RunView) { r.State = "exploding" }),
		"unknown action": mut(func(r *workflows.RunView) { r.Actions = []string{"format-disk"} }),
		"bad step state": mut(func(r *workflows.RunView) { r.Steps[0].State = "weird" }),
		"bad step chat":  mut(func(r *workflows.RunView) { r.Steps[0].Chat = "a b" }),
		"not json":       "run 0123",
		"two values":     marshal(t, realRun()) + marshal(t, realRun()),
		"wrong type":     `{"id": 5}`,
		"oversized":      strings.Repeat(" ", MaxMessage+1) + "{}",
	} {
		var r Run
		if err := Decode(out, &r); err == nil || !errors.Is(err, ErrUnderstand) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	var ts []Task
	if err := Decode(`[{"id":"0123456789abcdef","state":"nope"}]`, &ts); err == nil {
		t.Error("a task in an unknown state was accepted")
	}
	var cs []Chat
	if err := Decode(`[{"id":"x y","state":"idle"}]`, &cs); err == nil {
		t.Error("a chat with a bad id was accepted")
	}
	var qs []Question
	if err := Decode(`[{"chat":"abcdefgh","request":"toolu_01","options":[{"id":"o","kind":"evil"}]}]`, &qs); err == nil {
		t.Error("a question with an unknown option kind was accepted")
	}
}

func TestSanitizeCleansEveryString(t *testing.T) {
	r := realRun()
	r.Title = "hi\x1b[31m red‮ evil\x00"
	r.Steps[0].Output = "line1\nline2\ttab\x07bell⁦"
	r.Log[0].Text = strings.Repeat("a", MaxField+10)
	runs, err := DecodeRuns(marshal(t, []workflows.RunView{r}))
	if err != nil {
		t.Fatal(err)
	}
	got := runs[0]
	if strings.ContainsAny(got.Title, "\x1b\x00‮") || got.Title != "hi[31m red evil" {
		t.Errorf("title = %q", got.Title)
	}
	if got.Steps[0].Output != "line1\nline2\ttabbell" {
		t.Errorf("output = %q", got.Steps[0].Output)
	}
	if len(got.Log[0].Text) != MaxField {
		t.Errorf("log text is %d bytes", len(got.Log[0].Text))
	}
}

func TestDecodeChatEvents(t *testing.T) {
	ev := as.Event{SessionID: "abcdefgh", Seq: 1, Kind: as.KindMessageChunk, Text: "hi\x1b"}
	good := ChatEvents{Chat: "abcdefgh", Events: []as.Event{ev}, Last: 1}
	var v ChatEvents
	if err := Decode(marshal(t, good), &v); err != nil || v.Events[0].Text != "hi" {
		t.Fatalf("decode = %+v, %v", v, err)
	}
	for name, mod := range map[string]func(*ChatEvents){
		"unknown kind":   func(c *ChatEvents) { c.Events[0].Kind = "run_code" },
		"other chat":     func(c *ChatEvents) { c.Events[0].SessionID = "zzzzzzzz" },
		"bad chat id":    func(c *ChatEvents) { c.Chat = "a b" },
		"too many items": func(c *ChatEvents) { c.Events = make([]as.Event, MaxItems*4+1) },
	} {
		c := ChatEvents{Chat: "abcdefgh", Events: []as.Event{ev}}
		mod(&c)
		var out ChatEvents
		if err := Decode(marshal(t, c), &out); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
}

func TestDecodeWorkflowList(t *testing.T) {
	l := workflows.Listing{Workflows: []workflows.WorkflowView{{Name: "gate", Source: "project", Steps: []workflows.StepView{{ID: "a", Title: "A", Kind: "script"}}}}}
	var v WorkflowList
	if err := Decode(marshal(t, l), &v); err != nil || len(v.Workflows) != 1 || v.Workflows[0].Name != "gate" {
		t.Fatalf("decode = %+v, %v", v, err)
	}
	l.Workflows[0].Name = "-rf"
	if err := Decode(marshal(t, l), &v); err == nil {
		t.Error("a workflow name that looks like a flag was accepted")
	}
}
