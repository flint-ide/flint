package main

import (
	"context"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
)

// askingDriver is a fake agent whose every turn asks one permission
// question (a command) and waits until it is answered or the turn ends.
type askingDriver struct {
	mu       sync.Mutex
	sinks    map[string]as.Sink
	answered chan string // "request/option"
	release  chan struct{}
}

func newAskingDriver() *askingDriver {
	return &askingDriver{sinks: map[string]as.Sink{}, answered: make(chan string, 8), release: make(chan struct{})}
}

func (d *askingDriver) Start(_ context.Context, cwd string, sink as.Sink) (as.SessionInfo, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	id := "7c1e0a92-0000-4000-8000-00000000000" + string(rune('1'+len(d.sinks)))
	d.sinks[id] = sink
	return as.SessionInfo{ID: id, Cwd: cwd}, nil
}

func (d *askingDriver) Prompt(ctx context.Context, id, _ string, _ []as.Attachment) (string, error) {
	d.mu.Lock()
	sink := d.sinks[id]
	d.mu.Unlock()
	sink(as.Event{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{
		ID: "toolu_0123456789abcdef", ToolCall: as.ToolCall{ID: "t1", Kind: as.ToolExecute, Title: "Run: npm install left-pad",
			Input: "npm install left-pad --token ghp_abcdefghijklmnopqrstuvwxyz0123456789", Shell: "npm install left-pad"},
		Options: []as.PermissionOption{{ID: "allow", Name: "Allow once", Kind: as.AllowOnce}, {ID: "always", Name: "Always allow", Kind: as.AllowAlways}, {ID: "reject", Name: "Reject", Kind: as.RejectOnce}},
	}})
	select {
	case <-d.release:
	case <-ctx.Done():
		sink(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: as.StopCancelled})
		return as.StopCancelled, nil
	}
	sink(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: as.StopEndTurn})
	return as.StopEndTurn, nil
}

func (d *askingDriver) Cancel(string) error { return nil }

func (d *askingDriver) Respond(_, req, opt string) error {
	d.answered <- req + "/" + opt
	return nil
}

func (d *askingDriver) Stop(string) error { return nil }
func (d *askingDriver) Close() error      { return nil }

// askingApp is an App whose manager has one chat waiting on a question.
func askingApp(t *testing.T) (*App, *askingDriver, string) {
	t.Helper()
	a := &App{}
	m := as.NewManager(func(as.Event) {})
	d := newAskingDriver()
	m.Register("fake", d)
	a.agentMgr, a.agents = m, m
	info, err := m.Start(context.Background(), "fake", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := m.Prompt(info.ID, "go", nil); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for len(m.Questions()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("no question")
		}
		time.Sleep(time.Millisecond)
	}
	t.Cleanup(func() {
		select {
		case <-d.release:
		default:
			close(d.release)
		}
	})
	return a, d, info.ID
}

func TestResolveQuestion(t *testing.T) {
	q := func(chat, req string) as.Question {
		return as.Question{SessionID: chat, Request: as.PermissionRequest{ID: req}}
	}
	qs := []as.Question{
		q("7c1e0a92-aaaa", "toolu_01aaaa"), q("7c1e0a92-aaaa", "toolu_01bbbb"),
		q("7c1e0a92-bbbb", "toolu_02"), q("0f00", "1"),
	}
	for _, tc := range []struct {
		chat, req string
		want      string // the request found, or a part of the error
		ok        bool
	}{
		{"7c1e0a92-aaaa", "toolu_01aaaa", "toolu_01aaaa", true},
		{"7c1e0a92-a", "toolu_01b", "toolu_01bbbb", true},
		{"0f00", "1", "1", true},
		{"7c1e0a92", "toolu_02", "names several chats", false},
		{"7c1e", "x", "at least 8 characters", false},
		{"7c1e0a92-aaaa", "toolu_01", "names several requests", false},
		{"7c1e0a92-aaaa", "toolu", "no open question toolu", false},
		{"nope-nope-nope", "x", "answered meanwhile", false},
	} {
		got, err := resolveQuestion(qs, tc.chat, tc.req)
		switch {
		case tc.ok && (err != nil || got.Request.ID != tc.want):
			t.Errorf("resolve(%s, %s) = %+v, %v", tc.chat, tc.req, got, err)
		case !tc.ok && (err == nil || !strings.Contains(err.Error(), tc.want)):
			t.Errorf("resolve(%s, %s) error = %v, want %q", tc.chat, tc.req, err, tc.want)
		}
	}
}

// The run tab's question is redacted and bounded.
func TestChatQuestionsForTheRunTab(t *testing.T) {
	a, _, chat := askingApp(t)
	qs := featureHost{a}.ChatQuestions(chat)
	if len(qs) != 1 || qs[0].Request != "toolu_0123456789abcdef" || qs[0].Title != "Run: npm install left-pad" || qs[0].Kind != as.ToolExecute {
		t.Fatalf("questions %+v", qs)
	}
	if strings.Contains(qs[0].Input, "ghp_") || !strings.Contains(qs[0].Input, "npm install left-pad") {
		t.Errorf("input not redacted: %q", qs[0].Input)
	}
	if len(qs[0].Options) != 3 {
		t.Errorf("options %+v", qs[0].Options)
	}
	if got := (featureHost{a}).ChatQuestions("other"); len(got) != 0 {
		t.Errorf("another chat's questions: %+v", got)
	}
	api := &AgentChatAPI{app: a}
	if live := api.Live(); len(live) != 1 || live[0].ID != chat || !live[0].Busy {
		t.Errorf("live %+v", live)
	}
	if got := api.Questions(); len(got) != 1 || got[0].SessionID != chat {
		t.Errorf("Questions() = %+v", got)
	}
	long := questionInput(strings.Repeat("x", 4000))
	if len(long) > maxQuestionInput+4 {
		t.Errorf("input of %d bytes", len(long))
	}
}

// Nothing but cli_chat.go answers a question for someone (Manager.Answer):
// no tool of Flint's MCP server does.
func TestOnlyTheCommandLineAnswersQuestions(t *testing.T) {
	answer := regexp.MustCompile(`\.Answer\(`)
	var files []string
	for _, root := range []string{".", "internal"} {
		_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if d.IsDir() && (d.Name() == "node_modules" || d.Name() == "frontend" || d.Name() == "third_party") {
				return filepath.SkipDir
			}
			if d.IsDir() && root == "." && p != "." {
				return filepath.SkipDir // the root package only; internal is walked next
			}
			if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
				files = append(files, p)
			}
			return nil
		})
	}
	for _, f := range files {
		src, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if answer.Match(src) && filepath.Base(f) != "cli_chat.go" {
			t.Errorf("%s answers permission questions", f)
		}
	}
}
