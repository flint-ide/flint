package main

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/progress"
)

func TestResolveChat(t *testing.T) {
	ids := []string{"7c1e0a92-aaaa", "7c1e0a92-bbbb", "0f00"}
	for _, tc := range []struct {
		arg, want string
		ok        bool
	}{
		{"7c1e0a92-aaaa", "7c1e0a92-aaaa", true},
		{"7c1e0a92-a", "7c1e0a92-aaaa", true},
		{"0f00", "0f00", true},
		{"7c1e0a92", "names several chats", false},
		{"7c1e", "at least 8 characters", false},
		{"nope-nope-nope", "no chat", false},
	} {
		got, err := resolveChat(ids, tc.arg)
		switch {
		case tc.ok && (err != nil || got != tc.want):
			t.Errorf("resolveChat(%q) = %q, %v", tc.arg, got, err)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("resolveChat(%q) error = %v, want %q", tc.arg, err, tc.want)
		}
	}
}

func TestUnder(t *testing.T) {
	for _, tc := range []struct {
		p, dir string
		want   bool
	}{
		{"/a/b", "/a/b", true}, {"/a/b/c", "/a/b", true}, {"/a/bc", "/a/b", false},
		{"/a", "/a/b", false}, {"", "/a", false}, {"/a", "", false},
	} {
		if got := under(tc.p, tc.dir); got != tc.want {
			t.Errorf("under(%q, %q) = %v", tc.p, tc.dir, got)
		}
	}
}

func TestTranscriptsBoundsAndDropOrder(t *testing.T) {
	open := map[string]bool{"chat-0": true}
	tr := newTranscripts(func(id string) bool { return open[id] })
	for i := 0; i < transcriptChats+3; i++ {
		tr.observe(as.Event{SessionID: fmt.Sprintf("chat-%d", i), Seq: 1, Kind: as.KindMessageChunk, Text: "x"})
	}
	ids := tr.ids()
	if len(ids) != transcriptChats {
		t.Fatalf("%d chats kept, want %d", len(ids), transcriptChats)
	}
	if tr.last("chat-0") != 1 {
		t.Error("the open chat was dropped before finished ones")
	}
	if tr.last("chat-1") != 0 {
		t.Error("the oldest finished chat was kept")
	}
	// Events are numbered; a gap or an old number resets.
	for s := uint64(2); s <= transcriptEvents+10; s++ {
		tr.observe(as.Event{SessionID: "chat-0", Seq: s, Kind: as.KindMessageChunk, Text: "y"})
	}
	events, reset, _, ok := tr.after("chat-0", 0)
	if !ok || !reset || len(events) > transcriptEvents {
		t.Errorf("after 0: ok=%v reset=%v n=%d", ok, reset, len(events))
	}
	last := tr.last("chat-0")
	events, reset, _, _ = tr.after("chat-0", last-2)
	if reset || len(events) != 2 {
		t.Errorf("after last-2: reset=%v n=%d", reset, len(events))
	}
	if _, reset, _, _ = tr.after("chat-0", last+5); !reset {
		t.Error("a number ahead of the transcript (a daemon that restarted) must reset")
	}
	// The "earlier messages" note is true only when the oldest kept event is not the chat's first.
	if tr.oldest("chat-0") <= 1 {
		t.Errorf("oldest = %d after the ring dropped events", tr.oldest("chat-0"))
	}
	fresh := newTranscripts(nil)
	fresh.observe(as.Event{SessionID: "new", Seq: 1, Kind: as.KindMessageChunk, Text: "x"})
	if fresh.oldest("new") != 1 {
		t.Errorf("a chat that started with the transcript has oldest = %d, want 1", fresh.oldest("new"))
	}
	if _, _, _, ok := tr.after("nope", 0); ok {
		t.Error("a chat without transcript reported one")
	}
	var nilTr *transcripts
	nilTr.observe(as.Event{SessionID: "x", Seq: 1})
	if nilTr.last("x") != 0 || len(nilTr.ids()) != 0 {
		t.Error("a nil transcripts must be empty")
	}
}

