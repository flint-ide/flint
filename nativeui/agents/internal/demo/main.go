// Command demo draws the agents area in a shell window against a scripted
// fake backend: no agent runs, nothing reaches the network. A chat with a
// streamed answer, a tool call and a question opens at start; two tasks and a
// month of usage are made up. It exists to look at the area by hand:
//
//	demo [panel]
//
// panel is the side panel shown at start: agents (default), tasks or usage.
package main

import (
	"fmt"
	"os"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	as "flint/internal/agentsession"
	"flint/internal/fuzzy"
	"flint/internal/git"
	"flint/internal/prompts"
	"flint/internal/settings"
	"flint/internal/usage"
	"flint/nativeui/agents"
	"flint/nativeui/shell"
	"flint/nativeui/theme"
)

// host queues posts for the window's goroutine.
type host struct {
	w     *app.Window
	mu    sync.Mutex
	posts []func()
}

func (h *host) Post(f func()) {
	h.mu.Lock()
	h.posts = append(h.posts, f)
	h.mu.Unlock()
	h.w.Invalidate()
}
func (h *host) Invalidate() { h.w.Invalidate() }
func (h *host) take() []func() {
	h.mu.Lock()
	defer h.mu.Unlock()
	p := h.posts
	h.posts = nil
	return p
}

const root = "/home/demo/shop"

// fake answers like Flint's backend would, from made-up data.
type fake struct {
	s  *shell.Shell
	mu sync.Mutex
	n  int
}

func (f *fake) Agents() []string { return []string{"claude", "codex"} }
func (f *fake) Start(agent, cwd string) (as.SessionInfo, error) {
	f.mu.Lock()
	f.n++
	id := fmt.Sprintf("s%d", f.n)
	f.mu.Unlock()
	return as.SessionInfo{ID: id, Agent: agent, Engine: agent, Cwd: cwd, Model: "opus"}, nil
}

