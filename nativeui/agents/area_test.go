package agents

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/fuzzy"
	"flint/internal/git"
	"flint/internal/prompts"
	"flint/internal/settings"
	"flint/internal/usage"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fakeBackend records the calls the area makes.
type fakeBackend struct {
	mu       sync.Mutex
	calls    []string
	n        int
	policy   as.Policy
	tasks    []TaskView
	created  []TaskView
	startErr error
	budget   BudgetStatus
	summary  UsageView
	remove   RemoveInfo
	redact   func(RedactContext) (RedactContext, error)
	// ResumeBackend
	resumeErr error
	resumeID  string // the id Resume answers with ("": the one asked)
	live      []LiveChat
	questions []as.Question
	// AgentDefsAPI
	defs      AgentDefinitions
	createErr error
	// PromptsAPI, FindFiles
	prompts []prompts.Prompt
	expand  func(root, name string, in PromptInput) (string, error)
	found   []fuzzy.Match
}

func (f *fakeBackend) Resume(agent, cwd, id, engine string) (as.SessionInfo, error) {
	f.record("Resume %s %s %s %s", agent, cwd, id, engine)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.resumeErr != nil {
		return as.SessionInfo{}, f.resumeErr
	}
	if f.resumeID != "" {
		id = f.resumeID
	}
	return as.SessionInfo{ID: id, Agent: agent, Engine: "claude", Cwd: cwd, Model: "sonnet"}, nil
}
func (f *fakeBackend) Live() []LiveChat {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.live)
}
func (f *fakeBackend) Questions() []as.Question {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.questions)
}

func (f *fakeBackend) record(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fakeBackend) has(prefix string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.ContainsFunc(f.calls, func(c string) bool { return strings.HasPrefix(c, prefix) })
}

func (f *fakeBackend) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, c := range f.calls {
		if strings.HasPrefix(c, prefix) {
			n++
		}
	}
	return n
}

