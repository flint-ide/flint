// Package workflows is the Workflows area of the native window
// (frontend/src/features/workflows): the Workflows panel with the runs, the
// workflows of the active folder and the schedules; the run tab that steers
// one run; the diagram tab of a workflow; Run Workflow…, New Workflow…,
// Send back… and Coordinate with Agent…; the status bar item of the runs that wait for you.
package workflows

import (
	"path/filepath"
	"strings"
	"time"

	fw "flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/files"
	"flint/nativeui/run"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/workflows/cards"
)

// Backend is what the area needs: the workflows feature's API and a few
// calls of other services.
type Backend interface {
	Runs() []fw.RunView
	List(dir string) (fw.Listing, error)
	Schedules() []fw.ScheduleView
	Start(req fw.StartRequest) (fw.RunView, error)
	NewWorkflow(dir, name string) (string, error)
	Approve(id string) error
	SendBack(id, step, note string) error
	Retry(id string) error
	Recheck(id string) error
	Skip(id string) error
	Pause(id string) error
	Resume(id string) error
	Stop(id string) error
	Remove(id string) error
	CreatePullRequests(id string) ([]fw.PullRequestResult, error)
	RunCost(id string) (fw.RunCost, error)
	StepModels(dir, workflow, agent string) ([]fw.StepModelView, error)
	RunChanges(id string) ([]fw.RepoChange, error)
	Artifact(id, step, path string) (fw.ArtifactContent, error)
	StepOutput(id, step string, n int) (fw.OutputContent, error)
	AcceptSchedule(name string) error

	// Agents are the installed agents and the one Run Workflow… starts
	// with (the default agent, else the preferred one, else the first).
	Agents() (list []string, fallback string)
	// Respond answers a permission question of a chat
	// (AgentChatAPI.Respond).
	Respond(chat, request, option string) error
	// TrustFolder is WorkspaceAPI.TrustFolder.
	TrustFolder(dir string) error
	// TaskWorktree is the worktree of an agent task.
	TaskWorktree(task string) (string, error)
	// OpenURL opens a pull request in the browser.
	OpenURL(url string) error
	// AgentChoices are the agents Coordinate with Agent… and a schedule
	// offer (AgentPicker.tsx).
	AgentChoices() agents.AgentChoices
	// CoordinatePrompt is the feature's CoordinatePrompt.
	CoordinatePrompt(dir, goal string) (fw.CoordinatePrompt, error)
}

// The events this area takes from the bus (the host decodes them).
type (
	// Changed is workflows:changed: a run changed ("" for the list).
	Changed struct{ RunID string }
	// QuestionsChanged is chat:questions: a step's chat asked or got an
	// answer.
	QuestionsChanged struct{}
)

// PanelID is the web UI's panel id.
const PanelID = "workflows"

// refreshDelay gathers events into one read (store.ts scheduleRuns).
var refreshDelay = 100 * time.Millisecond

// costEvery is the shortest time between two reads of a run's cost.
var costEvery = 2 * time.Second

type listed struct {
	listing *fw.Listing
	err     string
}

// Area is the Workflows area; its fields are used on the UI goroutine only.
type Area struct {
	s *shell.Shell
	b Backend
	u *cards.UI

	runs      []fw.RunView
	loaded    bool
	err       string
	runsSeq   int
	lists     map[string]*listed
	listSeq   map[string]int
	schedules []fw.ScheduleView
	// The agents of Settings ▸ Workflows' fallback picker.
	settingsAgents  []string
	settingsDefault string
	costs           map[string]*fw.RunCost
	busy            map[string]bool

	timer    *time.Timer
	timerGen int

	panel    *panel
	runTabs  map[string]*runTab
	diagrams map[string]*diagram
	dlg      *dialog
}

