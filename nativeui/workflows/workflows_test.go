package workflows

import (
	"image"
	"slices"
	"sync"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"

	"flint/internal/feature"
	fw "flint/internal/features/workflows"
	"flint/internal/usage"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
	"flint/nativeui/workflows/cards"
)

func init() { refreshDelay = 5 * time.Millisecond }

type fake struct {
	Backend
	mu       sync.Mutex
	runs     []fw.RunView
	reads    int
	calls    []string
	started  []fw.StartRequest
	answered []string
	// CoordinatePrompt's answer.
	toolOff  bool
	coordErr error
}

func (f *fake) Runs() []fw.RunView {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return slices.Clone(f.runs)
}

func (f *fake) record(s string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, s)
	return nil
}

func (f *fake) List(dir string) (fw.Listing, error) {
	return fw.Listing{Workflows: []fw.WorkflowView{
		{Name: "build", Source: "builtin", Description: "Plan, build, review", Steps: sampleSteps()},
		{Name: "broken", Source: "project", Path: dir + "/.flint/workflows/broken.md", Problem: "no steps"},
	}, Problems: []string{"x.md: bad key"}}, nil
}
func (f *fake) Schedules() []fw.ScheduleView {
	return []fw.ScheduleView{{Name: "nightly", Workflow: "build", Folder: "/w", At: "02:30", Days: []string{"mon", "tue", "wed", "thu", "fri"}, Changed: true}}
}
func (f *fake) Approve(id string) error        { return f.record("approve " + id) }
func (f *fake) SendBack(id, s, n string) error { return f.record("sendBack " + id + " " + s + " " + n) }
func (f *fake) RunCost(id string) (fw.RunCost, error) {
	return fw.RunCost{Total: usage.Totals{InputTokens: 12000, OutputTokens: 400, CostUSD: 1.5}}, nil
}
func (f *fake) StepModels(dir, wf, agent string) ([]fw.StepModelView, error) { return nil, nil }
func (f *fake) Agents() ([]string, string)                                   { return []string{"claude", "codex"}, "claude" }
func (f *fake) Respond(chat, req, opt string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.answered = append(f.answered, chat+" "+req+" "+opt)
	return nil
}
func (f *fake) Start(req fw.StartRequest) (fw.RunView, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.started = append(f.started, req)
	r := fw.RunView{ID: "r9", Workflow: req.Workflow, Title: "New", State: "running", Steps: sampleSteps()}
	f.runs = append(f.runs, r)
	return r, nil
}
func (f *fake) NewWorkflow(dir, name string) (string, error) {
	return dir + "/.flint/workflows/" + name + ".md", nil
}

func (f *fake) count() int { f.mu.Lock(); defer f.mu.Unlock(); return f.reads }

func sampleSteps() []fw.StepView {
	return []fw.StepView{
		{ID: "plan", Title: "Plan", Kind: "agent", State: "done", Output: "ok"},
		{ID: "build", Title: "Build", Kind: "agent", OnFail: "plan", State: "running", Chat: "c1",
			Question: &fw.QuestionView{Chat: "c1", Request: "q1", Title: "Run go test?", Options: []feature.ChatQuestionOption{
				{ID: "y", Name: "Allow", Kind: "allow_once"}, {ID: "a", Name: "Always", Kind: "allow_always"}, {ID: "n", Name: "Deny", Kind: "reject_once"}}}},
		{ID: "check", Title: "Check", Kind: "script", Run: "go test ./...", Artifacts: []string{"report.txt"}},
		{ID: "ok", Title: "Approve", Kind: "gate"},
	}
}

// quiet are the steps without a question (a run not at Build).
func quiet() []fw.StepView {
	st := sampleSteps()
	st[1].Question, st[1].State = nil, "done"
	return st
}

func sampleRuns() []fw.RunView {
	return []fw.RunView{
		{ID: "r1", Workflow: "build", Title: "Rate limit", Dir: "/w", State: "running", Current: 1, Agent: "claude", Steps: sampleSteps(),
			Actions: []string{"pause", "stop"}, Updated: 2, Log: []fw.LogEntry{{At: 1, Text: "Run started"}}},
		{ID: "r2", Workflow: "build", Title: "Docs", Dir: "/w", State: "waiting", NeedsUser: true, Current: 3, Steps: quiet(),
			Actions: []string{"approve", "sendBack", "stop"}, Updated: 1},
		{ID: "r3", Workflow: "build", Dir: "/w", State: "done", Steps: quiet(), Actions: []string{"remove"}},
	}
}

func draw(w interface{ Layout(C) D }, width int) {
	gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(width, 800)), Now: time.Now()}
	w.Layout(gtx)
}

