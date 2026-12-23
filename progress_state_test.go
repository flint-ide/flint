package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/progress"
	"flint/internal/settings"
)

// tool plays a finished tool call.
func (f usageFake) tool(id, kind, title, input, output string, bad bool) {
	f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: id, Kind: kind, Title: title, Input: input, Status: as.StatusPending}})
	status := as.StatusCompleted
	if bad {
		status = as.StatusFailed
	}
	f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindToolCallUpdate, ToolCall: &as.ToolCall{ID: id, Status: status, Output: output}})
}

func (f usageFake) start() { f.a.agentEvent(as.Event{SessionID: f.sid, Kind: as.KindTurnStart}) }

func TestStuckIsShownWhileTheTurnRuns(t *testing.T) {
	f, emitted := usageFakeApp(t, func(*settings.Usage) {})
	chats := &AgentChatAPI{app: f.a}
	told := func() int {
		return len(slices.DeleteFunc(slices.Clone(*emitted), func(e string) bool { return e != eventChatStuck }))
	}
	f.start()
	for i := range 4 {
		f.tool(fmt.Sprint(i), as.ToolExecute, "Run: make", "make", "error: x", true)
	}
	if len(chats.Stuck()) != 0 || told() != 0 {
		t.Errorf("four times: %+v, told %d times", chats.Stuck(), told())
	}
	f.tool("5", as.ToolExecute, "Run: make", "make", "error: x", true)
	got := chats.Stuck()
	if len(got) != 1 || got[0].SessionID != "s" || got[0].Text != "ran `make` 5 times: it failed the same way each time" || got[0].Since == 0 || told() != 1 {
		t.Fatalf("%+v, told %d times", got, told())
	}
	if f.a.stuckText("s") == "" || f.a.stuckText("other") != "" {
		t.Error("the fact is the chat's")
	}
	f.tool("6", as.ToolExecute, "Run: make", "make", "error: x", true)
	if again := chats.Stuck(); again[0].Since != got[0].Since || !strings.Contains(again[0].Text, "6 times") {
		t.Errorf("the same episode: %+v", again)
	}
	f.a.settings.NoticeStuck = false
	if len(chats.Stuck()) != 0 {
		t.Error("shown after it was switched off")
	}
	f.a.settings.NoticeStuck = true
	f.end(as.StopEndTurn)
	if len(chats.Stuck()) != 0 || told() != 3 {
		t.Errorf("after the turn: %+v, told %d times", chats.Stuck(), told())
	}
}

func TestStuckCanBeOff(t *testing.T) {
	f, _ := usageFakeApp(t, func(*settings.Usage) {})
	f.a.settings.NoticeStuck = false
	f.start()
	for i := range 9 {
		f.tool(fmt.Sprint(i), as.ToolExecute, "Run: make", "make", "", false)
	}
	f.a.settings.NoticeStuck = true
	if s := (&AgentChatAPI{app: f.a}).Stuck(); len(s) != 0 {
		t.Errorf("a turn that started while it was off: %+v", s)
	}
}

// The code is read off the event goroutine, compared with the look before.
func TestLookAtCode(t *testing.T) {
	f, emitted := usageFakeApp(t, func(*settings.Usage) {})
	f.a.ctx = t.Context()
	dir := t.TempDir()
	gitIn := func(args ...string) {
		t.Helper()
		if out, err := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=T", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	gitIn("init", "-q")
	gitIn("commit", "-q", "--allow-empty", "-m", "x")
	now := time.Now().Add(-time.Hour)
	// look works until the watch asks for the code, then answers it.
	look := func(w *turnWatch) string {
		t.Helper()
		for i := range 2 * progress.QuietCalls {
			now = now.Add(progress.QuietTime / progress.QuietCalls)
			if id := w.watch.Ended(progress.Call{Kind: as.ToolRead, Title: fmt.Sprint("Read ", i)}, now); id > 0 {
				f.a.lookAtCode(w, id)
				now = time.Now()
				return w.shown.Text
			}
		}
		t.Fatal("the watch never asked")
		return ""
	}
	w := &turnWatch{cwd: dir, watch: progress.Watch{ChangesCode: true}}
	f.a.watches.start("s", w)
	if got := look(w); got != "" {
		t.Errorf("the first look: %q", got)
	}
	if got := look(w); !strings.HasPrefix(got, "changed no file in ") || !slices.Contains(*emitted, eventChatStuck) {
		t.Errorf("nothing changed: %q, %v", got, *emitted)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := look(w); got != "" {
		t.Errorf("a file was written: %q", got)
	}
	gone := &turnWatch{cwd: filepath.Join(dir, "gone"), watch: progress.Watch{ChangesCode: true}}
	if look(gone); look(gone) != "" {
		t.Error("the code cannot be read, so nothing is known")
	}
}
