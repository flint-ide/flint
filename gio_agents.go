//go:build gio && !headless

package main

import (
	"errors"

	as "flint/internal/agentsession"
	"flint/internal/fuzzy"
	"flint/internal/git"
	"flint/internal/settings"
	"flint/internal/usage"
	"flint/nativeui/agents"
	"flint/nativeui/shell"
	nativeworkflows "flint/nativeui/workflows"
)

// The agents area (nativeui/agents): agent chats in tabs, the Agents, Agent
// Tasks and Usage panels, on AgentChatAPI, AgentAPI, TaskAPI, UsageAPI,
// GitAPI.Branches and SettingsAPI.Get.

func init() {
	registerGioArea(gioArea{name: "agents", order: 12, install: func(env *gioAreaEnv) func() {
		chat, ok1 := gioService[*AgentChatAPI](env)
		agent, ok2 := gioService[*AgentAPI](env)
		tasks, ok3 := gioService[*TaskAPI](env)
		use, ok4 := gioService[*UsageAPI](env)
		gitAPI, ok5 := gioService[*GitAPI](env)
		set, ok6 := gioService[*SettingsAPI](env)
		if !ok1 || !ok2 || !ok3 || !ok4 || !ok5 || !ok6 {
			return nil
		}
		defs, _ := gioService[*AgentDefsAPI](env)
		prompts, _ := gioService[*PromptsAPI](env)
		ws, _ := gioService[*WorkspaceAPI](env)
		a := agents.Install(env.shell, gioAgents{chat, agent, tasks, use, gitAPI, set, env.host.app, defs, prompts, ws})
		// chat:questions has one decoder, the workflows area's type: the
		// chats follow it too (a restored chat shows its open question).
		shell.Subscribe(env.shell.Bus, func(nativeworkflows.QuestionsChanged) { env.shell.Bus.Publish(agents.QuestionsChanged{}) })
		return a.Start
	}})
	gioEvent(eventAgentEvent, func(e as.Event) any { return e })
	gioEvent(eventChatOpened, func(e ChatOpened) any {
		return agents.ChatOpened{Info: e.Info, Parent: e.Parent, TaskID: e.TaskID, Role: e.Role, Background: e.Background}
	})
	gioEventNoData(eventTasksChanged, agents.TasksChanged{})
	gioEventNoData(eventUsageChanged, agents.UsageChanged{})
	gioEvent(eventUsageAlert, func(e UsageAlert) any {
		return agents.UsageAlert{SessionID: e.SessionID, Alert: e.Alert, TaskTitle: e.TaskTitle}
	})
	gioEvent(eventTermAgent, func(e TermAgent) any { return agents.TerminalAgent{ID: e.ID, State: e.State} })
}

// gioAgents is agents.Backend on the bound APIs.
type gioAgents struct {
	chat  *AgentChatAPI
	agent *AgentAPI
	tasks *TaskAPI
	usage *UsageAPI
	git   *GitAPI
	set   *SettingsAPI
	app   *App
	// nil when the service is missing
	defs    *AgentDefsAPI
	prompts *PromptsAPI
	ws      *WorkspaceAPI
}

func (g gioAgents) Agents() []string                                { return g.chat.Agents() }
func (g gioAgents) Start(agent, cwd string) (as.SessionInfo, error) { return g.chat.Start(agent, cwd) }
func (g gioAgents) Resume(agent, cwd, id, engine string) (as.SessionInfo, error) {
	return g.chat.Resume(agent, cwd, id, engine)
}
func (g gioAgents) Live() []agents.LiveChat {
	var out []agents.LiveChat
	for _, l := range g.chat.Live() {
		out = append(out, agents.LiveChat{ID: l.ID, Busy: l.Busy})
	}
	return out
}
func (g gioAgents) Questions() []as.Question { return g.chat.Questions() }
func (g gioAgents) Prompt(id, text string, atts []as.Attachment) error {
	return g.chat.Prompt(id, text, atts)
}
func (g gioAgents) Cancel(id string) error { return g.chat.Cancel(id) }
func (g gioAgents) Respond(id, request, option string) error {
	return g.chat.Respond(id, request, option)
}
func (g gioAgents) Stop(id string) error        { return g.chat.Stop(id) }
func (g gioAgents) Policy() as.Policy           { return g.chat.Policy() }
func (g gioAgents) SetPolicy(p as.Policy) error { return g.chat.SetPolicy(p) }
func (g gioAgents) DraftChanged(id string, open bool) error {
	return g.chat.DraftChanged(id, open)
}
func (g gioAgents) RedactContext(in agents.RedactContext) (agents.RedactContext, error) {
	c := ChatContext{Prompt: in.Prompt, Attachments: make([]ChatContextSnippet, len(in.Attachments))}
	for i, at := range in.Attachments {
		c.Attachments[i] = ChatContextSnippet{Path: at.Path, Text: at.Text}
	}
	r := g.chat.RedactContext(c)
	out := agents.RedactContext{Prompt: r.Prompt, Attachments: make([]agents.RedactSnippet, len(r.Attachments))}
	for i, at := range r.Attachments {
		out.Attachments[i] = agents.RedactSnippet{Path: at.Path, Text: at.Text}
	}
	return out, nil
}
func (g gioAgents) PreferredAgent() string { return g.agent.Info().Preferred }

