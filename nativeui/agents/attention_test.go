package agents

import (
	"reflect"
	"strings"
	"sync"
	"testing"

	as "flint/internal/agentsession"
	"flint/nativeui/app"
	"flint/nativeui/shell"
)

func TestChatSignals(t *testing.T) {
	info := ChatInfo{Agent: "claude", Cwd: "/home/me/proj", Title: "claude 2"}
	perm := as.Event{Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r1", ToolCall: as.ToolCall{Title: "Run  go\ntest"}}}
	if got := ChatSignals("s1", perm, false, info); got != nil {
		t.Fatalf("a replayed request: %+v", got)
	}
	got := ChatSignals("s1", perm, true, info)
	want := app.Need{Key: "chat:s1|r1", Kind: "approval", Title: "claude is waiting for your approval", Body: "proj: Run go test",
		Tab: "chat:s1", InApp: "claude is waiting for your approval in proj"}
	if len(got) != 1 || got[0].Need == nil || !reflect.DeepEqual(*got[0].Need, want) {
		t.Fatalf("need %+v", got)
	}
	if got := ChatSignals("s1", as.Event{Kind: as.KindPermissionSettled, RequestID: "r1"}, true, info); len(got) != 1 || got[0].Closed != "chat:s1|r1" {
		t.Fatalf("settled %+v", got)
	}
	end := ChatSignals("s1", as.Event{Kind: as.KindTurnEnd, StopReason: as.StopError}, true, info)
	if len(end) != 2 || end[0].Ended != "chat:s1" || end[1].Finished.Title != "claude 2" || end[1].Finished.Body != "The agent stopped with an error" {
		t.Fatalf("end %+v", end)
	}
	if got := ChatSignals("s1", as.Event{Kind: as.KindTurnEnd, StopReason: as.StopCancelled}, true, info); len(got) != 1 {
		t.Fatalf("cancelled %+v", got)
	}
	child := info
	child.Parent = "s0"
	if got := ChatSignals("s1", as.Event{Kind: as.KindTurnEnd}, true, child); len(got) != 1 {
		t.Fatalf("child %+v", got)
	}
	if _, body := ApprovalNotice("a", "/p", as.PermissionRequest{ToolCall: as.ToolCall{Title: strings.Repeat("x", 300)}}); len([]rune(body)) != maxApprovalBody {
		t.Fatalf("body %d", len([]rune(body)))
	}
	if TurnAfter(false, as.KindTurnStart) != true || TurnAfter(true, as.KindTurnEnd) || !TurnAfter(true, as.KindMessageChunk) {
		t.Fatal("TurnAfter")
	}
}

func TestChatRaisesAlerts(t *testing.T) {
	s, h, a, _ := setup(t)
	var mu sync.Mutex
	var got []string
	rec := func(x string) { mu.Lock(); got = append(got, x); mu.Unlock() }
	shell.Subscribe(s.Bus, func(e app.NeedOpened) { rec("need " + e.Need.Key) })
	shell.Subscribe(s.Bus, func(e app.NeedClosed) { rec("closed " + e.Key) })
	shell.Subscribe(s.Bus, func(e app.TabNeedsClosed) { rec("ended " + e.Tab) })
	shell.Subscribe(s.Bus, func(e app.WorkDone) { rec("done " + e.Title + ": " + e.Body) })
	id := startChat(t, h, a)
	h.Do(func() {
		s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "old"}}) // replayed
		s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindTurnStart})
		s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r1"}})
		s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindPermissionSettled, RequestID: "r1"})
		s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: "end_turn"})
		s.Bus.Publish(app.Alert{Title: "Message", Body: "not delivered", Tab: ChatTabID(id), Kind: "error"})
	})
	want := []string{"need chat:s1|r1", "closed chat:s1|r1", "ended chat:s1", "done claude: The agent finished its turn"}
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(got) >= len(want) })
	mu.Lock()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("signals %v", got)
	}
	mu.Unlock()
	h.Eventually(t, func() bool {
		items := a.Chat(id).Items
		return len(items) > 0 && items[len(items)-1].Text() == "Message: not delivered"
	})
	// Closing the chat ends its needs.
	h.Do(func() { s.CloseTab(ChatTabID(id)) })
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return got[len(got)-1] == "ended chat:s1" })
}
