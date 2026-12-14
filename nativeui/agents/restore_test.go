package agents

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	as "flint/internal/agentsession"
	"flint/nativeui/files"
	sess "flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// setupSession is setup with the session's registrations recorded.
func setupSession(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend, *sessiontest.Rec) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	rec := sessiontest.Record(s)
	var a *Area
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}})
		a = Install(s, b)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.policy != nil })
	rec.Wait(t, h, 1, 1)
	return s, h, a, b, rec
}

var folders = sess.Folders{Roots: []string{"/p"}}

func TestChatSavedWithTranscriptDraftAndSettled(t *testing.T) {
	s, h, a, _, rec := setupSession(t)
	id := startChat(t, h, a)
	other := ""
	h.Do(func() { a.StartChat("codex", "/elsewhere", func(x string) { other = x }) })
	h.Eventually(t, func() bool { return other != "" })
	h.Do(func() {
		a.chats[id].view.setDraft("fix")
		a.Send(id)
	})
	for _, e := range []as.Event{
		{SessionID: id, Kind: as.KindTurnStart},
		{SessionID: id, Kind: as.KindMessageChunk, Text: "on it"},
		{SessionID: id, Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t", Kind: "execute", Status: "in_progress", Output: strings.Repeat("x", 9000)}},
		{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r", Options: []as.PermissionOption{{ID: "ok", Name: "Allow", Kind: "allow_once"}}}},
	} {
		s.Bus.Publish(e)
	}
	h.Eventually(t, func() bool { return len(a.Chat(id).Items) == 4 })
	h.Do(func() {
		a.Respond(id, "r", "ok", "Allow")
		a.chats[id].view.setDraft("next")
		s.ActivateTab(ChatTabID(other))
		a.Settle(id)
	})
	var got []string
	h.Do(func() { got = rec.Save(s, folders) })
	if len(got) != 1 {
		t.Fatalf("saved %q (a chat outside the workspace is left out)", got)
	}
	var tab sess.ChatTab
	if err := json.Unmarshal([]byte(got[0]), &tab); err != nil {
		t.Fatal(err)
	}
	c := tab.Chat
	if tab.Kind != "chat" || tab.Title != "claude" || !tab.Settled || c.ID != id || c.Agent != "claude" || c.Engine != "claude" ||
		c.Cwd != "/p" || c.Model != "opus" || c.Draft != "next" || c.Chat.Busy || len(c.Chat.Items) != 4 {
		t.Fatalf("saved %s / %+v", tab.Kind, tab.Chat.Draft)
	}
	if c.Chat.Items[0].Type != "user" || c.Chat.Items[1].Text != "on it" || !strings.HasSuffix(c.Chat.Items[2].Call.Output, "\n…") ||
		c.Chat.Items[3].Type != "permission" || c.Chat.Items[3].Answer == nil || *c.Chat.Items[3].Answer != "Allow" {
		t.Errorf("items %+v", c.Chat.Items)
	}
	// The web UI's shapes: a user item has its attachments, a permission its
	// answer.
	for _, want := range []string{`"attachments":[]`, `"answer":"Allow"`, `"plan":[]`} {
		if !strings.Contains(got[0], want) {
			t.Errorf("saved lacks %s: %s", want, got[0])
		}
	}
	// The dormant chats are told to the fitting.
	h.Do(func() {
		snap := &sess.Snapshot{}
		rec.Parts()[0].Save(snap, folders)
		if len(snap.Dormant) != 0 {
			t.Errorf("dormant %v", snap.Dormant)
		}
	})
}

const savedChat = `{"kind":"chat","title":"claude","settled":true,"chat":{"id":"old","agent":"claude","engine":"claude","cwd":"/p","model":"opus",` +
	`"draft":"go on","shortened":"weird","chat":{"busy":true,"plan":[],"items":[{"type":"user","text":"hi","attachments":[]},` +
	`{"type":"tool","call":{"id":"t","status":"in_progress"}},` +
	`{"type":"permission","request":{"id":"r","toolCall":{"id":"t"},"options":[]},"answer":null,"settled":false},` +
	`{"type":"end","stopReason":"cancelled"}]}}}`

func restoreSaved(t *testing.T, s *shell.Shell, h *shelltest.Host, rec *sessiontest.Rec, tabs ...string) []string {
	t.Helper()
	var after []func()
	off := shell.Subscribe(s.Bus, func(r sess.AfterRestore) { after = append(after, r.Run) })
	defer off()
	var ids []string
	h.Do(func() {
		ids = rec.Restore(s, tabs, folders, len(tabs)-1)
		for _, f := range after {
			f()
		}
	})
	return ids
}

func TestChatRestoredDormantAndResumed(t *testing.T) {
	s, h, a, b, rec := setupSession(t)
	b.resumeID = "new"
	ids := restoreSaved(t, s, h, rec, savedChat, `{"kind":"file","path":"/p/a.go"}`)
	if ids[0] != ChatTabID("old") {
		t.Fatalf("ids %q", ids)
	}
	h.Do(func() {
		c := a.chats["old"]
		if c == nil || !c.dormant || c.shortened != sess.ShortenedMessages || c.view.draft() != "go on" {
			t.Fatalf("restored %+v", c)
		}
		ch := c.chat
		if ch.Busy || len(ch.Items) != 4 || ch.Items[1].Call.Status != StoppedToolStatus || !ch.Items[2].Settled {
			t.Errorf("transcript not settled: busy %v items %d", ch.Busy, len(ch.Items))
		}
		// Settled: hidden, the file tab is in front (no file area here,
		// so the active tab stays the chat: it is never hidden).
		rows := c.view.rows()
		if !strings.Contains(rows[0].notice, "Earlier messages were not kept") || !strings.Contains(rows[len(rows)-1].notice, "Restored after restart") {
			t.Errorf("notices %q / %q", rows[0].notice, rows[len(rows)-1].notice)
		}
		for _, r := range a.Rows() {
			if r.SessionID == "old" && r.State != StateIdle {
				t.Errorf("a dormant chat is %v", r.State)
			}
		}
		// Not known to Go: nothing is stopped or reported.
		a.SetDraft("old", "continue")
		a.Send("old")
	})
	h.Eventually(t, func() bool { return b.has("Prompt new continue") })
	if !b.has("Resume claude /p old claude") || b.has("DraftChanged") {
		t.Errorf("calls %q", b.calls)
	}
	// Events of the resumed session go to the chat; calls about it go to
	// the agent's id.
	s.Bus.Publish(as.Event{SessionID: "new", Kind: as.KindMessageChunk, Text: "back"})
	h.Eventually(t, func() bool { return a.Chat("old").Items[len(a.Chat("old").Items)-1].Text() == "back" })
	h.Do(func() {
		if a.chats["old"].dormant || a.chats["old"].info.Model != "sonnet" {
			t.Errorf("woken %+v", a.chats["old"].info)
		}
		a.Cancel("old")
		a.chats["old"].dispose()
	})
	h.Eventually(t, func() bool { return b.has("Cancel new") && b.has("Stop new") })
}

func TestChatResumeFailsStartsANewOne(t *testing.T) {
	s, h, a, b, rec := setupSession(t)
	b.resumeErr = errors.New("no such conversation")
	restoreSaved(t, s, h, rec, savedChat)
	h.Do(func() { a.Send("old") })
	h.Eventually(t, func() bool { return b.has("Prompt s1 go on") })
	// Go's chat:opened for the new conversation adds no second tab.
	s.Bus.Publish(ChatOpened{Info: as.SessionInfo{ID: "s1", Agent: "claude", Cwd: "/p"}})
	h.Do(func() {
		if len(a.Chats()) != 1 {
			t.Errorf("chats %v", a.Chats())
		}
		items := a.Chat("old").Items
		if !strings.Contains(items[len(items)-1].Text(), "Could not resume the earlier conversation (no such conversation)") {
			t.Errorf("last item %q", items[len(items)-1].Text())
		}
	})
}

func TestDormantChatThatGoStillHasIsLive(t *testing.T) {
	s, h, a, b, rec := setupSession(t)
	b.live = []LiveChat{{ID: "old", Busy: true}}
	b.questions = []as.Question{{SessionID: "old", Request: as.PermissionRequest{ID: "r"}},
		{SessionID: "old", Request: as.PermissionRequest{ID: "q2"}}, {SessionID: "x", Request: as.PermissionRequest{ID: "q3"}}}
	restoreSaved(t, s, h, rec, savedChat)
	h.Eventually(t, func() bool { return !a.chats["old"].dormant })
	h.Do(func() {
		ch := a.Chat("old")
		if !ch.Busy || len(ch.Items) != 5 || ch.Items[2].Settled || ch.Items[4].Request.ID != "q2" {
			t.Errorf("busy %v items %d", ch.Busy, len(ch.Items))
		}
		if len(a.settled) != 0 {
			t.Error("a chat that needs the user stayed hidden")
		}
	})
	// A question that came while nothing listened shows on chat:questions.
	b.mu.Lock()
	b.questions = append(b.questions, as.Question{SessionID: "old", Request: as.PermissionRequest{ID: "q4"}})
	b.mu.Unlock()
	s.Bus.Publish(QuestionsChanged{})
	h.Eventually(t, func() bool { return len(a.Chat("old").Items) == 6 })
}

func TestOpenTaskReopensItsConversation(t *testing.T) {
	s, h, a, b := setup(t)
	var added []string
	shell.Subscribe(s.Bus, func(r files.AddRootRequest) { added = append(added, r.Path) })
	b.tasks = []TaskView{{ID: "t1", Agent: "claude", Engine: "claude", Worktree: "/w/t1", Session: "conv", State: "finished"}}
	h.Do(func() { a.LoadTasks(false) })
	h.Eventually(t, func() bool { return len(a.Tasks()) == 1 })
	h.Do(func() {
		a.OpenTask(taskByID(a, "t1"))
		c := a.chats["conv"]
		if c == nil || !c.dormant || c.info.Cwd != "/w/t1" || s.ActiveTab() != ChatTabID("conv") {
			t.Fatalf("chat %+v active %s", c, s.ActiveTab())
		}
		if rows := c.view.rows(); !strings.HasPrefix(rows[0].notice, "An earlier conversation with claude in t1") {
			t.Errorf("notice %q", rows[0].notice)
		}
	})
	h.Eventually(t, func() bool { return len(added) == 1 && added[0] == "/w/t1" })
	if b.has("Start ") {
		t.Error("a new chat was started")
	}
}