func TestWorkflowsAreaFollowsRuns(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{runs: sampleRuns()}
	var a *Area
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/w", "/api"}})
		a = Install(s, f)
		a.Start()
	})
	for _, id := range []string{"workflows.show", "workflows.run", "workflows.new", "workflows.diagram", "workflows.coordinate"} {
		if _, ok := s.Commands.Get(id); !ok {
			t.Errorf("no command %s", id)
		}
	}
	h.Eventually(t, func() bool { return a.Loaded() && len(a.Runs()) == 3 })
	if n := NeedsYouCount(a.Runs()); n != 2 { // r1's step asks, r2 waits
		t.Fatalf("needs you %d", n)
	}
	n := f.count()
	s.Bus.Publish(Changed{RunID: "r1"})
	s.Bus.Publish(QuestionsChanged{})
	h.Eventually(t, func() bool { return f.count() > n })

	// The run tab opens, follows its cost and draws; the panel and the
	// diagram draw.
	h.Do(func() {
		a.OpenRun("r1")
		tab, ok := s.Tab(RunTabID("r1"))
		if !ok || tab.Title != "Rate limit" {
			t.Fatalf("tab %+v", tab)
		}
		a.runTabs["r1"].SetActive(true)
		a.panel.SetActive(true)
	})
	h.Eventually(t, func() bool { return a.costs["r1"] != nil })
	h.Do(func() {
		draw(a.runTabs["r1"], 1000)
		draw(a.panel, 320)
		a.OpenWorkflowView("/w", "build")
	})
	h.Eventually(t, func() bool { l, _ := a.Listed("/w"); return l != nil })
	h.Do(func() {
		d := a.diagrams[WorkflowTabID("/w", "build")]
		d.picked = 2
		draw(d, 1000)
		s.CloseTab(RunTabID("r1"))
		if len(a.runTabs) != 0 {
			t.Error("run tab still followed")
		}
	})
	// An open request of another area opens the tab.
	s.Bus.Publish(cards.OpenRunRequest{ID: "r2"})
	h.Eventually(t, func() bool { _, ok := s.Tab(RunTabID("r2")); return ok })
}

func TestWorkflowsActionsAndDialogs(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{runs: sampleRuns()}
	var opened []files.OpenFileRequest
	var mu sync.Mutex
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { mu.Lock(); opened = append(opened, r); mu.Unlock() })
	var a *Area
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/w", "/api"}})
		a = Install(s, f)
		a.Start()
	})
	h.Eventually(t, func() bool { return a.Loaded() })
	h.Do(func() { a.Perform("r2", "approve") })
	h.Eventually(t, func() bool { f.mu.Lock(); defer f.mu.Unlock(); return slices.Contains(f.calls, "approve r2") })

	// Send back… opens its dialog; sending calls Go.
	h.Do(func() {
		a.Perform("r2", "sendBack")
		if a.Dialog() != "sendBack" {
			t.Errorf("dialog %q", a.Dialog())
		}
		a.SendBack("r2", DefaultSendBack(*a.Run("r2")), " again ", func(string) {})
	})
	h.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return slices.Contains(f.calls, "sendBack r2 build again")
	})

	// The question of a step is answered through the chat.
	h.Do(func() { a.Answer(*a.Run("r1").Steps[1].Question, "y", func() {}) })
	h.Eventually(t, func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.answered) == 1 && f.answered[0] == "c1 q1 y"
	})

	// Run Workflow… draws, starts and opens the run's tab.
	h.Do(func() { a.OpenRunDialog("build", "/w") })
	time.Sleep(20 * time.Millisecond)
	h.Do(func() {
		if a.Dialog() != "run" {
			t.Fatalf("dialog %q", a.Dialog())
		}
		a.CloseDialog()
		a.StartRun(fw.StartRequest{Dir: "/w", Workflow: "build", Description: " do it ", Agent: "claude"}, func(err string) {
			if err != "" {
				t.Error(err)
			}
		})
	})
	h.Eventually(t, func() bool { _, ok := s.Tab(RunTabID("r9")); return ok })
	if r := f.started[0]; r.Description != "do it" || r.Repos == nil {
		t.Errorf("start %+v", r)
	}
	// New Workflow… writes the file and opens it.
	h.Do(func() {
		a.CreateWorkflow("/w", "ship-it", func(string) {})
	})
	h.Eventually(t, func() bool { mu.Lock(); defer mu.Unlock(); return len(opened) == 1 })
	if opened[0].Path != "/w/.flint/workflows/ship-it.md" {
		t.Errorf("opened %+v", opened)
	}
	// The dialogs draw.
	for _, open := range []func(){func() { a.OpenRunDialog("build", "/w") }, a.OpenNewDialog, func() { a.OpenSendBack("r2") }, func() { a.OpenScheduleReview(f.Schedules()[0]) }} {
		h.Do(open)
		time.Sleep(20 * time.Millisecond)
		h.Do(func() {
			gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(600, 800)), Now: time.Now()}
			a.dlg.content(gtx)
			a.CloseDialog()
		})
	}
}

