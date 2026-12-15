// Package agents is the agents area of Flint's native window
// (docs/design/native-ui.md, the "agents / chat" row): chats with coding
// agents in editor tabs of kind "chat", the Agents panel (every agent of the
// window, the ones that need you first), the Agent Tasks panel and the Usage
// panel.
//
// Behaviour is ported from the web UI: components/agent/AgentChat.tsx and
// ChatItems.tsx, store/agentChat.ts and lib/agentReducer.ts (chats);
// components/agents/AgentsPanel.tsx, store/agents.ts and lib/agentList.ts
// (Agents panel); components/tasks/TasksPanel.tsx, NewTaskForm.tsx,
// CompareView.tsx and TaskCI.tsx (its data and actions are the GitHub
// area's), store/agentTasks.ts and lib/agentTasks.ts (Agent Tasks);
// components/settings/AgentDefsSection.tsx and PromptsSection.tsx
// (sections of Settings ▸ Agents);
// components/usage/UsagePanel.tsx, components/agent/BudgetWarning.tsx,
// store/usage.ts and lib/usageView.ts (Usage); commands/appCommands.ts
// (policy toggles, New Chat with …), commands/taskCommands.ts and
// components/layout/TitleBar.tsx (the new chat button). What is not here
// yet is listed in the design doc's open points.
package agents