func (g gioAgents) ListAll(dirs []string) ([]agents.TaskView, error) {
	views, err := g.tasks.ListAll(dirs)
	if err != nil {
		return nil, err
	}
	out := make([]agents.TaskView, len(views))
	for i, v := range views {
		out[i] = taskView(v)
	}
	return out, nil
}

func taskView(v TaskView) agents.TaskView {
	return agents.TaskView{ID: v.ID, Title: v.Title, Prompt: v.Prompt, Agent: v.Agent, Branch: v.Branch, Base: v.Base,
		Worktree: v.Worktree, Checkout: v.Checkout, CreatedAt: v.CreatedAt, PullRequest: v.PullRequest, State: v.State,
		Error: v.Error, Stale: v.Stale, Ahead: v.Ahead, Merged: v.Merged, Group: v.Group, Joint: v.Joint, Lead: v.Lead,
		FlintStarts: v.FlintStarts, Session: v.Session, Engine: v.Engine, Blocked: v.Blocked, Tokens: v.Tokens, CostUSD: v.CostUSD}
}

func (g gioAgents) Changes(id string) (git.DiffStat, error) { return g.tasks.Changes(id) }

func (g gioAgents) CreateGroup(r agents.NewTaskGroup) ([]agents.TaskView, error) {
	views, err := g.tasks.CreateGroup(NewTaskGroup{Dir: r.Dir, Description: r.Description, Base: r.Base, Agents: r.Agents})
	out := make([]agents.TaskView, len(views))
	for i, v := range views {
		out[i] = taskView(v)
	}
	return out, err
}

func (g gioAgents) StartDone(id string) error { return g.tasks.StartDone(id) }
func (g gioAgents) StartNow(id string) (agents.TaskView, error) {
	v, err := g.tasks.StartNow(id)
	return taskView(v), err
}
func (g gioAgents) StartQueued() { g.tasks.StartQueued() }
func (g gioAgents) Merge(id string) (agents.MergeResult, error) {
	r, err := g.tasks.Merge(id)
	return agents.MergeResult{Merged: r.Merged, Conflicts: r.Conflicts, Into: r.Into}, err
}
func (g gioAgents) CreatePullRequest(id string) (string, error) { return g.tasks.CreatePullRequest(id) }
func (g gioAgents) RemoveCheck(id string) (agents.RemoveInfo, error) {
	r, err := g.tasks.RemoveCheck(id)
	return agents.RemoveInfo{Stale: r.Stale, Changes: r.Changes, Ignored: r.Ignored, Unmerged: r.Unmerged,
		JointTasks: r.JointTasks, StopsJointChat: r.StopsJointChat}, err
}
func (g gioAgents) Remove(id string, o agents.RemoveOptions) (agents.RemoveResult, error) {
	r, err := g.tasks.Remove(id, RemoveOptions{DiscardChanges: o.DiscardChanges, DeleteBranch: o.DeleteBranch})
	return agents.RemoveResult{BranchKept: r.BranchKept}, err
}