// Prompt plays a turn: text, a tool call, a question.
func (f *fake) Prompt(id, text string, _ []as.Attachment) error {
	go func() {
		ev := func(e as.Event) {
			e.SessionID = id
			f.s.Bus.Publish(e)
			time.Sleep(60 * time.Millisecond)
		}
		ev(as.Event{Kind: as.KindTurnStart})
		ev(as.Event{Kind: as.KindPlan, Plan: []as.PlanEntry{{Content: "Find the login handler", Status: "completed"}, {Content: "Fix the session check", Status: "in_progress"}, {Content: "Run the tests", Status: "pending"}}})
		for _, w := range []string{"The login ", "handler compares the **expiry** ", "with `<` instead of `<=`, so a session ", "that expires this second is still accepted.\n\n", "I'll fix it in `auth/session.go`:\n\n```go\nif now.After(s.Expires) {\n\treturn ErrExpired\n}\n```\n"} {
			ev(as.Event{Kind: as.KindMessageChunk, Text: w})
		}
		ev(as.Event{Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t1", Title: "Read auth/session.go", Kind: "read", Status: "completed", Paths: []string{root + "/auth/session.go"}}})
		ev(as.Event{Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t2", Title: "go test ./auth/...", Kind: "execute", Status: "completed", Input: "go test ./auth/...", Output: "ok  \tshop/auth\t0.412s"}})
		ev(as.Event{Kind: as.KindToolCall, ToolCall: &as.ToolCall{ID: "t3", Title: "Edit auth/session.go", Kind: "edit", Status: "pending", Paths: []string{root + "/auth/session.go"}}})
		ev(as.Event{Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r1", ToolCall: as.ToolCall{ID: "t3", Title: "Edit auth/session.go", Kind: "edit"},
			Options: []as.PermissionOption{{ID: "a", Name: "Allow", Kind: "allow_once"}, {ID: "aa", Name: "Always allow", Kind: "allow_always"}, {ID: "r", Name: "Reject", Kind: "reject_once"}}}})
	}()
	return nil
}
func (f *fake) Cancel(string) error                                                 { return nil }
func (f *fake) Respond(id, req, opt string) error                                   { return nil }
func (f *fake) Stop(string) error                                                   { return nil }
func (f *fake) Policy() as.Policy                                                   { return as.Policy{AutoApproveReads: true} }
func (f *fake) SetPolicy(as.Policy) error                                           { return nil }
func (f *fake) DraftChanged(string, bool) error                                     { return nil }
func (f *fake) RedactContext(in agents.RedactContext) (agents.RedactContext, error) { return in, nil }
func (f *fake) PreferredAgent() string                                              { return "claude" }
func (f *fake) StartDone(string) error                                              { return nil }
func (f *fake) StartQueued()                                                        {}
func (f *fake) Override(string) error                                               { return nil }
func (f *fake) OpenURL(string) error                                                { return nil }
func (f *fake) Budget(string) agents.BudgetStatus                                   { return agents.BudgetStatus{} }
func (f *fake) AgentTaskSettings() settings.AgentTasks                              { return settings.AgentTasks{} }
func (f *fake) Branches(string) ([]git.Branch, error) {
	return []git.Branch{{Name: "main", Current: true}, {Name: "release"}}, nil
}
func (f *fake) ListAll([]string) ([]agents.TaskView, error) {
	now := time.Now().Unix()
	return []agents.TaskView{
		{ID: "t1", Title: "Fix the expired-session check", Agent: "claude", Branch: "agent/fix-session", Base: "main", Worktree: root + "-wt/fix-session", Checkout: root, CreatedAt: now - 3600, State: "finished", Ahead: 2, Tokens: 182_000, CostUSD: 0.84},
		{ID: "t2", Title: "Add rate limiting to /login", Agent: "codex", Branch: "agent/rate-limit", Base: "main", Worktree: root + "-wt/rate-limit", Checkout: root, CreatedAt: now - 600, State: "queued"},
	}, nil
}
func (f *fake) Changes(string) (git.DiffStat, error) {
	return git.DiffStat{Count: 2, Added: 14, Deleted: 3, Files: []git.FileStat{{Path: "auth/session.go", Added: 4, Deleted: 2}, {Path: "auth/session_test.go", Added: 10, Deleted: 1}}}, nil
}
func (f *fake) CreateGroup(agents.NewTaskGroup) ([]agents.TaskView, error) { return nil, nil }
func (f *fake) StartNow(id string) (agents.TaskView, error)                { return agents.TaskView{}, nil }
func (f *fake) Merge(string) (agents.MergeResult, error) {
	return agents.MergeResult{Merged: true}, nil
}
func (f *fake) CreatePullRequest(string) (string, error)      { return "", nil }
func (f *fake) RemoveCheck(string) (agents.RemoveInfo, error) { return agents.RemoveInfo{}, nil }
func (f *fake) Remove(string, agents.RemoveOptions) (agents.RemoveResult, error) {
	return agents.RemoveResult{}, nil
}
func (f *fake) ExportCSV(usage.Query) (string, error) { return "", nil }
func (f *fake) ListPrompts(string) (agents.PromptLibrary, error) {
	return agents.PromptLibrary{Prompts: []prompts.Prompt{{Name: "review", Description: "Review the uncommitted changes"}}}, nil
}
func (f *fake) ExpandPrompt(_, name string, _ agents.PromptInput) (string, error) {
	return "Please " + name + " this.", nil
}
func (f *fake) CreatePrompt(string, bool, string) (string, error) { return "", nil }
func (f *fake) FindFiles([]string, string, int) (fuzzy.Result, error) {
	return fuzzy.Result{Matches: []fuzzy.Match{{Path: "main.go"}}}, nil
}
func (f *fake) AgentDefinitions() (agents.AgentDefinitions, error) {
	return agents.AgentDefinitions{}, nil
}
func (f *fake) CreateAgentDef(string, bool, string) (string, error) { return "", nil }
func (f *fake) Summary(q usage.Query) agents.UsageView {
	days := q.Days
	if days == 0 {
		days = 30
	}
	t := func(in, out int64, cost float64) usage.Totals {
		return usage.Totals{InputTokens: in, OutputTokens: out, CostUSD: cost, Turns: int(in / 30_000)}
	}
	sum := usage.Summary{RetentionDays: 90}
	for i := days - 1; i >= 0; i-- {
		d := time.Now().AddDate(0, 0, -i)
		k := int64((i*37)%11 + 1)
		sum.Days = append(sum.Days, usage.DayTotals{Day: d.Format("2006-01-02"), Totals: t(k*90_000, k*6_000, float64(k)*0.41)})
	}
	sum.Today = sum.Days[len(sum.Days)-1].Totals
	for _, d := range sum.Days[max(0, len(sum.Days)-7):] {
		sum.Week.InputTokens += d.Totals.InputTokens
		sum.Week.OutputTokens += d.Totals.OutputTokens
		sum.Week.CostUSD += d.Totals.CostUSD
		sum.Week.Turns += d.Totals.Turns
	}
	for _, d := range sum.Days {
		sum.Month.InputTokens += d.Totals.InputTokens
		sum.Month.OutputTokens += d.Totals.OutputTokens
		sum.Month.CostUSD += d.Totals.CostUSD
		sum.Month.Turns += d.Totals.Turns
	}
	sum.Projects = []usage.Group{{Key: root, Totals: t(3_100_000, 210_000, 52.3)}, {Key: "/home/demo/site", Totals: t(900_000, 60_000, 14.1)}}
	sum.Agents = []usage.Group{{Key: "claude", Totals: t(3_000_000, 200_000, 55.2)}, {Key: "codex", Totals: t(1_000_000, 70_000, 11.2)}}
	sum.Models = []usage.Group{{Key: "opus", Totals: t(2_600_000, 170_000, 49.9)}, {Key: "sonnet", Totals: t(400_000, 30_000, 5.3)}}
	sum.Tasks = []usage.Group{{Key: "t1", Totals: t(170_000, 12_000, 0.84)}}
	sum.Chats = []usage.Chat{{ID: "s1", Label: "Fix the expired-session check", Project: root, Agent: "claude", Model: "opus", LastDay: sum.Days[len(sum.Days)-1].Day, Totals: t(170_000, 12_000, 0.84)}}
	return agents.UsageView{Summary: sum, TaskTitles: map[string]string{"t1": "Fix the expired-session check"}}
}

func main() {
	panel := agents.PanelAgents
	if len(os.Args) > 1 {
		panel = map[string]string{"agents": agents.PanelAgents, "tasks": agents.PanelTasks, "usage": agents.PanelUsage}[os.Args[1]]
	}
	go func() {
		w := new(app.Window)
		w.Option(app.Title("Flint agents (demo)"), app.Size(unit.Dp(1280), unit.Dp(800)))
		h := &host{w: w}
		th := theme.Default(true)
		th.UIFont = []string{"Go"}
		s := shell.New(shell.Options{Host: h, Theme: th})
		f := &fake{s: s}
		s.SetWorkspace(shell.Workspace{Roots: []string{root}, Trusted: map[string]bool{root: true}})
		a := agents.Install(s, f)
		var ops op.Ops
		started := false
		for {
			switch e := w.Event().(type) {
			case app.DestroyEvent:
				os.Exit(0)
			case app.FrameEvent:
				for _, p := range h.take() {
					p()
				}
				gtx := app.NewContext(&ops, e)
				s.Layout(gtx)
				e.Frame(gtx.Ops)
				if !started {
					started = true
					a.Start()
					s.ShowPanel(panel)
					a.StartChat("claude", root, func(id string) {
						if id == "" {
							return
						}
						a.SetDraft(id, "Sessions that expire this second are still accepted. Fix it.")
						a.Send(id)
					})
				}
			}
		}
	}()
	app.Main()
}