import (
	"slices"
	"strings"
	"sync"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/fuzzy"
	"flint/internal/git"
	"flint/internal/settings"
	"flint/internal/usage"
	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/github"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: the methods of AgentChatAPI, AgentAPI,
// TaskAPI, UsageAPI, GitAPI.Branches and SettingsAPI.Get the web UI calls
// for these screens, with their names where the types allow. Every call is
// made off the UI goroutine.
type Backend interface {
	// AgentChatAPI
	Agents() []string
	Start(agent, cwd string) (as.SessionInfo, error)
	Prompt(sessionID, text string, attachments []as.Attachment) error
	Cancel(sessionID string) error
	Respond(sessionID, requestID, optionID string) error
	Stop(sessionID string) error
	Policy() as.Policy
	SetPolicy(p as.Policy) error
	DraftChanged(sessionID string, open bool) error
	// RedactContext redacts what Ask is about to put in a draft.
	RedactContext(in RedactContext) (RedactContext, error)

	// AgentAPI.Info().Preferred: the default agent.
	PreferredAgent() string

	// TaskAPI
	ListAll(dirs []string) ([]TaskView, error)
	Changes(id string) (git.DiffStat, error)
	CreateGroup(req NewTaskGroup) ([]TaskView, error)
	StartDone(id string) error
	StartNow(id string) (TaskView, error)
	StartQueued()
	Merge(id string) (MergeResult, error)
	CreatePullRequest(id string) (string, error)
	RemoveCheck(id string) (RemoveInfo, error)
	Remove(id string, opts RemoveOptions) (RemoveResult, error)

	// UsageAPI
	Summary(q usage.Query) UsageView
	Budget(sessionID string) BudgetStatus
	Override(sessionID string) error
	ExportCSV(q usage.Query) (string, error)

	// GitAPI.Branches, for the New Agent Task form's base branch.
	Branches(dir string) ([]git.Branch, error)
	// SettingsAPI.Get().AgentTasks: the branch prefix and the limit of
	// tasks working at once, for the New Agent Task form.
	AgentTaskSettings() settings.AgentTasks
	// OpenURL opens a link (a pull request, a link in a chat).
	OpenURL(url string) error

	// PromptsAPI
	ListPrompts(root string) (PromptLibrary, error)
	ExpandPrompt(root, name string, in PromptInput) (string, error)
	CreatePrompt(root string, personal bool, name string) (string, error)

	// WorkspaceAPI.FindFiles, for the chat input's @ mentions.
	FindFiles(roots []string, query string, limit int) (fuzzy.Result, error)

	// AgentDefsAPI
	AgentDefinitions() (AgentDefinitions, error)
	CreateAgentDef(root string, personal bool, name string) (string, error)
}

// UsageView mirrors main's UsageView (UsageAPI.Summary).
type UsageView struct {
	Summary    usage.Summary
	TaskTitles map[string]string
}

// BudgetStatus mirrors main's BudgetStatus (UsageAPI.Budget).
type BudgetStatus struct {
	Alerts []usage.Alert
	Pause  bool
}

// The events this area takes from the bus (the host decodes them). An
// agent:event is published as the agentsession.Event it is.
type (
	// ChatOpened: a chat Go opened, by this window's Start, another agent's
	// start_agent or the task queue (chat:opened; main's ChatOpened).
	ChatOpened struct {
		Info       as.SessionInfo
		Parent     string
		TaskID     string
		Role       string
		Background bool
	}
	// TasksChanged: a task was added, removed or changed state
	// (tasks:changed).
	TasksChanged struct{}
	// UsageChanged: usage was recorded or a budget overridden
	// (usage:changed).
	UsageChanged struct{}
	// UsageAlert: a turn of a chat spent a budget (usage:alert; main's
	// UsageAlert).
	UsageAlert struct {
		SessionID string
		Alert     usage.Alert
		TaskTitle string
	}
	// TerminalAgent: an agent CLI in a terminal reported its state:
	// working, waiting, done or idle (term:agent; main's TermAgent). The
	// terminal's tab is the terminals area's ("term:<id>").
	TerminalAgent struct {
		ID, State string
	}
)

// Panel ids and the chat tab kind (the web UI's).
const (
	PanelAgents = "agents"
	PanelTasks  = "tasks"
	PanelUsage  = "usage"
	TabKind     = "chat"
)

// ChatTabID is the tab of a chat (store/agentChat.ts chatTabId).
func ChatTabID(id string) string { return "chat:" + id }

func chatOfTab(tab string) string {
	if id, ok := strings.CutPrefix(tab, "chat:"); ok {
		return id
	}
	return ""
}

// Area is the agents area.
type Area struct {
	s   *shell.Shell
	b   Backend
	kit *controls.Kit

	// UI goroutine only.
	agents    []string
	preferred string
	policy    *as.Policy
	starting  string
	chats     map[string]*session
	order     []string
	unseen    []string
	settled   []string // chats whose tab this area hid
	// remote is the agent's session id of a chat whose reconnection got
	// another one (local id → remote), local the reverse.
	remote, local map[string]string
	waking        int          // reconnections running
	held          []ChatOpened // chats opened meanwhile (Adopt)
	restored      []string     // settled chats restored, hidden once the session is
	syncWait      debounce
	termState     map[string]string // terminal id → the state its agent reported
	offAgents     func()
	defined       []DefinedAgent           // the defined agents of the last read
	defs          *AgentDefinitions        // the last read, for Settings ▸ Agents (nil before it)
	promptDir     string                   // the personal prompts' folder, for Settings ▸ Agents
	taskCI        map[string]github.TaskCI // the tasks' pull requests' CI, by task id (github.TaskCIChanged)
	compare       *compareState            // the comparison of a group open (CompareView), nil for none
	dialog        string                   // the open dialog (Dialog)
	closeDlg      func()
	peek          *peekState
	editors       map[string]*editor.Editor // the file editors open, by path

	tasks    taskStore
	usage    usageStore
	followed int // panels shown that follow the tasks

	agentsPanel *agentsPanel
	tasksPanel  *tasksPanel
	usagePanel  *usagePanel

	// Now is the clock (tests).
	Now func() time.Time
}

// Install registers the area: the chat tab kind, the Agents, Agent Tasks
// and Usage panels, the commands, the title bar's new chat button and the
// bus subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper), chats: map[string]*session{},
		termState: map[string]string{}, editors: map[string]*editor.Editor{}, remote: map[string]string{}, local: map[string]string{}, Now: time.Now}
	a.tasks.init()
	a.usage.init()
	if _, err := s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "agents", Menu: a.tabMenu}); err != nil {
		panic("agents: " + err.Error())
	}
	a.agentsPanel = &agentsPanel{a: a}
	a.tasksPanel = newTasksPanel(a)
	a.usagePanel = newUsagePanel(a)
	must(s.AddPanel(shell.SidePanel{ID: PanelAgents, Title: "Agents", Icon: "agents", Order: 12, Content: a.agentsPanel,
		Badge: func() int { return AttentionCount(a.Rows()) },
		Command: &shell.PanelCommand{ID: "view.agents", Title: "Show Agents", Category: "Agent",
			Keywords: "chats status waiting working running overview approval claude codex"}}))
	must(s.AddPanel(shell.SidePanel{ID: PanelTasks, Title: "Agent Tasks", Icon: "fork", Order: 14, Content: a.tasksPanel,
		Command: &shell.PanelCommand{ID: "view.agentTasks", Category: "Agent",
			Keywords: "worktree parallel agents branch claude codex"}}))
	must(s.AddPanel(shell.SidePanel{ID: PanelUsage, Title: "Usage", Icon: "sum", Order: 37, Content: a.usagePanel,
		Command: &shell.PanelCommand{ID: "view.agentUsage", Title: "Show Agent Usage", Category: "Agent",
			Keywords: "cost tokens budget spend dollars claude codex csv"}}))
	a.registerCommands()
	a.registerPromptCommands()
	a.addSettingsSections()
	a.installTaskCI()
	s.AddTitleItem(shell.BarItem{ID: "agents.newChat", Side: shell.Right, Order: 32, Draw: s.KindDraw("chat"), IconSize: 16,
		Hidden:   func() bool { return a.quickAgent() == "" },
		Disabled: func() bool { return a.starting != "" },
		Busy:     func() bool { return a.starting != "" },
		Tooltip:  func() string { return "New " + a.quickAgent() + " chat" },
		OnClick: func() {
			if ag := a.quickAgent(); ag != "" && a.starting == "" {
				a.StartChat(ag, s.ActiveRoot())
			}
		}})

	shell.Subscribe(s.Bus, a.agentEvent)
	shell.Subscribe(s.Bus, a.chatOpened)
	shell.Subscribe(s.Bus, func(QuestionsChanged) { a.scheduleSync() })
	a.publishSession()
	shell.Subscribe(s.Bus, func(TasksChanged) { a.tasks.relist(a) })
	shell.Subscribe(s.Bus, func(UsageChanged) { a.usageChanged() })
	shell.Subscribe(s.Bus, a.usageAlert)
	shell.Subscribe(s.Bus, a.terminalAgent)
	shell.Subscribe(s.Bus, a.noteInChat)
	shell.Subscribe(s.Bus, func(e files.Changed) { a.tasks.filesChanged(a, e.Paths) })
	a.subscribeRequests()
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		if len(e.Workspace.Roots) > 0 {
			// Go starts the queued tasks whose repository is open now
			// (store/agentTasks.ts subscribeTaskQueue).
			go a.b.StartQueued()
		}
		if a.followed > 0 {
			a.tasks.relist(a)
		}
	})
	return a
}