func (f *fakeBackend) Agents() []string { return []string{"claude", "codex"} }
func (f *fakeBackend) Start(agent, cwd string) (as.SessionInfo, error) {
	f.record("Start %s %s", agent, cwd)
	if f.startErr != nil {
		return as.SessionInfo{}, f.startErr
	}
	f.mu.Lock()
	f.n++
	id := fmt.Sprintf("s%d", f.n)
	f.mu.Unlock()
	return as.SessionInfo{ID: id, Agent: agent, Engine: agent, Cwd: cwd, Model: "opus"}, nil
}
func (f *fakeBackend) Prompt(id, text string, atts []as.Attachment) error {
	var paths []string
	for _, a := range atts {
		paths = append(paths, a.Path)
	}
	f.record("Prompt %s %s %v", id, text, paths)
	return nil
}
func (f *fakeBackend) Cancel(id string) error { f.record("Cancel %s", id); return nil }
func (f *fakeBackend) Respond(id, req, opt string) error {
	f.record("Respond %s %s %s", id, req, opt)
	return nil
}
func (f *fakeBackend) Stop(id string) error        { f.record("Stop %s", id); return nil }
func (f *fakeBackend) Policy() as.Policy           { return f.policy }
func (f *fakeBackend) SetPolicy(p as.Policy) error { f.record("SetPolicy %+v", p); return nil }
func (f *fakeBackend) DraftChanged(id string, o bool) error {
	f.record("DraftChanged %s %v", id, o)
	return nil
}
func (f *fakeBackend) RedactContext(in RedactContext) (RedactContext, error) {
	f.record("RedactContext %s", in.Prompt)
	if f.redact != nil {
		return f.redact(in)
	}
	return in, nil
}
func (f *fakeBackend) PreferredAgent() string { return "codex" }
func (f *fakeBackend) ListAll(dirs []string) ([]TaskView, error) {
	f.record("ListAll %v", dirs)
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.tasks), nil
}
func (f *fakeBackend) Changes(id string) (git.DiffStat, error) {
	f.record("Changes %s", id)
	return git.DiffStat{Count: 1, Added: 3, Deleted: 1, Files: []git.FileStat{{Path: "a.go", Added: 3, Deleted: 1}}}, nil
}
func (f *fakeBackend) CreateGroup(r NewTaskGroup) ([]TaskView, error) {
	f.record("CreateGroup %s %s %v", r.Description, r.Base, r.Agents)
	return f.created, nil
}
func (f *fakeBackend) StartDone(id string) error { f.record("StartDone %s", id); return nil }
func (f *fakeBackend) StartNow(id string) (TaskView, error) {
	f.record("StartNow %s", id)
	return TaskView{ID: id, Agent: "claude", Worktree: "/w/" + id, Prompt: "go"}, nil
}
func (f *fakeBackend) StartQueued() { f.record("StartQueued") }
func (f *fakeBackend) Merge(id string) (MergeResult, error) {
	f.record("Merge %s", id)
	return MergeResult{Merged: true}, nil
}
func (f *fakeBackend) CreatePullRequest(id string) (string, error) {
	f.record("CreatePullRequest %s", id)
	return "https://example.test/pr/1", nil
}
func (f *fakeBackend) RemoveCheck(id string) (RemoveInfo, error) {
	f.record("RemoveCheck %s", id)
	return f.remove, nil
}
func (f *fakeBackend) Remove(id string, o RemoveOptions) (RemoveResult, error) {
	f.record("Remove %s %+v", id, o)
	return RemoveResult{}, nil
}
func (f *fakeBackend) Summary(q usage.Query) UsageView {
	f.record("Summary %+v", q)
	return f.summary
}
func (f *fakeBackend) Budget(id string) BudgetStatus { f.record("Budget %s", id); return f.budget }
func (f *fakeBackend) Override(id string) error      { f.record("Override %s", id); return nil }
func (f *fakeBackend) ExportCSV(q usage.Query) (string, error) {
	f.record("ExportCSV %+v", q)
	return "/tmp/u.csv", nil
}
func (f *fakeBackend) Branches(dir string) ([]git.Branch, error) {
	return []git.Branch{{Name: "main", Current: true}, {Name: "origin/main", Remote: true}, {Name: "dev"}}, nil
}
func (f *fakeBackend) AgentTaskSettings() settings.AgentTasks {
	return settings.AgentTasks{BranchPrefix: "agent/", MaxParallel: 3}
}
func (f *fakeBackend) OpenURL(url string) error { f.record("OpenURL %s", url); return nil }

func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend) {
	return setupWith(t, nil)
}

// setupWith is setup with the backend prepared by prep first.
func setupWith(t *testing.T, prep func(*fakeBackend)) (*shell.Shell, *shelltest.Host, *Area, *fakeBackend) {
	s, h := shelltest.New(t, false)
	b := &fakeBackend{}
	if prep != nil {
		prep(b)
	}
	var a *Area
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}, Trusted: map[string]bool{"/p": true}})
		a = Install(s, b)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.policy != nil })
	return s, h, a, b
}

// startChat starts a chat with claude in /p and returns its id.
func startChat(t *testing.T, h *shelltest.Host, a *Area) string {
	t.Helper()
	var id string
	h.Do(func() { a.StartChat("claude", "/p", func(x string) { id = x }) })
	h.Eventually(t, func() bool { return id != "" })
	return id
}