func (g gioAgents) Summary(q usage.Query) agents.UsageView {
	v := g.usage.Summary(q)
	return agents.UsageView{Summary: v.Summary, TaskTitles: v.TaskTitles}
}
func (g gioAgents) Budget(id string) agents.BudgetStatus {
	b := g.usage.Budget(id)
	return agents.BudgetStatus{Alerts: b.Alerts, Pause: b.Pause}
}
func (g gioAgents) Override(id string) error                  { return g.usage.Override(id) }
func (g gioAgents) ExportCSV(q usage.Query) (string, error)   { return g.usage.ExportCSV(q) }
func (g gioAgents) Branches(dir string) ([]git.Branch, error) { return g.git.Branches(dir) }
func (g gioAgents) AgentTaskSettings() settings.AgentTasks    { return g.set.Get().AgentTasks }
func (g gioAgents) OpenURL(url string) error                  { return g.app.openURL(url) }

func (g gioAgents) AgentDefinitions() (agents.AgentDefinitions, error) {
	if g.defs == nil {
		return agents.AgentDefinitions{}, nil
	}
	l := g.defs.List()
	out := agents.AgentDefinitions{Problems: l.Problems, PersonalDir: l.PersonalDir}
	for _, d := range l.Agents {
		out.Agents = append(out.Agents, agents.DefinedAgent{Name: d.Name, Description: d.Description, Engine: d.Engine,
			ResolvedEngine: d.ResolvedEngine, Model: d.Model, ResolvedModel: d.ResolvedModel, Profile: d.Profile,
			Source: string(d.Source), Path: d.Path})
	}
	for _, i := range l.Ignored {
		out.Ignored = append(out.Ignored, agents.IgnoredDefs{Dir: i.Dir, Count: i.Count})
	}
	return out, nil
}

func (g gioAgents) CreateAgentDef(root string, personal bool, name string) (string, error) {
	if g.defs == nil {
		return "", errors.New("agent definitions are not available")
	}
	return g.defs.Create(root, personal, name)
}

func (g gioAgents) ListPrompts(root string) (agents.PromptLibrary, error) {
	if g.prompts == nil {
		return agents.PromptLibrary{}, errors.New("the prompt library is not available")
	}
	l, err := g.prompts.List(root)
	return agents.PromptLibrary{Prompts: l.Prompts, Problems: l.Problems, PersonalDir: l.PersonalDir}, err
}

func (g gioAgents) ExpandPrompt(root, name string, in agents.PromptInput) (string, error) {
	if g.prompts == nil {
		return "", errors.New("the prompt library is not available")
	}
	return g.prompts.Expand(root, name, PromptInput{Selection: in.Selection, File: in.File, Problems: in.Problems, Args: in.Args})
}

func (g gioAgents) CreatePrompt(root string, personal bool, name string) (string, error) {
	if g.prompts == nil {
		return "", errors.New("the prompt library is not available")
	}
	return g.prompts.Create(root, personal, name)
}

func (g gioAgents) FindFiles(roots []string, query string, limit int) (fuzzy.Result, error) {
	if g.ws == nil {
		return fuzzy.Result{}, nil
	}
	return g.ws.FindFiles(roots, query, limit)
}

var (
	_ agents.Backend       = gioAgents{}
	_ agents.ResumeBackend = gioAgents{}
)

// TaskAPI's comparison of a group (agents.CompareBackend).

func (g gioAgents) Compare(group string) (agents.TaskComparison, error) {
	c, err := g.tasks.Compare(group)
	out := agents.TaskComparison{Group: c.Group, Files: c.Files, Truncated: c.Truncated}
	for _, t := range c.Tasks {
		out.Tasks = append(out.Tasks, agents.ComparedTask{Task: taskView(t.Task), MergeBase: t.MergeBase, Count: t.Count,
			Added: t.Added, Deleted: t.Deleted, Error: t.Error})
	}
	return out, err
}

func taskFileDiff(d TaskFileDiff) agents.TaskFileDiff {
	return agents.TaskFileDiff{TaskID: d.TaskID, OrigPath: d.OrigPath, Changed: d.Changed, Note: d.Note, Lines: d.Lines,
		Added: d.Added, Deleted: d.Deleted, Truncated: d.Truncated}
}

func (g gioAgents) CompareFile(group, path string) (agents.FileComparison, error) {
	f, err := g.tasks.CompareFile(group, path)
	out := agents.FileComparison{Path: f.Path}
	for _, d := range f.Tasks {
		out.Tasks = append(out.Tasks, taskFileDiff(d))
	}
	return out, err
}

func (g gioAgents) DiffBetween(idA, idB, path string) (agents.TaskFileDiff, error) {
	d, err := g.tasks.DiffBetween(idA, idB, path)
	return taskFileDiff(d), err
}

var _ agents.CompareBackend = gioAgents{}