// Install registers the panel (order 16), the two tab kinds, the commands,
// the status item and the subscriptions, and reads the runs.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, u: cards.New(s), lists: map[string]*listed{}, listSeq: map[string]int{},
		costs: map[string]*fw.RunCost{}, busy: map[string]bool{}, runTabs: map[string]*runTab{}, diagrams: map[string]*diagram{}}
	a.panel = newPanel(a)
	a.addSettingsPage()
	if _, err := s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Workflows", Icon: "workflow", Order: 16, Content: a.panel,
		Badge:   func() int { return NeedsYouCount(a.runs) },
		Command: &shell.PanelCommand{ID: "workflows.show", Title: "Show Workflows", Category: "Workflows", Keywords: keywords}}); err != nil {
		panic("workflows: " + err.Error())
	}
	for _, k := range []string{cards.RunView, WorkflowView} {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: k, Icon: "workflow"}); err != nil {
			panic("workflows: " + err.Error())
		}
	}
	cmd := func(id, title, more string, run func()) shell.Command {
		return shell.Command{ID: id, Title: title, Category: "Workflows", Keywords: keywords + " " + more, Run: run}
	}
	s.Commands.RegisterAll(
		cmd("workflows.run", "Run Workflow…", "start new task", func() { a.OpenRunDialog("", "") }),
		cmd("workflows.new", "New Workflow…", "create write file markdown", a.OpenNewDialog),
		cmd("workflows.diagram", "Show Workflow Diagram…", "diagram graph visual flow canvas", func() { a.ShowDiagram("", "") }),
		cmd("workflows.coordinate", "Coordinate with Agent…", "coordinator orchestrate manage runs agents main bot goal", a.OpenCoordinateDialog),
	)
	s.AddStatusItem(shell.BarItem{ID: "workflows", Side: shell.Left, Order: 50, Icon: "workflow",
		Text: func() string {
			if n := NeedsYouCount(a.runs); n > 0 {
				return NeedsYouText(n)
			}
			return ""
		},
		Color: func() string { return "--accent" },
		Tooltip: func() string {
			if only := a.onlyWaiting(); only != nil {
				return RunTabTitle(*only) + ": open the run"
			}
			return "Open the Workflows panel: these runs wait for you"
		},
		OnClick: func() {
			if only := a.onlyWaiting(); only != nil {
				a.OpenRun(only.ID)
				return
			}
			s.ShowPanel(PanelID)
		}})

	// The runs are followed for the whole session (the badge and the status
	// item need them while no view is open).
	shell.Subscribe(s.Bus, func(Changed) { a.schedule() })
	shell.Subscribe(s.Bus, func(QuestionsChanged) { a.schedule() })
	shell.Subscribe(s.Bus, func(e files.Changed) {
		if AffectsWorkflows(e.Paths) {
			a.reloadLists()
		}
	})
	shell.Subscribe(s.Bus, func(shell.WorkspaceChanged) { a.reloadLists() })
	// A saved schedule changes its next start.
	shell.Subscribe(s.Bus, func(settings.Changed) { a.LoadSchedules() })
	shell.Subscribe(s.Bus, func(agents.UsageChanged) { a.costsChanged() })
	shell.Subscribe(s.Bus, func(r cards.OpenRunRequest) { a.OpenRun(r.ID) })
	s.Bus.Publish(files.TreeMenu{Order: 10, Items: func(ts []files.TreeTarget) []shell.MenuItem {
		if len(ts) != 1 || !IsWorkflowFile(ts[0].Path) {
			return nil
		}
		p := ts[0].Path
		return []shell.MenuItem{{Label: "Show Workflow Diagram", Run: func() { a.ShowDiagram(WorkflowFileRoot(p), p) }}}
	}})
	return a
}

const keywords = "pipeline sop steps automation review gate approve run loop agents workflow process checklist plan implement test"

// Start reads the runs and the schedules (after the window is up).
func (a *Area) Start() {
	a.LoadRuns()
	a.LoadSchedules()
}

func (a *Area) toastErr(err error) { a.s.Toast(err.Error(), shell.ToastError) }

// Runs are the runs as last read; Loaded says whether they were read.
func (a *Area) Runs() []fw.RunView { return a.runs }
func (a *Area) Loaded() bool       { return a.loaded }

// Run is a run by id (nil when not listed).
func (a *Area) Run(id string) *fw.RunView {
	for i := range a.runs {
		if a.runs[i].ID == id {
			return &a.runs[i]
		}
	}
	return nil
}

func (a *Area) onlyWaiting() *fw.RunView {
	var only *fw.RunView
	for i := range a.runs {
		if NeedsYou(a.runs[i]) {
			if only != nil {
				return nil
			}
			only = &a.runs[i]
		}
	}
	return only
}

// ---- reading