func TestCLIChatShowAndList(t *testing.T) {
	a, _, chat := askingApp(t)
	reg, err := cli.NewRegistry((&AgentChatAPI{app: a}).viewCommands())
	if err != nil {
		t.Fatal(err)
	}
	person := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }}
	run := func(args ...string) cli.Response {
		return cli.DispatchWith(t.Context(), reg, cli.Request{Args: args, Cwd: t.TempDir()}, person)
	}
	// Without transcripts the command says so.
	if res := run("chat", "show", chat); res.Exit == 0 || !strings.Contains(res.Stderr, "keeps no chat transcripts") {
		t.Errorf("show without transcript = %+v", res)
	}
	tr := newTranscripts(nil)
	a.transcript.Store(tr)
	tr.observe(as.Event{SessionID: chat, Seq: 1, Kind: as.KindUserMessage, Text: "hello"})
	tr.observe(as.Event{SessionID: chat, Seq: 2, Kind: as.KindMessageChunk, Text: "hi there"})
	tr.observe(as.Event{SessionID: chat, Seq: 3, Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t", Title: "Run ls"}})
	res := run("chat", "show", chat[:8], "--json", "--after", "1")
	var v chatShowView
	if err := json.Unmarshal([]byte(res.Stdout), &v); err != nil || res.Exit != 0 {
		t.Fatalf("show --json = %v %+v", err, res)
	}
	if v.Chat != chat || len(v.Events) != 2 || v.Last != 3 || v.Reset {
		t.Errorf("show = %+v", v)
	}
	res = run("chat", "show", chat)
	if !strings.Contains(res.Stdout, "> hello") || !strings.Contains(res.Stdout, "hi there") || !strings.Contains(res.Stdout, "[Run ls]") {
		t.Errorf("show text = %q", res.Stdout)
	}
	if res = run("chat", "show", chat, "--after", "x"); res.Exit != cli.ExitUsage {
		t.Errorf("--after x = %+v", res)
	}
	// list --all names the chat with its last event; the folder filter hides it elsewhere.
	res = run("chat", "list", "--all", "--json")
	var lines []chatLine
	if err := json.Unmarshal([]byte(res.Stdout), &lines); err != nil || len(lines) != 1 || lines[0].ID != chat || lines[0].Last != 3 || !lines[0].Live {
		t.Errorf("list --all = %v %+v", err, res)
	}
	a.settings.NoticeStuck = true
	a.watches.start(chat, &turnWatch{shown: progress.Signal{Text: "ran `make` 6 times with the same result"}})
	if res = run("chat", "list", "--all"); !strings.Contains(res.Stdout, "\n"+chat[:8]+": "+lines[0].Agent+" ran `make` 6 times with the same result\n") {
		t.Errorf("list does not say that the agent may be stuck: %q", res.Stdout)
	}
	res = run("chat", "list", "--json")
	if err := json.Unmarshal([]byte(res.Stdout), &lines); err != nil || len(lines) != 0 {
		t.Errorf("list in another folder = %v %+v", err, res)
	}
}

func TestCLIChatViewCommandsAreRefusedToAgents(t *testing.T) {
	a, _, chat := askingApp(t)
	reg, err := cli.NewRegistry((&AgentChatAPI{app: a}).viewCommands())
	if err != nil {
		t.Fatal(err)
	}
	for _, who := range []cli.Caller{{Agent: true, What: "claude", InFlint: true}, {Agent: true, What: "claude"}, {Detached: true, What: "cron"}, {Unknown: true, What: "?"}} {
		env2 := cli.Env{Who: func() cli.Caller { return who }}
		for _, args := range [][]string{{"chat", "list"}, {"chat", "show", chat}, {"chat", "send", chat, "--text", "x"}, {"chat", "stop", chat}} {
			if res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: args}, env2); res.Exit != cli.ExitFailed {
				t.Errorf("%v for %+v = %+v", args, who, res)
			}
		}
	}
	if !a.agentMgr.Busy(chat) {
		t.Error("a refused call touched the chat")
	}
}

func TestCLIChatSendRefusals(t *testing.T) {
	a, _, chat := askingApp(t) // the agent waits for a permission answer
	reg, err := cli.NewRegistry((&AgentChatAPI{app: a}).viewCommands())
	if err != nil {
		t.Fatal(err)
	}
	person := cli.Env{Who: func() cli.Caller { return cli.Caller{PID: 1, Program: "zsh"} }}
	res := cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "send", chat, "--text", "more"}}, person)
	if res.Exit != cli.ExitFailed || !strings.Contains(res.Stderr, "still working") {
		t.Errorf("send to a busy chat = %+v", res)
	}
	res = cli.DispatchWith(t.Context(), reg, cli.Request{Args: []string{"chat", "send", chat, "--text", "  "}}, person)
	if res.Exit != cli.ExitUsage {
		t.Errorf("empty text = %+v", res)
	}
}