func TestStartChatOpensATabAndRegistersCommands(t *testing.T) {
	s, h, a, b := setup(t)
	h.Do(func() {
		if _, ok := s.Commands.Get("agent.newChat.codex"); !ok {
			t.Error("no New Chat with codex")
		}
		if a.quickAgent() != "codex" {
			t.Errorf("quick agent %q, want the preferred one", a.quickAgent())
		}
		if !s.Commands.Run("agent.newChat.claude") {
			t.Error("agent.newChat.claude did not run")
		}
	})
	h.Eventually(t, func() bool { return len(a.Chats()) == 1 })
	h.Do(func() {
		tab, ok := s.Tab(ChatTabID("s1"))
		if !ok || tab.Kind != TabKind || tab.Title != "claude" || s.ActiveTab() != ChatTabID("s1") {
			t.Errorf("tab %+v active %s", tab, s.ActiveTab())
		}
	})
	if !b.has("Start claude /p") {
		t.Error(b.calls)
	}
	h.Eventually(t, func() bool { return b.has("Budget s1") })
	// Go's chat:opened for the same chat adds nothing; another one opens in
	// the background.
	h.Do(func() {
		s.Bus.Publish(ChatOpened{Info: as.SessionInfo{ID: "s1", Agent: "claude"}})
		s.Bus.Publish(ChatOpened{Info: as.SessionInfo{ID: "child", Agent: "codex", Cwd: "/p"}, Parent: "s1", Background: true})
	})
	h.Eventually(t, func() bool { return len(a.Chats()) == 2 })
	h.Do(func() {
		if s.ActiveTab() != ChatTabID("s1") {
			t.Errorf("a background chat took the focus: %s", s.ActiveTab())
		}
	})
}

func TestStartFailureToasts(t *testing.T) {
	s, h, a, b := setup(t)
	b.startErr = errors.New("not installed")
	h.Do(func() { a.StartChat("claude", "/p") })
	h.Eventually(t, func() bool { return len(s.Toasts()) > 0 })
	if got := s.Toasts()[0]; got != "Could not start claude: not installed" {
		t.Errorf("toast %q", got)
	}
}

func TestSendStreamToolsQuestionsAndStop(t *testing.T) {
	s, h, a, b := setup(t)
	id := startChat(t, h, a)
	h.Do(func() {
		a.Attach(id, as.Attachment{Path: "/p/a.go"})
		a.Attach(id, as.Attachment{Path: "/p/a.go"}) // once
		a.chats[id].view.setDraft("  fix it  ")
		a.Send(id)
		ch := a.Chat(id)
		if !ch.Busy || len(ch.Items) != 1 || ch.Items[0].Text() != "fix it" || a.chats[id].view.draft() != "" {
			t.Errorf("after send: busy %v items %d", ch.Busy, len(ch.Items))
		}
		a.Send(id) // busy: nothing
	})
	h.Eventually(t, func() bool { return b.has("Prompt s1 fix it [/p/a.go]") })
	if b.count("Prompt") != 1 {
		t.Error("a busy chat sent again")
	}
	for _, e := range []as.Event{
		{SessionID: id, Kind: as.KindTurnStart},
		{SessionID: id, Kind: as.KindMessageChunk, Text: "Look"},
		{SessionID: id, Kind: as.KindMessageChunk, Text: "ing"},
		{SessionID: id, Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t", Kind: "edit", Status: "in_progress", Paths: []string{"/p/a.go"}}},
		{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r", Options: []as.PermissionOption{{ID: "ok", Name: "Allow", Kind: "allow_once"}}}},
		{SessionID: "other", Kind: as.KindMessageChunk, Text: "dropped"},
	} {
		s.Bus.Publish(e)
	}
	h.Eventually(t, func() bool { return len(a.Chat(id).Items) == 4 })
	h.Do(func() {
		if a.Chat(id).Items[1].Text() != "Looking" {
			t.Errorf("streamed %q", a.Chat(id).Items[1].Text())
		}
		rows := a.Rows()
		if len(rows) != 1 || rows[0].State != StateWaiting {
			t.Errorf("rows %+v", rows)
		}
		a.Respond(id, "r", "ok", "Allow")
		if a.Chat(id).HasOpenQuestion() {
			t.Error("the answer must show at once")
		}
		a.Cancel(id)
	})
	h.Eventually(t, func() bool { return b.has("Respond s1 r ok") && b.has("Cancel s1") })

	// Closing a working chat asks first; Stop stops the agent.
	h.Do(func() { s.RequestCloseTab(ChatTabID(id)) })
	d := waitDialog(t, s)
	if !strings.HasPrefix(d.Title, "The agent is still working") {
		t.Fatalf("question %q", d.Title)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { return b.has("Stop s1") })
	h.Do(func() {
		if len(a.Chats()) != 0 {
			t.Error("closed chat still listed")
		}
	})
	s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindMessageChunk, Text: "late"}) // dropped, no panic
}