// LoadRuns reads the runs; the previous ones stay when the read fails.
func (a *Area) LoadRuns(after ...func()) {
	a.runsSeq++
	seq := a.runsSeq
	shell.Go(a.s, func() ([]fw.RunView, error) { return a.b.Runs(), nil }, func(rs []fw.RunView, _ error) {
		if seq != a.runsSeq {
			return
		}
		a.runs, a.loaded, a.err = rs, true, ""
		for id, t := range a.runTabs {
			if r := a.Run(id); r != nil && t.title != RunTabTitle(*r) {
				t.title = RunTabTitle(*r)
				a.s.SetTabTitle(RunTabID(id), t.title)
			}
		}
		a.costsChanged()
		for _, f := range after {
			f()
		}
	})
}

// LoadSchedules reads the schedules.
func (a *Area) LoadSchedules() {
	shell.Go(a.s, func() ([]fw.ScheduleView, error) { return a.b.Schedules(), nil }, func(s []fw.ScheduleView, _ error) {
		a.schedules = s
	})
}

// Listed is the folder's listing as last read (nil: not read yet).
func (a *Area) Listed(dir string) (*fw.Listing, string) {
	if l := a.lists[dir]; l != nil {
		return l.listing, l.err
	}
	return nil, ""
}

// LoadList reads the workflows offered for a folder.
func (a *Area) LoadList(dir string, after ...func()) {
	if dir == "" {
		return
	}
	a.listSeq[dir]++
	seq := a.listSeq[dir]
	shell.Go(a.s, func() (fw.Listing, error) { return a.b.List(dir) }, func(l fw.Listing, err error) {
		if seq != a.listSeq[dir] {
			return
		}
		next := &listed{listing: &l}
		if err != nil {
			next = &listed{err: err.Error()}
			if old := a.lists[dir]; old != nil {
				next.listing = old.listing
			}
		}
		a.lists[dir] = next
		for _, f := range after {
			f()
		}
	})
}

func (a *Area) reloadLists() {
	for dir := range a.lists {
		a.LoadList(dir)
	}
}

func (a *Area) schedule() {
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timerGen++
	gen := a.timerGen
	a.timer = time.AfterFunc(refreshDelay, func() {
		a.s.Post(func() {
			if gen == a.timerGen {
				a.timer = nil
				a.LoadRuns()
				a.LoadSchedules()
			}
		})
	})
}

// costsChanged reads the cost of the runs whose tab is shown, at most every
// costEvery (followRunCost).
func (a *Area) costsChanged() {
	for _, t := range a.runTabs {
		if t.shown {
			t.askCost()
		}
	}
}

// LoadCost reads what a run cost; the previous figures stay on failure.
func (a *Area) LoadCost(id string) {
	shell.Go(a.s, func() (fw.RunCost, error) { return a.b.RunCost(id) }, func(c fw.RunCost, err error) {
		if err == nil {
			a.costs[id] = &c
		}
	})
}

// ---- actions on a run

// Busy says an action of the run is under way.
func (a *Area) Busy(id string) bool { return a.busy[id] }

func (a *Area) withBusy(id string, work func() error, done func(error)) {
	if a.busy[id] {
		return
	}
	a.busy[id] = true
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, work() }, func(_ struct{}, err error) {
		a.busy[id] = false
		a.LoadRuns()
		done(err)
	})
}

func (a *Area) call(name, id string) error {
	switch name {
	case "approve":
		return a.b.Approve(id)
	case "recheck":
		return a.b.Recheck(id)
	case "retry":
		return a.b.Retry(id)
	case "skip":
		return a.b.Skip(id)
	case "pause":
		return a.b.Pause(id)
	case "resume":
		return a.b.Resume(id)
	case "stop":
		return a.b.Stop(id)
	case "remove":
		return a.b.Remove(id)
	}
	return nil
}