func must(_ func(), err error) {
	if err != nil {
		panic("agents: " + err.Error())
	}
}

// Start loads the agents that can start, the default agent and the approval
// policy (store/agentChat.ts load, store/agent.ts load), and lets Go start
// the queued tasks of the folders open (subscribeTaskQueue).
func (a *Area) Start() {
	if len(a.s.Workspace().Roots) > 0 {
		go a.b.StartQueued()
	}
	a.scheduleSync()
	type loaded struct {
		agents    []string
		preferred string
		policy    as.Policy
	}
	a.loadDefs(nil)
	shell.Go(a.s, func() (loaded, error) {
		return loaded{a.b.Agents(), a.b.PreferredAgent(), a.b.Policy()}, nil
	}, func(l loaded, _ error) {
		a.agents, a.preferred = l.agents, l.preferred
		p := l.policy
		a.policy = &p
		a.registerChatCommands()
	})
}

// quickAgent is the title bar button's agent: the default one when it can
// start, else the first (TitleBar.tsx QuickActions).
func (a *Area) quickAgent() string {
	if slices.Contains(a.agents, a.preferred) {
		return a.preferred
	}
	if len(a.agents) > 0 {
		return a.agents[0]
	}
	return ""
}

// Rows is the Agents panel's list now.
func (a *Area) Rows() []Row {
	active := a.s.ActiveTab()
	// What is shown is seen (store/agents.ts refresh).
	peeked := a.Peeked()
	a.unseen = slices.DeleteFunc(a.unseen, func(id string) bool {
		return id == chatOfTab(active) || id == active || id == peeked
	})
	in := ListInput{Tasks: a.tasks.list, Unseen: a.unseen, Settled: a.settled}
	for _, id := range a.order {
		if c := a.chats[id]; c != nil {
			in.Chats = append(in.Chats, ChatInput{ID: id, Agent: c.info.Agent, Cwd: c.info.Cwd, Chat: &c.chat, Dormant: c.dormant})
		}
	}
	in.Terminals = a.terminalInputs()
	return Rows(in)
}