func TestTurnEndOutOfSightIsUnseenUntilShown(t *testing.T) {
	s, h, a, _ := setup(t)
	id := startChat(t, h, a)
	h.Do(func() {
		s.RegisterTabKind(shell.TabKind{ID: "file"})
		s.OpenTab(shell.Tab{ID: "file:/p/a.go", Kind: "file", Path: "/p/a.go", Content: nop{}})
	})
	s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindTurnStart})
	s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: "end_turn"})
	h.Eventually(t, func() bool { r := a.Rows(); return len(r) == 1 && r[0].State == StateFinishedUnseen })
	h.Do(func() {
		if AttentionCount(a.Rows()) != 1 {
			t.Error("the badge counts a finished, unseen chat")
		}
		// The current file is attached from the chat's button.
		s.ActivateTab(ChatTabID(id))
		a.chats[id].view.attachActiveFile()
		if got := a.chats[id].attachments; len(got) != 1 || got[0].Path != "/p/a.go" {
			t.Errorf("attachments %v", got)
		}
		if r := a.Rows(); r[0].State != StateIdle {
			t.Errorf("a shown chat is seen: %s", r[0].State)
		}
	})
}

func TestSettleHidesUntilNeeded(t *testing.T) {
	s, h, a, _ := setup(t)
	id := startChat(t, h, a)
	h.Do(func() {
		a.Settle(id) // the only tab: refused
		if len(s.Toasts()) != 1 {
			t.Errorf("toasts %v", s.Toasts())
		}
		s.RegisterTabKind(shell.TabKind{ID: "file"})
		s.AddTab(shell.Tab{ID: "file:/p/a.go", Kind: "file", Content: nop{}})
		a.Settle(id)
		if r := a.Rows(); !r[0].Hidden {
			t.Error("settled chat not hidden")
		}
		menu := a.tabMenu(ChatTabID(id))
		if len(menu) != 1 || menu[0].Label != "Hide Until Agent Needs Me" {
			t.Errorf("menu %+v", menu)
		}
	})
	// A question draws it again.
	s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindTurnStart})
	s.Bus.Publish(as.Event{SessionID: id, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r"}})
	h.Eventually(t, func() bool { return len(a.settled) == 0 })
	h.Do(func() {
		a.Settle(id)
		if len(s.Toasts()) != 2 || s.Toasts()[1] != "This agent already needs you" {
			t.Errorf("toasts %v", s.Toasts())
		}
	})
}

func TestPolicyCommandsAndTerminalAgents(t *testing.T) {
	s, h, a, b := setup(t)
	h.Do(func() {
		if !s.Commands.Run("agent.policy.autoApproveEdits") {
			t.Fatal("policy toggle did not run")
		}
		if !a.policy.AutoApproveEdits || s.Toasts()[0] != "Agent may now edit files" {
			t.Errorf("policy %+v toasts %v", a.policy, s.Toasts())
		}
	})
	h.Eventually(t, func() bool { return b.has("SetPolicy {AutoApproveEdits:true") })

	h.Do(func() {
		s.RegisterTabKind(shell.TabKind{ID: "terminal"})
		s.OpenTab(shell.Tab{ID: "term:t1", Kind: "terminal", Title: "claude", Path: "/p", Content: nop{}})
		s.AddTab(shell.Tab{ID: "term:t2", Kind: "terminal", Title: "codex", Path: "/q", Content: nop{}})
	})
	s.Bus.Publish(TerminalAgent{ID: "t1", State: "working"})
	s.Bus.Publish(TerminalAgent{ID: "t2", State: "done"})
	h.Eventually(t, func() bool { return len(a.Rows()) == 2 })
	h.Do(func() {
		r := a.Rows()
		if r[0].TerminalID != "t2" || r[0].State != StateFinishedUnseen || r[1].State != StateWorking || r[1].Project != "p" {
			t.Errorf("rows %+v", r)
		}
		a.FocusRow(r[0])
		if s.ActiveTab() != "term:t2" || a.Rows()[0].State != StateWorking {
			t.Errorf("active %s rows %+v", s.ActiveTab(), a.Rows())
		}
		s.CloseTab("term:t1")
		if len(a.Rows()) != 1 {
			t.Error("a closed terminal stays listed")
		}
	})
}

func TestTasksFollowedWhileShown(t *testing.T) {
	s, h, a, b := setup(t)
	b.tasks = []TaskView{{ID: "t1", Title: "Fix", Agent: "claude", Worktree: "/w/t1", State: "finished", Ahead: 1, Branch: "agent/fix", Base: "main"}}
	h.Eventually(t, func() bool { return b.has("StartQueued") }) // the folder is open
	if b.has("ListAll") {
		t.Fatal("tasks listed while no panel shows them")
	}
	h.Do(func() { a.tasksPanel.SetActive(true) }) // the shell does this when it draws the panel
	h.Eventually(t, func() bool { return len(a.Tasks()) == 1 && a.tasks.changes["t1"].Count == 1 })
	b.mu.Lock()
	b.tasks = append(b.tasks, TaskView{ID: "t2", Worktree: "/w/t2", State: "queued", Prompt: "go"})
	b.mu.Unlock()
	s.Bus.Publish(TasksChanged{})
	h.Eventually(t, func() bool { return len(a.Tasks()) == 2 })
	s.Bus.Publish(files.Changed{Paths: []string{"/w/t1/a.go"}})
	h.Eventually(t, func() bool { return b.count("Changes t1") >= 2 })

	h.Do(func() {
		tk := taskByID(a, "t1")
		a.ToggleChanges(tk)
		if !a.tasks.expanded[tk.ID] {
			t.Error("not expanded")
		}
		a.OpenTask(tk) // no chat yet: one starts in the worktree
	})
	h.Eventually(t, func() bool { return b.has("Start claude /w/t1") })
	h.Eventually(t, func() bool { return len(a.Chats()) == 1 })
	h.Do(func() {
		s.ActivateTab(ChatTabID("s1"))
		s.ShowPanel(PanelTasks)
		a.OpenTask(taskByID(a, "t1")) // its chat is shown
		if b.count("Start ") != 1 {
			t.Error("a second chat was started")
		}
		a.StartQueuedNow(taskByID(a, "t2"))
	})
	h.Eventually(t, func() bool { return b.has("StartDone t2") && b.has("Prompt s2 go") })
}

func TestMergeAndRemoveAsk(t *testing.T) {
	s, h, a, b := setup(t)
	tk := TaskView{ID: "t1", Title: "Fix", Worktree: "/w/t1", Branch: "agent/fix", Base: "main", Ahead: 2, State: "finished"}
	var merged bool
	h.Do(func() { a.MergeTask(tk, func(ok bool) { merged = ok }) })
	d := waitDialog(t, s)
	if d.Title != "Merge agent/fix (2 commit(s)) into main?" {
		t.Fatalf("question %q", d.Title)
	}
	s.Dialogs.Answer(d, 0)
	h.Eventually(t, func() bool { return merged })

	b.remove = RemoveInfo{Changes: 1, Unmerged: 3}
	h.Do(func() {
		a.Adopt(as.SessionInfo{ID: "c", Agent: "claude", Cwd: "/w/t1"}, "", false)
		a.RemoveTask(tk)
	})
	for i, want := range []string{"Remove the task", "Its worktree has 1 uncommitted", "The branch has 3 commit(s)"} {
		d := waitDialog(t, s)
		if !strings.Contains(d.Title+d.Message, want) {
			t.Fatalf("question %d %q, want %q", i, d.Title, want)
		}
		ans := 0
		if i == 2 {
			ans = -1 // keep the branch
		}
		s.Dialogs.Answer(d, ans)
		h.Eventually(t, func() bool { return s.Dialogs.Current() != d })
	}
	h.Eventually(t, func() bool { return b.has("Remove t1 {DiscardChanges:true DeleteBranch:false}") })
	if !b.has("Stop c") {
		t.Error("the task's chat was not stopped")
	}
}

func TestNewTaskStartsChats(t *testing.T) {
	s, h, a, b := setup(t)
	b.created = []TaskView{{ID: "t1", Agent: "claude", Worktree: "/w/t1"}, {ID: "t2", Agent: "codex", Worktree: "/w/t2", State: "queued"}}
	h.Do(func() {
		if !s.Commands.Run("agent.newTask") {
			t.Fatal("agent.newTask")
		}
		if id, _ := s.ActivePanel(); id != PanelTasks || !a.FormOpen() {
			t.Errorf("panel %s form %v", id, a.FormOpen())
		}
	})
	h.Eventually(t, func() bool { return a.tasksPanel.form.base.Value == "main" })
	var problem = "-"
	h.Do(func() {
		a.StartTasks(" Fix login \nmore", []string{"claude", "codex"}, "main", func(p string) { problem = p })
	})
	h.Eventually(t, func() bool { return problem == "" && b.has("StartDone t1") })
	if !b.has("Prompt s1 Fix login \nmore") || b.has("StartDone t2") {
		t.Error(b.calls)
	}
	h.Do(func() {
		if got := s.Toasts(); len(got) != 1 || got[0] != "1 task is queued: it starts when a working task settles" {
			t.Errorf("toasts %v", got)
		}
	})
}

func TestUsagePanelAndBudgets(t *testing.T) {
	s, h, a, b := setup(t)
	b.summary = UsageView{Summary: usage.Summary{RetentionDays: 90}}
	b.budget = BudgetStatus{Alerts: []usage.Alert{{Scope: "day", Kind: "usd", Limit: 5, Spent: 6}}, Pause: true}
	if b.has("Summary") {
		t.Fatal("summary read while hidden")
	}
	h.Do(func() { a.usagePanel.SetActive(true) })
	h.Eventually(t, func() bool { return a.usagePanel.view != nil })
	h.Do(func() { a.usagePanel.setFilter(usage.Query{Days: 7, Project: "/p"}) })
	h.Eventually(t, func() bool { return b.has("Summary {Project:/p Task: Days:7}") })
	id := startChat(t, h, a)
	h.Eventually(t, func() bool { return a.chats[id].budget != nil })
	s.Bus.Publish(UsageChanged{})
	h.Eventually(t, func() bool { return b.count("Summary") >= 3 && b.count("Budget s1") >= 2 })
	s.Bus.Publish(UsageAlert{SessionID: id, Alert: b.budget.Alerts[0]})
	h.Eventually(t, func() bool { return len(s.Toasts()) == 1 })
	if got := s.Toasts()[0]; got != "Agent budget: Daily budget reached: $6.00 of $5.00" {
		t.Errorf("toast %q", got)
	}
	h.Do(func() {
		a.ContinueOverBudget(id)
		a.usagePanel.exportCSV()
	})
	h.Eventually(t, func() bool { return b.has("Override s1") && b.has("ExportCSV") })
	h.Eventually(t, func() bool { return len(s.Toasts()) == 2 })
}

func TestDraftReported(t *testing.T) {
	_, h, a, b := setup(t)
	id := startChat(t, h, a)
	h.Do(func() {
		a.chats[id].view.setDraft("half")
		a.chats[id].reportDraft()
	})
	h.Eventually(t, func() bool { return b.has("DraftChanged s1 true") })
	h.Do(func() {
		a.chats[id].view.setDraft("")
		a.chats[id].reportDraft()
	})
	h.Eventually(t, func() bool { return b.has("DraftChanged s1 false") })
}

type nop struct{}

func (nop) Layout(gtx shell.C) shell.D { return shell.D{} }

func waitDialog(t *testing.T, s *shell.Shell) *shell.Dialog {
	t.Helper()
	for range 2000 {
		if d := s.Dialogs.Current(); d != nil {
			return d
		}
		time.Sleep(2 * time.Millisecond)
	}
	t.Fatal("no question shown")
	return nil
}

func taskByID(a *Area, id string) TaskView {
	for _, t := range a.Tasks() {
		if t.ID == id {
			return t
		}
	}
	return TaskView{}
}