func TestWorkflowsModel(t *testing.T) {
	runs := sampleRuns()
	gs := GroupRuns(runs)
	if len(gs) != 2 || gs[0].ID != "needs" || len(gs[0].Runs) != 2 || gs[1].ID != "finished" {
		t.Fatalf("groups %+v", gs)
	}
	if a := OrderedActions([]string{"stop", "retry", "recheck", "unknown"}); len(a) != 3 || a[0].Name != "recheck" || a[1].Tone != "default" {
		t.Errorf("ordered %+v", a)
	}
	if p := PrimaryAction([]string{"sendBack", "approve"}); p == nil || p.Name != "approve" {
		t.Errorf("primary %+v", p)
	}
	if got := ActionHint(*PrimaryAction([]string{"approve"}), runs[1]); got != "Approve and finish the run" {
		t.Errorf("hint %q", got)
	}
	if got := WaitingNote(runs[1]); got != "Your turn: approve and finish the run. Or send the work back to an earlier step with a note." {
		t.Errorf("waiting %q", got)
	}
	r := runs[0]
	r.Current = 2 // at Check, whose failure goes nowhere: the nearest agent step before it
	if got := DefaultSendBack(r); got != "build" {
		t.Errorf("send back %q", got)
	}
	r.Steps[2].OnFail = "plan"
	if got := DefaultSendBack(r); got != "plan" {
		t.Errorf("send back on-fail %q", got)
	}
	if NameProblem("Ship") == "" || NameProblem("-x") == "" || NameProblem("ship-it") != "" {
		t.Error("name rule")
	}
	if TaskProblem("  ") == "" || TaskProblem("go") != "" {
		t.Error("task rule")
	}
	if DaysText([]string{"sat", "sun"}) != "weekends" || DaysText(nil) != "every day" || DaysText([]string{"wed", "mon"}) != "Mon, Wed" {
		t.Error("days")
	}
	now := time.Date(2026, 3, 3, 10, 0, 0, 0, time.Local)
	if got := FormatWhen(now.Add(24*time.Hour).Unix(), now); got != "tomorrow 10:00" {
		t.Errorf("when %q", got)
	}
	if got := FormatWhen(now.Add(72*time.Hour).Unix(), now); got != "6 Mar 10:00" {
		t.Errorf("when %q", got)
	}
	if got := CostLabel(usage.Totals{InputTokens: 412000, CostUSD: 3.1}, true); got != "412k tokens · ≈$3.10" {
		t.Errorf("cost %q", got)
	}
	if l := LookOf(&runs[0], 1, runs[0].Steps[1]); l.Status != "asking" || l.Label != WaitingForAnswer {
		t.Errorf("look %+v", l)
	}
	if l := LookOf(&runs[1], 3, runs[1].Steps[3]); l.Status != "waiting" {
		t.Errorf("look %+v", l)
	}
	if bs := QuestionButtons(*runs[0].Steps[1].Question); len(bs) != 2 || !bs[0].Primary {
		t.Errorf("buttons %+v", bs)
	}
	if done, total, text := Progress(runs[0]); done != 1 || total != 4 || text != "1 of 4 steps done" {
		t.Errorf("progress %d %d %q", done, total, text)
	}
	if got := RunStatus(runs[0], now); got != "Step 2 of 4 · Build" {
		t.Errorf("status %q", got)
	}
	if !AffectsWorkflows([]string{"/w/.flint/workflows/a.md"}) || AffectsWorkflows([]string{"/w/a.md"}) {
		t.Error("workflow files")
	}
	if got := PreviewModel(fw.StepModelView{Engine: "claude", From: "step", Model: "opus"}, "strong"); got != "strong · opus" {
		t.Errorf("preview %q", got)
	}
	if h := History(runs, "/w", "build"); len(h) != 3 {
		t.Errorf("history %+v", h)
	}
	if got := NeedsYouText(1); got != "Workflows: 1 needs you" {
		t.Errorf("%q", got)
	}
}

func TestTreeMenuShowsTheDiagram(t *testing.T) {
	if !IsWorkflowFile("/w/.flint/workflows/broken.md") || IsWorkflowFile("/w/docs/workflows/x.md") || IsWorkflowFile("/w/.flint/workflows/a/b.md") {
		t.Fatal("IsWorkflowFile")
	}
	if WorkflowFileRoot("/w/.flint/workflows/broken.md") != "/w" || WorkflowFileRoot("/w/x.md") != "" {
		t.Fatal("WorkflowFileRoot")
	}
	s, h := shelltest.New(t, false)
	var menus []files.TreeMenu
	h.Do(func() {
		shell.Subscribe(s.Bus, func(m files.TreeMenu) { menus = append(menus, m) })
		s.SetWorkspace(shell.Workspace{Roots: []string{"/w"}})
		Install(s, &fake{runs: sampleRuns()})
	})
	h.Do(func() {
		if len(menus) != 1 {
			t.Fatalf("menus %d", len(menus))
		}
		if menus[0].Items([]files.TreeTarget{{Path: "/w/main.go"}}) != nil ||
			menus[0].Items([]files.TreeTarget{{Path: "/w/.flint/workflows/broken.md"}, {Path: "/w/x"}}) != nil {
			t.Error("entries for other files")
		}
		items := menus[0].Items([]files.TreeTarget{{Path: "/w/.flint/workflows/broken.md"}})
		if len(items) != 1 || items[0].Label != "Show Workflow Diagram" {
			t.Fatalf("items %+v", items)
		}
		items[0].Run()
	})
	h.Eventually(t, func() bool { _, ok := s.Tab(WorkflowTabID("/w", "broken")); return ok })
}