// terminalInputs are the terminal tabs whose agent reported a state; the
// rest of what the list shows comes from the terminal's tab.
func (a *Area) terminalInputs() []TerminalAgentInput {
	var out []TerminalAgentInput
	for id, state := range a.termState {
		tab, ok := a.s.Tab("term:" + id)
		if !ok {
			delete(a.termState, id)
			continue
		}
		out = append(out, TerminalAgentInput{ID: id, Title: tab.Title, Cwd: tab.Path, State: state, Exited: tab.Dimmed})
	}
	slices.SortFunc(out, func(x, y TerminalAgentInput) int { return strings.Compare(x.ID, y.ID) })
	return out
}

// terminalAgent follows an agent CLI in a terminal (term:agent): a turn
// that ended while its tab was not the open one is unseen.
func (a *Area) terminalAgent(e TerminalAgent) {
	prev := a.termState[e.ID]
	a.termState[e.ID] = e.State
	if e.State == "done" && prev != "done" {
		key := TerminalAgentKey(e.ID)
		a.unseen = NextUnseen(a.unseen, []string{key}, a.s.ActiveTab(), a.liveKeys())
	}
	a.s.Invalidate()
}

func (a *Area) liveKeys() []string {
	keys := slices.Clone(a.order)
	for id := range a.termState {
		keys = append(keys, TerminalAgentKey(id))
	}
	return keys
}

// FocusRow shows an agent: its chat's or terminal's tab (a settled chat's
// tab is drawn again), or the Tasks panel for a queued task with no chat
// (store/agents.ts focusAgent).
func (a *Area) FocusRow(r Row) {
	switch {
	case r.SessionID != "":
		a.unsettle(r.SessionID)
		a.s.ActivateTab(ChatTabID(r.SessionID))
	case r.TerminalID != "":
		a.s.ActivateTab("term:" + r.TerminalID)
	default:
		a.s.ShowPanel(PanelTasks)
	}
}

// Settle hides a chat's tab until its agent needs the user; refused (with a
// toast) when it already does, or when it is the only tab drawn
// (store/agents.ts settleChat).
func (a *Area) Settle(id string) {
	for _, r := range a.Rows() {
		if r.SessionID == id && r.State.NeedsUser() {
			a.s.Toast("This agent already needs you", shell.ToastInfo)
			return
		}
	}
	if !a.s.HideTab(ChatTabID(id)) {
		a.s.Toast("There is no other tab to show instead", shell.ToastInfo)
		return
	}
	if !slices.Contains(a.settled, id) {
		a.settled = append(a.settled, id)
	}
}

// Unsettle draws a settled chat's tab again without switching to it.
func (a *Area) Unsettle(id string) {
	a.unsettle(id)
	a.s.ShowTab(ChatTabID(id))
}