// Perform does what a run's button says: asks first when the action ends
// or overrides something; Send back… opens its dialog; Remove closes the
// run's tab.
func (a *Area) Perform(id, name string) {
	if name == "sendBack" {
		a.OpenSendBack(id)
		return
	}
	acts := OrderedActions([]string{name})
	if len(acts) == 0 {
		return
	}
	info := acts[0]
	do := func() {
		if name == "pullRequests" {
			a.withBusy(id, func() error {
				rs, err := a.b.CreatePullRequests(id)
				if err == nil {
					bad := false
					for _, p := range rs {
						bad = bad || (p.Error != "" && !p.Skipped)
					}
					tone := shell.ToastInfo
					if bad {
						tone = shell.ToastError
					}
					a.s.Toast(PullRequestsSummary(rs), tone)
					a.s.Bus.Publish(agents.TasksChanged{})
				}
				return err
			}, a.toastIfErr)
			return
		}
		a.withBusy(id, func() error { return a.call(name, id) }, func(err error) {
			if err != nil {
				a.toastErr(err)
				return
			}
			if name == "remove" {
				a.s.CloseTab(RunTabID(id))
			}
		})
	}
	if info.Confirm != "" {
		a.s.Confirm(info.Confirm, info.ConfirmLabel, func(ok bool) {
			if ok {
				do()
			}
		})
		return
	}
	do()
}

func (a *Area) toastIfErr(err error) {
	if err != nil {
		a.toastErr(err)
	}
}

// SendBack sends the steps from step back with a note; done gets the
// error to show ("" on success).
func (a *Area) SendBack(id, step, note string, done func(string)) {
	a.withBusy(id, func() error { return a.b.SendBack(id, step, strings.TrimSpace(note)) }, func(err error) {
		if err != nil {
			done(err.Error())
			return
		}
		done("")
	})
}

// Answer answers the permission question a step's chat waits on.
func (a *Area) Answer(q fw.QuestionView, option string, done func()) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Respond(q.Chat, q.Request, option) }, func(_ struct{}, err error) {
		a.toastIfErr(err)
		a.schedule()
		done()
	})
}

// AcceptSchedule accepts the current workflow of a schedule.
func (a *Area) AcceptSchedule(name string, done func(string)) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.AcceptSchedule(name) }, func(_ struct{}, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		a.LoadSchedules()
		done("")
	})
}

// StartRun starts a run and opens its tab; done gets the error to show.
func (a *Area) StartRun(req fw.StartRequest, done func(string)) {
	req.Description = strings.TrimSpace(req.Description)
	if req.Repos == nil {
		req.Repos = []string{}
	}
	shell.Go(a.s, func() (fw.RunView, error) { return a.b.Start(req) }, func(r fw.RunView, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		done("")
		a.s.Bus.Publish(agents.TasksChanged{})
		a.LoadRuns(func() { a.OpenRun(r.ID) })
	})
}

// CreateWorkflow writes a starter workflow and opens it.
func (a *Area) CreateWorkflow(dir, name string, done func(string)) {
	shell.Go(a.s, func() (string, error) { return a.b.NewWorkflow(dir, name) }, func(path string, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		a.s.Bus.Publish(files.OpenFileRequest{Path: path})
		a.LoadList(dir)
		done("")
	})
}

// TrustFolder trusts the folder (asked first), so its workflows are
// offered; after, if given, runs once it is trusted.
func (a *Area) TrustFolder(dir string, after ...func()) {
	a.s.Confirm("Trust the folder "+dir+"?\n\nIts workflows can then be run, and the steps run in a worktree of it. Trust is for the whole folder from now on: its hooks, settings and language servers run too. Trust it only if you trust its authors.", "Trust Folder", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.TrustFolder(dir) }, func(_ struct{}, err error) {
			a.toastIfErr(err)
			a.LoadList(dir)
			if err == nil {
				for _, f := range after {
					f()
				}
			}
		})
	})
}

// ---- opening things

// OpenRun opens the run's tab (the one place a run is steered from).
func (a *Area) OpenRun(id string) {
	tid := RunTabID(id)
	if t, ok := a.s.Tab(tid); ok {
		a.s.OpenTab(*t)
		return
	}
	title := "Workflow run"
	if r := a.Run(id); r != nil {
		title = RunTabTitle(*r)
	}
	t := newRunTab(a, id)
	t.title = title
	a.runTabs[id] = t
	a.s.OpenTab(shell.Tab{ID: tid, Kind: cards.RunView, Title: title, Content: t})
}

