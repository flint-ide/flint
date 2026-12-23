package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/feature"
	"flint/internal/features/rewind"
	"flint/internal/orchestrate"
	"flint/internal/settings"
)

// forkingDriver writes a file in every turn and says where the conversation
// is, as Claude Code's driver does.
type forkingDriver struct {
	*chatDriver
	sink  as.Sink
	cwd   string
	turns int
	forks []string
}

func (d *forkingDriver) Start(ctx context.Context, cwd string, sink as.Sink) (as.SessionInfo, error) {
	d.sink, d.cwd = sink, cwd
	return d.chatDriver.Start(ctx, cwd, sink)
}

func (d *forkingDriver) Prompt(_ context.Context, id, text string, _ []as.Attachment) (string, error) {
	d.turns++
	path := filepath.Join(d.cwd, "a.txt")
	d.sink(as.Event{SessionID: id, Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: text, Kind: as.ToolEdit, Paths: []string{path}}})
	if err := os.WriteFile(path, []byte(text+"\n"), 0o644); err != nil {
		return as.StopError, err
	}
	d.sink(as.Event{SessionID: id, Kind: as.KindToolCallUpdate, ToolCall: &as.ToolCall{ID: text, Status: as.StatusCompleted}})
	d.sink(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: as.StopEndTurn, Position: "after " + text})
	return as.StopEndTurn, nil
}

func (d *forkingDriver) Fork(_ context.Context, cwd, id, position string, _ as.Sink) (as.SessionInfo, error) {
	d.forks = append(d.forks, id+" "+position)
	return as.SessionInfo{ID: "the-copy", Cwd: cwd}, nil
}

// The app's part of going back: the hook before a turn, the events, and the
// copy of the conversation, which is a chat like any other.
func TestGoingBackInAChat(t *testing.T) {
	f := newTaskFixture(t)
	a := f.app
	var host feature.Host = featureHost{a}
	a.features = feature.New([]feature.Module{rewind.Module}, host)
	d := &forkingDriver{chatDriver: newChatDriver()}
	m := as.NewManager(a.featureChatEvent)
	m.SetTurnHook(a.turnStarting)
	m.Register("forking", d)
	a.agentMgr, a.agents = m, m

	info, err := a.openChat(context.Background(), ChatRequest{Agent: "forking", Cwd: f.repo})
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		if err := a.promptChat(info.ID, text, nil, true, nil); err != nil {
			t.Fatal(err)
		}
		for start := time.Now(); a.agents.Busy(info.ID) && time.Since(start) < 20*time.Second; {
			time.Sleep(5 * time.Millisecond)
		}
	}
	run := func(path string, args ...string) cli.Result {
		t.Helper()
		for _, c := range a.features.CLI() {
			if c.Path == path {
				res, err := c.Run(context.Background(), cli.NewCall(f.repo, args, nil))
				if err != nil {
					t.Fatal(err)
				}
				return res
			}
		}
		t.Fatalf("no command %s", path)
		return cli.Result{}
	}
	id := info.ID
	points := rewindPoints(t, run("chat points", id))
	if len(points) != 2 {
		t.Fatalf("points = %v", points)
	}
	run("chat back", id, points[1])
	if data, _ := os.ReadFile(filepath.Join(f.repo, "a.txt")); string(data) != "first\n" {
		t.Errorf("a.txt = %q", data)
	}
	run("chat back", id, points[0])
	if data, _ := os.ReadFile(filepath.Join(f.repo, "a.txt")); string(data) != "one\n" {
		t.Errorf("a.txt = %q", data)
	}

	copied, err := host.ForkChat(context.Background(), feature.ChatFork{Chat: id, Agent: "forking", Cwd: f.repo, Session: id, Position: "after first"})
	if err != nil || copied.ID != "the-copy" || len(d.forks) != 1 || d.forks[0] != id+" after first" {
		t.Fatalf("copy = %+v, %v, forks %v", copied, err, d.forks)
	}
	if n, ok := a.orch.Get("the-copy"); !ok || n.Cwd != f.repo {
		t.Errorf("the copy is no chat: %+v", n)
	}
	if _, ok := host.Chat(id); !ok {
		t.Error("the original was closed")
	}
	if _, err := host.ForkChat(context.Background(), feature.ChatFork{Chat: id, Agent: "forking", Cwd: f.repo, Session: id}); err == nil {
		t.Error("a copy without a place to end")
	}
	if _, err := host.ForkChat(context.Background(), feature.ChatFork{Chat: id, Agent: "fake", Cwd: f.repo, Session: id, Position: "x"}); err == nil {
		t.Error("a copy by an agent that can't")
	}
}

func TestChatInfoOfAReopenedChat(t *testing.T) {
	a := &App{settings: settings.Default(), orch: orchestrate.New(), agents: as.NewManager(func(as.Event) {})}
	if _, ok := a.chatInfo("new-id"); ok {
		t.Error("an unknown chat")
	}
	if err := a.orch.Register(orchestrate.Node{ID: "new-id", Agent: "claude", Cwd: "/w"}); err != nil {
		t.Fatal(err)
	}
	a.usageChats.bind("new-id", usageChat{chat: "old-id", agent: "claude", cwd: "/w"})
	if info, ok := a.chatInfo("new-id"); !ok || info.Continues != "old-id" || info.Busy {
		t.Errorf("chatInfo = %+v, %v", info, ok)
	}
}

func rewindPoints(t *testing.T, res cli.Result) []string {
	t.Helper()
	var out []string
	for _, row := range strings.Split(strings.TrimSpace(res.Text), "\n")[1:] {
		out = append(out, strings.Fields(row)[0])
	}
	return out
}