func (a *Area) unsettle(id string) {
	a.settled = slices.DeleteFunc(a.settled, func(x string) bool { return x == id })
}

// revealSettled draws settled tabs whose agent needs the user again; they
// don't take focus (store/agents.ts revealSettled).
func (a *Area) revealSettled() {
	if len(a.settled) == 0 {
		return
	}
	for _, r := range a.Rows() {
		if r.SessionID != "" && r.State.NeedsUser() && slices.Contains(a.settled, r.SessionID) {
			a.Unsettle(r.SessionID)
		}
	}
}

func (a *Area) tabMenu(tabID string) []shell.MenuItem {
	id := chatOfTab(tabID)
	return []shell.MenuItem{{Label: "Hide Until Agent Needs Me", Run: func() { a.Settle(id) }}}
}

func (a *Area) registerCommands() {
	s := a.s
	toggle := func(flag, what string, get func(*as.Policy) *bool) shell.Command {
		return shell.Command{ID: "agent.policy." + flag, Title: "Toggle Auto-Approve: " + what, Category: "Agent",
			Keywords: "permissions policy settings ask", When: func() bool { return a.policy != nil },
			Run: func() {
				if a.policy == nil {
					return
				}
				p := *a.policy
				*get(&p) = !*get(&p)
				a.SetPolicy(p)
				verb := "now asks before it can"
				if *get(&p) {
					verb = "may now"
				}
				s.Toast("Agent "+verb+" "+strings.ToLower(what), shell.ToastInfo)
			}}
	}
	s.Commands.RegisterAll(
		toggle("autoApproveEdits", "Edit Files", func(p *as.Policy) *bool { return &p.AutoApproveEdits }),
		toggle("autoApproveReads", "Read and Search", func(p *as.Policy) *bool { return &p.AutoApproveReads }),
		toggle("autoApproveAll", "Do Everything (Commands Too)", func(p *as.Policy) *bool { return &p.AutoApproveAll }),
		shell.Command{ID: "agent.newTask", Title: "New Agent Task…", Category: "Agent",
			Keywords: "worktree branch parallel claude codex background",
			When:     func() bool { return s.ActiveRoot() != "" },
			Run:      a.OpenNewTask},
		shell.Command{ID: "agent.peekAttention", Title: "Peek at Agent Needing Attention", Category: "Agent",
			Keywords: "waiting approval permission failed finished chat overlay",
			Run: func() {
				if !a.PeekAttention() {
					s.Toast("No agent needs you", shell.ToastInfo)
				}
			}},
		shell.Command{ID: "agent.newDefinition", Title: "New Agent Definition…", Category: "Agent",
			Keywords: "agent definition role persona instructions subagent markdown create claude codex",
			Run:      a.OpenNewDefinition},
	)
}

// registerChatCommands registers one "New Chat with <agent>" per agent that
// can start (appCommands.ts registerAgentChatCommands).
func (a *Area) registerChatCommands() {
	if a.offAgents != nil {
		a.offAgents()
	}
	var cmds []shell.Command
	for _, ag := range a.agents {
		cmds = append(cmds, shell.Command{ID: "agent.newChat." + ag, Title: "New Chat with " + AgentLabel(ag, a.defined), Category: "Agent",
			Keywords: "conversation", When: func() bool { return a.starting == "" },
			Run: func() { a.StartChat(ag, a.s.ActiveRoot()) }})
	}
	a.offAgents = a.s.Commands.RegisterAll(cmds...)
}

// SetPolicy changes what the agent may do without asking.
func (a *Area) SetPolicy(p as.Policy) {
	a.policy = &p
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.SetPolicy(p) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// debounce runs f on the UI goroutine once no call came for d.
type debounce struct {
	mu sync.Mutex
	t  *time.Timer
}

func (d *debounce) run(s *shell.Shell, wait time.Duration, f func()) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.t != nil {
		d.t.Stop()
	}
	d.t = time.AfterFunc(wait, func() { s.Post(f) })
}