// OpenWorkflowView opens the diagram tab of a workflow of a folder.
func (a *Area) OpenWorkflowView(dir, name string) {
	tid := WorkflowTabID(dir, name)
	if t, ok := a.s.Tab(tid); ok {
		a.s.OpenTab(*t)
		return
	}
	d := newDiagram(a, dir, name)
	a.diagrams[tid] = d
	a.s.OpenTab(shell.Tab{ID: tid, Kind: WorkflowView, Title: WorkflowViewTitle(name), Tip: dir, Content: d})
	a.LoadList(dir)
}

// ShowDiagram is Show Workflow Diagram…: the workflow of the file, else of
// the active file when it is a workflow file, else the folder's first.
func (a *Area) ShowDiagram(folder, file string) {
	dir := folder
	if dir == "" {
		dir = a.s.ActiveRoot()
	}
	if dir == "" {
		a.s.Toast("Open a folder first: its workflows are shown there", shell.ToastError)
		return
	}
	if file == "" {
		if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Path != "" && AffectsWorkflows([]string{t.Path}) {
			file = t.Path
		}
	}
	a.LoadList(dir, func() {
		l, _ := a.Listed(dir)
		if l == nil || len(l.Workflows) == 0 {
			a.s.Toast("This folder offers no workflow to show", shell.ToastInfo)
			return
		}
		w := l.Workflows[0]
		for _, x := range l.Workflows {
			if file != "" && filepath.Clean(x.Path) == filepath.Clean(file) {
				w = x
			}
		}
		a.OpenWorkflowView(dir, w.Name)
	})
}

// TaskGone is the toast of Open task when the run's task is not listed
// (store.ts TASK_GONE).
const TaskGone = "The run's agent task is not listed: its repository may not be open in this window"

// OpenTask: Open task, the run's agent task, its folder and chat, as in
// the Agent Tasks panel (store.ts openTask): the agents area opens it.
func (a *Area) OpenTask(task string) {
	if !a.s.Bus.Publish(agentreq.OpenTaskRequest{ID: task, Missing: TaskGone}) {
		a.s.ShowPanel(agents.PanelTasks)
	}
}

// ShowTaskChanges: Show changes, the Agent Tasks panel (store.ts
// showTaskChanges; the task's files are not opened there yet).
func (a *Area) ShowTaskChanges(task string) { a.s.ShowPanel(agents.PanelTasks) }

// OpenStepChat shows the chat of a step when its tab is open.
func (a *Area) OpenStepChat(chat string) {
	if t, ok := a.s.Tab(agents.ChatTabID(chat)); ok {
		a.s.OpenTab(*t)
		return
	}
	a.s.Toast("This chat is closed. Open task shows the task and its latest chat.", shell.ToastInfo)
}

// OpenRunChat is Open chat of step i.
func (a *Area) OpenRunChat(r fw.RunView, i int) {
	switch target, _, hint := ChatButton(r, i); target {
	case "task":
		a.OpenTask(r.Task)
	case "step":
		a.OpenStepChat(r.Steps[i].Chat)
	default:
		a.s.Toast(hint, shell.ToastInfo)
	}
}

// OpenStepRun shows the run tab of a script step.
func (a *Area) OpenStepRun(s fw.StepView) {
	if s.RunTab == "" {
		a.s.Toast("This step has not run yet", shell.ToastInfo)
		return
	}
	if t, ok := a.s.Tab(run.RunTabID(s.RunTab)); ok {
		a.s.OpenTab(*t)
		return
	}
	a.s.Toast("This run tab is closed. Run the script step again to see it.", shell.ToastInfo)
}

// OpenInWorktree opens the file as it is now in the run's worktree.
func (a *Area) OpenInWorktree(task, path string) {
	shell.Go(a.s, func() (string, error) { return a.b.TaskWorktree(task) }, func(wt string, err error) {
		if err != nil || wt == "" {
			a.s.Toast("The run's agent task is not listed: its repository may not be open in this window", shell.ToastError)
			return
		}
		a.s.Bus.Publish(files.OpenFileRequest{Path: strings.TrimRight(wt, "/") + "/" + path})
	})
}

// OpenURL opens a pull request in the browser.
func (a *Area) OpenURL(url string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenURL(url) }, func(_ struct{}, err error) { a.toastIfErr(err) })
}

// OpenSettings is Edit schedules…: Settings ▸ Workflows.
func (a *Area) OpenSettings() { a.s.Bus.Publish(settings.OpenRequest{Page: "workflows"}) }
