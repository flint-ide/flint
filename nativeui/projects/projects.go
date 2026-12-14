// Package projects is the Projects area of Flint's native window
// (docs/design/native-ui.md): the optional Projects feature module, ported
// from frontend/src/features/projects (index.ts, store.ts, projects.ts,
// issues.ts, ProjectsPanel.tsx, ItemParts.tsx, BoardView.tsx, Dialogs.tsx,
// IssuesDialog.tsx). A project is a folder of work items for one or more
// repositories; the Projects panel shows the selected one by status, a
// board tab shows one per column, and Delegate turns an item into agent
// tasks.
//
// "Ask the agent" and Open on an item's agent task are requests to the
// agents area (nativeui/agents/agentreq).
//
// Not here (Open points): Settings ▸ Projects (no pages for feature modules yet),
// dragging cards between columns (the Status menu moves them), and keeping
// the selected project and the board tabs across restarts.
package projects

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
	"time"

	as "flint/internal/agentsession"
	fp "flint/internal/features/projects"
	"flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/app"
	"flint/nativeui/files"
	"flint/nativeui/git"
	"flint/nativeui/shell"
	"flint/nativeui/workflows/cards"
)

// Backend is what the area calls: the projects feature's API (same names
// and signatures), and a few calls of other bound APIs.
type Backend interface {
	Projects() []fp.ProjectInfo
	Open(folder string) (fp.ProjectInfo, error)
	Create(folder, name string) (fp.ProjectInfo, error)
	Close(folder string) error
	Load(folder string) (fp.Project, error)
	Locate(folder, repo, dir string) (fp.RepositoryView, error)
	NewItemWith(folder string, req fp.NewItemRequest) (fp.ItemView, error)
	SetStatus(folder, id, status string) (fp.ItemView, error)
	Clone(folder, repo, parent string) (fp.RepositoryView, error)
	CancelClone(folder string) error
	AddContext(folder string) (fp.ContextView, error)
	Delegate(folder, id, root string) (fp.DelegateResult, error)
	StartWhenReady(folder, id, root string) (fp.ItemView, error)
	CancelStart(folder, id string) error
	IssueSources(folder string) (fp.IssueSources, error)
	PreviewIssues(folder string, q fp.IssueQuery) (fp.IssuePreview, error)
	ImportIssues(folder, repo string, numbers []int) (fp.ImportResult, error)
	RefreshIssues(folder string) (fp.RefreshResult, error)
	TakeIssueTitle(folder, id string) (fp.ItemView, error)
	ReportToIssue(folder, id string) (fp.ReportResult, error)
	OpenIssue(folder, id string) error
	RenameOldConfig(folder string) (fp.ProjectInfo, error)

	// WorkspaceAPI.PickFolder and TrustFolder.
	PickFolder() (string, error)
	TrustFolder(path string) error
	// Workflows: the workflows feature's List (on false: the feature is
	// off, New Item has no Workflow select).
	Workflows(dir string) (list workflows.Listing, on bool, err error)
	// OpenURL opens a pull request in the browser.
	OpenURL(url string) error
	// AgentChoices are the agents Plan with Agent… offers.
	AgentChoices() agents.AgentChoices
	// PlanPrompt is the feature's PlanPrompt.
	PlanPrompt(folder, goal string) (fp.PlanPrompt, error)
}

// The events this area takes from the bus (the host decodes them).
type (
	// Changed is projects:changed: a project folder after Go's own writes,
	// "" when the list of projects changed.
	Changed struct{ Folder string }
	// CloneProgress is projects:clone-progress.
	CloneProgress fp.CloneEvent
	// CloneDone is projects:clone-done.
	CloneDone fp.CloneEvent
	// AutoStarted is projects:auto-start.
	AutoStarted fp.AutoStart
	// Review is projects:review.
	Review fp.ItemEvent
)

// PanelID is the web UI's panel id.
const PanelID = "projects"

// The delay that gathers events into one read (store.ts schedule).
var refreshDelay = 100 * time.Millisecond

// loaded is a project as last read.
type loaded struct {
	project *fp.Project
	err     string
}

// dialog is the open dialog of the panel or a board.
type dialog struct {
	kind, folder, host string
	close              func()
}

// Area is the Projects area; its fields are used on the UI goroutine only.
type Area struct {
	s *shell.Shell
	b Backend
	u *cards.UI

	infos     []fp.ProjectInfo
	listed    bool
	selected  string
	data      map[string]loaded
	busy      map[string]bool
	collapsed map[string]bool
	clones    map[string]*CloneState
	loadSeq   map[string]int

	panelShown bool
	boards     map[string]*board

	wantList, wantAll bool
	wantFolders       map[string]bool
	timer             *time.Timer
	timerGen          int

	panel *panel
	dlg   *dialog
}

// Install registers the panel (order 18), the board tab kind, the commands
// and the subscriptions.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, u: cards.New(s), data: map[string]loaded{}, busy: map[string]bool{},
		collapsed: map[string]bool{"done": true}, clones: map[string]*CloneState{}, loadSeq: map[string]int{},
		boards: map[string]*board{}, wantFolders: map[string]bool{}}
	a.panel = newPanel(a)
	a.addSettingsPage()
	if _, err := s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Projects", Icon: "board", Order: 18, Content: a.panel,
		Command: &shell.PanelCommand{Keywords: "backlog items board plan work todo delegate agents tasks"}}); err != nil {
		panic("projects: " + err.Error())
	}
	if _, err := s.RegisterTabKind(shell.TabKind{ID: BoardKind, Icon: "board"}); err != nil {
		panic("projects: " + err.Error())
	}
	cmd := func(id, title, keywords string, run func()) shell.Command {
		return shell.Command{ID: id, Title: title, Category: "Projects", Keywords: keywords, Run: run}
	}
	s.Commands.RegisterAll(
		cmd("projects.open", "Open Project…", "backlog items plan", a.OpenProject),
		cmd("projects.new", "New Project…", "create backlog items plan", a.NewProject),
		cmd("projects.newItem", "New Project Item…", "add work item task title", a.listedFirst(func() { a.OpenNewItem(a.selected, "panel") })),
		cmd("projects.plan", "Plan with Agent…", "goal split items agent planner ai", a.listedFirst(func() { a.OpenPlan(a.selected, "panel") })),
		cmd("projects.board", "Show Project Board", "kanban columns status drag", a.ShowBoard),
		cmd("projects.importIssues", "Import Issues…", "github issues tracker import items", a.listedFirst(func() { a.OpenImportIssues(a.selected, "panel") })),
		cmd("projects.refreshIssues", "Refresh from Issues", "github issues tracker sync update", a.listedFirst(func() { a.RefreshIssues(a.selected) })),
	)

	// Following: while the panel is shown or a board is open.
	shell.Subscribe(s.Bus, func(e Changed) {
		if e.Folder != "" {
			a.schedule(false, false, e.Folder)
		} else {
			a.schedule(true, true, "")
		}
	})
	shell.Subscribe(s.Bus, func(agents.TasksChanged) { a.schedule(false, true, "") })
	shell.Subscribe(s.Bus, func(git.Changed) { a.schedule(false, true, "") })
	shell.Subscribe(s.Bus, func(shell.WorkspaceChanged) { a.schedule(true, true, "") })
	shell.Subscribe(s.Bus, func(e files.Changed) {
		for _, f := range a.targets() {
			if TouchesProject(f, e.Paths) {
				a.schedule(false, false, f)
			}
		}
	})
	shell.Subscribe(s.Bus, func(e CloneProgress) {
		a.setClone(e.Project, ApplyCloneEvent(a.clones[e.Project], fp.CloneEvent(e)))
	})
	// What projects do by themselves is told for the whole session
	// (subscribeAutoStart).
	shell.Subscribe(s.Bus, func(e CloneDone) {
		a.setClone(e.Project, nil)
		a.schedule(false, false, e.Project)
		if t, body, ok := CloneNotice(fp.CloneEvent(e)); ok {
			s.Bus.Publish(app.WorkDone{Title: t, Body: body})
		}
	})
	shell.Subscribe(s.Bus, func(e AutoStarted) {
		msg, bad := AutoStartToast(fp.AutoStart(e))
		kind := shell.ToastInfo
		if bad {
			kind = shell.ToastError
		}
		s.Toast(msg, kind)
		t, body := AutoStartNotice(fp.AutoStart(e))
		s.Bus.Publish(app.WorkDone{Title: t, Body: body})
		if e.Project != "" {
			a.schedule(false, false, e.Project)
		}
	})
	shell.Subscribe(s.Bus, func(e Review) {
		t := ReviewText(fp.ItemEvent(e))
		s.Toast(t, shell.ToastInfo)
		s.Bus.Publish(app.WorkDone{Title: t, Body: "All its agent tasks finished"})
	})
	a.publishSession()
	return a
}

// listedFirst runs f once the projects were listed (a command run before
// any view showed them knows no selected project yet).
func (a *Area) listedFirst(f func()) func() {
	return func() {
		if a.listed {
			f()
			return
		}
		a.RefreshProjects(f)
	}
}

func (a *Area) toastErr(err error) { a.s.Toast(err.Error(), shell.ToastError) }

// ---- reading

// Infos are the projects Flint knows (nil before the first answer).
func (a *Area) Infos() []fp.ProjectInfo { return a.infos }

// Selected is the project the panel shows.
func (a *Area) Selected() string { return a.selected }

// Project is a folder's project as last read (nil: not read).
func (a *Area) Project(folder string) *fp.Project { return a.data[folder].project }

func (a *Area) info(folder string) *fp.ProjectInfo {
	i := slices.IndexFunc(a.infos, func(p fp.ProjectInfo) bool { return p.Path == folder })
	if i < 0 {
		return nil
	}
	return &a.infos[i]
}

// RefreshProjects lists the projects and keeps the selection on one of
// them; then runs after (may be nil).
func (a *Area) RefreshProjects(after func()) {
	shell.Go(a.s, func() ([]fp.ProjectInfo, error) { return a.b.Projects(), nil }, func(infos []fp.ProjectInfo, _ error) {
		a.infos, a.listed = infos, true
		a.selected = PickSelected(infos, a.selected)
		if after != nil {
			after()
		}
	})
}

// LoadProject reads a project with its items; the previous items stay when
// the read fails.
func (a *Area) LoadProject(folder string, after ...func()) {
	if folder == "" {
		return
	}
	a.loadSeq[folder]++
	seq := a.loadSeq[folder]
	shell.Go(a.s, func() (fp.Project, error) { return a.b.Load(folder) }, func(p fp.Project, err error) {
		if seq != a.loadSeq[folder] {
			return
		}
		next := loaded{project: a.data[folder].project}
		if err != nil {
			next.err = err.Error()
		} else {
			next.project = &p
		}
		a.data[folder] = next
		a.syncClone(folder, next.project)
		for _, f := range after {
			f()
		}
	})
}

// syncClone takes the clone the load saw; a clone this window has just
// asked for (no destination yet) stays until the call ends.
func (a *Area) syncClone(folder string, p *fp.Project) {
	if p != nil && p.Clone != nil {
		a.clones[folder] = &CloneState{Repo: p.Clone.Repo, Destination: p.Clone.Destination, Progress: p.Clone.Progress}
		return
	}
	if c := a.clones[folder]; c != nil && c.Destination != "" {
		delete(a.clones, folder)
	}
}

func (a *Area) setClone(folder string, c *CloneState) {
	if c == nil {
		delete(a.clones, folder)
	} else {
		a.clones[folder] = c
	}
	a.s.Invalidate()
}

// Select shows a project in the panel.
func (a *Area) Select(folder string) {
	a.selected = folder
	a.LoadProject(folder)
}

// targets are the folders the views show now.
func (a *Area) targets() []string {
	var out []string
	if a.panelShown && a.selected != "" {
		out = append(out, a.selected)
	}
	for f := range a.boards {
		if !slices.Contains(out, f) {
			out = append(out, f)
		}
	}
	return out
}

func (a *Area) following() bool { return a.panelShown || len(a.boards) > 0 }

// schedule gathers events for 100 ms, then lists the projects and reads the
// folders asked for (store.ts schedule). Nothing while no view follows.
func (a *Area) schedule(list, all bool, folder string) {
	if !a.following() {
		return
	}
	a.wantList = a.wantList || list
	a.wantAll = a.wantAll || all
	if folder != "" {
		a.wantFolders[folder] = true
	}
	if a.timer != nil {
		a.timer.Stop()
	}
	a.timerGen++
	gen := a.timerGen
	a.timer = time.AfterFunc(refreshDelay, func() { a.s.Post(func() { a.flush(gen) }) })
}

func (a *Area) flush(gen int) {
	if gen != a.timerGen {
		return
	}
	a.timer = nil
	list, all, want := a.wantList, a.wantAll, a.wantFolders
	a.wantList, a.wantAll, a.wantFolders = false, false, map[string]bool{}
	read := func() {
		for _, f := range a.targets() {
			if list || all || want[f] {
				a.LoadProject(f)
			}
		}
	}
	if list {
		a.RefreshProjects(read)
	} else {
		read()
	}
}

// follow starts following (a view was shown): read now.
func (a *Area) follow() {
	a.RefreshProjects(func() {
		for _, f := range a.targets() {
			a.LoadProject(f)
		}
	})
}

func (a *Area) setPanelShown(on bool) {
	if on == a.panelShown {
		return
	}
	a.panelShown = on
	if on {
		a.follow()
	}
}

// ---- opening, creating and closing projects

// pickFolder asks for a folder off the UI goroutine; then runs done with it
// ("" when none).
func (a *Area) pickFolder(done func(dir string)) {
	shell.Go(a.s, a.b.PickFolder, func(dir string, err error) {
		if err != nil {
			a.toastErr(err)
			dir = ""
		}
		if dir != "" {
			done(dir)
		}
	})
}

// OpenProject picks a folder that holds flint-project.json and shows it.
func (a *Area) OpenProject() {
	a.pickFolder(func(dir string) {
		shell.Go(a.s, func() (fp.ProjectInfo, error) { return a.b.Open(dir) }, func(info fp.ProjectInfo, err error) {
			if err != nil {
				a.toastErr(err)
				return
			}
			a.RefreshProjects(func() { a.Select(info.Path) })
		})
	})
}

// NewProject picks a folder, then asks for a name in the panel.
func (a *Area) NewProject() {
	a.pickFolder(func(dir string) {
		a.s.ShowPanel(PanelID)
		a.openDialog("newProject", dir, "panel")
	})
}

// CreateProject makes the folder a project; done gets the error to show.
func (a *Area) CreateProject(folder, name string, done func(string)) {
	shell.Go(a.s, func() (fp.ProjectInfo, error) { return a.b.Create(folder, strings.TrimSpace(name)) }, func(info fp.ProjectInfo, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		a.RefreshProjects(func() { a.Select(info.Path) })
		done("")
	})
}

// CloseProject forgets a remembered project after asking.
func (a *Area) CloseProject(info fp.ProjectInfo) {
	a.s.Confirm("Close the project \""+info.Name+"\"?\n\nIts files stay where they are. Flint forgets the folder and the links of its items to agent tasks (the tasks stay).", "Close Project", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Close(info.Path) }, func(_ struct{}, err error) {
			if err != nil {
				a.toastErr(err)
				return
			}
			a.RefreshProjects(func() { a.LoadProject(a.selected) })
		})
	})
}

func (a *Area) needProject(folder string) bool {
	if folder == "" {
		a.s.Toast("Open or create a project first: Open Project… or New Project…", shell.ToastError)
		return false
	}
	return true
}

// OpenNewItem asks for an item's title in the panel or the board ("board").
func (a *Area) OpenNewItem(folder, host string) {
	if !a.needProject(folder) {
		return
	}
	if host == "panel" {
		a.s.ShowPanel(PanelID)
	}
	a.openDialog("newItem", folder, host)
}

// CreateItem writes the item's file from a template and opens it.
func (a *Area) CreateItem(folder, title, workflow string, done func(string)) {
	req := fp.NewItemRequest{Title: strings.TrimSpace(title), Workflow: workflow}
	shell.Go(a.s, func() (fp.ItemView, error) { return a.b.NewItemWith(folder, req) }, func(it fp.ItemView, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		a.openFile(it.Path)
		a.LoadProject(folder)
		done("")
	})
}

func (a *Area) openFile(path string) { a.s.Bus.Publish(files.OpenFileRequest{Path: path}) }

// OpenWorkflowRun opens a run's tab (the workflows area draws it).
func (a *Area) OpenWorkflowRun(id string) {
	if !a.s.Bus.Publish(cards.OpenRunRequest{ID: id}) {
		a.s.Toast("The Workflows feature is off: switch it on to open this run", shell.ToastInfo)
	}
}

// OpenImportIssues opens Import Issues… in the panel or the board.
func (a *Area) OpenImportIssues(folder, host string) {
	if !a.needProject(folder) {
		return
	}
	if host == "panel" {
		a.s.ShowPanel(PanelID)
	}
	a.openDialog("importIssues", folder, host)
}

// RefreshIssues updates the linked items and says what it did.
func (a *Area) RefreshIssues(folder string) {
	if folder == "" {
		return
	}
	shell.Go(a.s, func() (fp.RefreshResult, error) { return a.b.RefreshIssues(folder) }, func(r fp.RefreshResult, err error) {
		if err != nil {
			a.toastErr(err)
			return
		}
		a.LoadProject(folder)
		text, details := RefreshSummary(r)
		if len(details) == 0 {
			a.s.Toast(text, shell.ToastInfo)
			return
		}
		kind := shell.ToastInfo
		if len(r.Conflicts) > 0 || len(r.Errors) > 0 {
			kind = shell.ToastError
		}
		a.s.Toast(text+"\n"+strings.Join(details, "\n"), kind)
	})
}

// do runs a call that returns only an error; on success then runs; the
// project is read again either way.
func (a *Area) do(folder string, call func() error, then func()) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, call() }, func(_ struct{}, err error) {
		if err != nil {
			a.toastErr(err)
		} else if then != nil {
			then()
		}
		a.LoadProject(folder)
	})
}

// TakeIssueTitle gives the item its issue's title.
func (a *Area) TakeIssueTitle(folder, id string) {
	a.do(folder, func() error { _, err := a.b.TakeIssueTitle(folder, id); return err }, nil)
}

// ReportToIssue: Go builds the comment and asks; nothing is sent without it.
func (a *Area) ReportToIssue(folder, id string) {
	shell.Go(a.s, func() (fp.ReportResult, error) { return a.b.ReportToIssue(folder, id) }, func(r fp.ReportResult, err error) {
		switch {
		case err != nil:
			a.toastErr(err)
			return
		case r.Cancelled:
			return
		case r.Warning != "":
			a.s.Toast(r.Warning, shell.ToastError)
		case r.Closed:
			a.s.Toast("Commented on the issue and closed it", shell.ToastInfo)
		default:
			a.s.Toast("Commented on the issue", shell.ToastInfo)
		}
		a.LoadProject(folder)
	})
}

// OpenIssue opens an item's issue in the browser.
func (a *Area) OpenIssue(folder, id string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenIssue(folder, id) }, func(_ struct{}, err error) {
		if err != nil {
			a.toastErr(err)
		}
	})
}

// RenameOldConfig renames flint-backlog.json (Go asks first).
func (a *Area) RenameOldConfig(folder string) {
	shell.Go(a.s, func() (fp.ProjectInfo, error) { return a.b.RenameOldConfig(folder) }, func(info fp.ProjectInfo, err error) {
		if err != nil {
			if !strings.Contains(err.Error(), "cancelled") {
				a.toastErr(err)
			}
		} else {
			a.s.Toast("Renamed "+fp.OldConfigFile+" to "+fp.ConfigFile+": \""+info.Name+"\" can be edited and delegated now. Commit the rename if the folder is in a repository.", shell.ToastInfo)
		}
		a.RefreshProjects(func() { a.LoadProject(folder) })
	})
}

// AddContext writes PROJECT.md from a template and opens it.
func (a *Area) AddContext(folder string) {
	shell.Go(a.s, func() (fp.ContextView, error) { return a.b.AddContext(folder) }, func(c fp.ContextView, err error) {
		if err != nil {
			a.toastErr(err)
		} else {
			a.openFile(c.Path)
		}
		a.LoadProject(folder)
	})
}

func itemKey(folder, id string) string { return folder + "\n" + id }

// Busy reports whether an item has an action running.
func (a *Area) Busy(folder, id string) bool { return a.busy[itemKey(folder, id)] }

// withBusy runs work off the UI goroutine with the item marked busy; the
// project is read again after.
func (a *Area) withBusy(folder, id string, work func()) {
	k := itemKey(folder, id)
	if a.busy[k] {
		return
	}
	a.busy[k] = true
	go func() {
		work()
		a.s.Post(func() {
			delete(a.busy, k)
			a.LoadProject(folder)
		})
	}()
}

// SetStatus sets an item's status; Go's refusal is shown as it is.
func (a *Area) SetStatus(folder, id, status string) {
	a.withBusy(folder, id, func() {
		if _, err := a.b.SetStatus(folder, id, status); err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// CancelStart forgets an item's waiting start.
func (a *Area) CancelStart(folder, id string) {
	a.withBusy(folder, id, func() {
		if err := a.b.CancelStart(folder, id); err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// ---- Repositories and Delegate (off the UI goroutine: they wait for
// answers)

// ask shows the UI's confirmation and waits (off the UI goroutine): the
// index of the button chosen, or shell.DialogCancel.
func (a *Area) ask(message string, buttons ...string) int {
	title, desc := shell.SplitConfirm(message)
	d := &shell.Dialog{Title: title, Message: desc, Buttons: buttons, Default: 0}
	return a.s.Dialogs.Show(context.Background(), d)
}

// onUI runs f on the UI goroutine and waits for its result.
func onUI[T any](a *Area, f func() T) T {
	ch := make(chan T, 1)
	a.s.Post(func() { ch <- f() })
	return <-ch
}

func (a *Area) activeRoot() string { return onUI(a, a.s.ActiveRoot) }

// locate says which repository to find, then asks for the folder; false
// when the user stopped or it was refused (asked: the user was just told).
func (a *Area) locate(folder, repo, url, note string, asked bool) bool {
	if !asked && a.ask(LocateQuestion(repo, url, note), "Choose Folder…") != 0 {
		return false
	}
	dir, err := a.b.PickFolder()
	if err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
	}
	if dir == "" {
		return false
	}
	if _, err := a.b.Locate(folder, repo, dir); err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
		return false
	}
	return true
}

// clone asks for the parent folder, then Go asks again and runs git;
// true when the repository is located now.
func (a *Area) clone(folder, repo string) bool {
	if onUI(a, func() bool { return a.clones[folder] != nil }) {
		a.s.Toast("A clone of this project is running: wait for it or cancel it", shell.ToastError)
		return false
	}
	parent, err := a.b.PickFolder()
	if err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
	}
	if parent == "" {
		return false
	}
	a.s.Post(func() { a.setClone(folder, &CloneState{Repo: repo}) })
	r, err := a.b.Clone(folder, repo, parent)
	a.s.Post(func() { a.setClone(folder, nil); a.LoadProject(folder) })
	if err != nil {
		msg, bad := CloneFailure(repo, err.Error())
		kind := shell.ToastInfo
		if bad {
			kind = shell.ToastError
		}
		a.s.Toast(msg, kind)
		return false
	}
	a.s.Toast(ClonedText(repo, r), shell.ToastInfo)
	return true
}

// attach adds a located checkout outside the workspace to it.
func (a *Area) attach(dir string) bool {
	a.s.Post(func() { a.s.Bus.Publish(files.AddRootRequest{Path: dir}) })
	// The files area adds it; Go sees the new root on the next load.
	ok := onUI(a, func() bool { return slices.Contains(a.s.Workspace().Roots, dir) })
	for i := 0; !ok && i < 50; i++ {
		time.Sleep(100 * time.Millisecond)
		ok = onUI(a, func() bool { return slices.Contains(a.s.Workspace().Roots, dir) })
	}
	if ok {
		a.s.Toast("Added "+dir+" to the workspace", shell.ToastInfo)
	}
	return ok
}

// trust trusts a folder after saying that it is for the whole folder.
func (a *Area) trust(question, dir string) bool {
	if a.ask(question, "Trust Folder") != 0 {
		return false
	}
	if err := a.b.TrustFolder(dir); err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
		return false
	}
	return true
}

// RepoAction runs a Repositories row's action: locate, clone, attach or
// trust.
func (a *Area) RepoAction(folder string, r fp.RepositoryView, action string) {
	go func() {
		switch action {
		case "locate":
			a.locate(folder, r.Name, r.URL, "", false)
		case "clone":
			a.clone(folder, r.Name)
		case "attach":
			a.attach(r.Folder)
		case "trust":
			a.trust(TrustQuestion(r.Name, r.Folder, ""), r.Folder)
		}
		a.s.Post(func() { a.LoadProject(folder) })
	}()
}

// CancelClone stops the clone running for a project.
func (a *Area) CancelClone(folder string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.CancelClone(folder) }, func(_ struct{}, err error) {
		if err != nil {
			a.toastErr(err)
		}
	})
}

// TrustProject trusts the project's own folder after asking.
func (a *Area) TrustProject(info fp.ProjectInfo, after func()) {
	go func() {
		ok := a.trust(TrustProjectQuestion(info.Name, info.Path), info.Path)
		a.s.Post(func() {
			a.RefreshProjects(func() { a.LoadProject(info.Path) })
			if ok && after != nil {
				after()
			}
		})
	}()
}

// resolve fixes one thing in the way of Delegate with the user's help.
func (a *Area) resolve(folder string, is DelegateIssue, item fp.ItemView) bool {
	note := TogetherNote(item)
	switch is.Fix {
	case FixLocate:
		if is.Folder != "" {
			return a.locate(folder, is.Repo, is.URL, note, false)
		}
		switch a.ask(NoCheckoutQuestion(is.Repo, is.URL, note), "Locate…", "Clone…") {
		case 0:
			return a.locate(folder, is.Repo, is.URL, note, true)
		case 1:
			return a.clone(folder, is.Repo)
		}
		return false
	case FixAttach:
		return a.attach(is.Folder)
	case FixTrust:
		return a.trust(TrustQuestion(is.Repo, is.Folder, note), is.Folder)
	}
	return false
}

// Delegate starts the item's agent tasks, walking the user through what is
// missing first, one step at a time (delegateItem).
func (a *Area) Delegate(folder, id string) {
	a.withBusy(folder, id, func() { a.delegate(folder, id) })
}

func (a *Area) delegate(folder, id string) {
	last := ""
	var p fp.Project
	for step := 0; step < 12; step++ {
		var err error
		p, err = a.b.Load(folder)
		var item *fp.ItemView
		if err == nil {
			if i := slices.IndexFunc(p.Items, func(it fp.ItemView) bool { return it.ID == id }); i >= 0 {
				item = &p.Items[i]
			}
		}
		if item == nil {
			a.s.Toast("The item is not in the project any more", shell.ToastError)
			return
		}
		next := NextDelegateStep(DelegateIssues(*item, p.Repositories, a.activeRoot()), last)
		if next.Kind == "delegate" {
			break
		}
		if next.Kind == "stuck" {
			a.s.Toast(next.Message, shell.ToastError)
			return
		}
		if !a.resolve(folder, next.Issue, *item) {
			return
		}
		last = next.Sig
	}
	root := a.activeRoot()
	res, err := a.b.Delegate(folder, id, root)
	if err != nil {
		a.s.Toast(err.Error(), shell.ToastError)
		return
	}
	if res.NotReady {
		waiting := res.WaitingFor
		if len(waiting) == 0 {
			waiting = res.Item.WaitingFor
		}
		if a.ask(NotReadyQuestion(res.Item, waiting, p.Items), "Start When Ready") == 0 {
			if _, err := a.b.StartWhenReady(folder, id, root); err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			a.s.Toast(WaitingToast(res.Item.Title, waiting, p.Items), shell.ToastInfo)
		}
		return
	}
	if res.Warning != "" {
		a.s.Toast(StartedText(res.Item, len(res.Tasks))+", but "+res.Warning, shell.ToastError)
	} else {
		a.s.Toast(StartedText(res.Item, len(res.Tasks)), shell.ToastInfo)
	}
}

// OpenTask: Open on an item's agent task, its folder and chat, as in the
// Agent Tasks panel (store.ts openItemTask): the agents area opens it.
func (a *Area) OpenTask(t fp.TaskView) {
	if !a.s.Bus.Publish(agentreq.OpenTaskRequest{ID: t.ID}) {
		a.s.ShowPanel(agents.PanelTasks)
	}
}

// AskAboutProblem: Ask the agent hands a problem file to the agent chat
// (store.ts askAboutProblem).
func (a *Area) AskAboutProblem(p *fp.Project, pr fp.Problem) {
	path := filepath.Join(p.Path, pr.File)
	a.s.Bus.Publish(agentreq.AskRequest{Prompt: ProblemPrompt(p.Name, p.Path, pr),
		Attachments: []as.Attachment{{Path: path}}, Root: shell.RootOf(a.s.Workspace().Roots, path)})
}

// OpenURL opens a pull request.
func (a *Area) OpenURL(url string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenURL(url) }, func(_ struct{}, err error) {
		if err != nil {
			a.toastErr(err)
		}
	})
}

// ---- boards

// OpenBoard opens a project's board in a tab.
func (a *Area) OpenBoard(info fp.ProjectInfo) {
	id := BoardTabID(info.Path)
	if t, ok := a.s.Tab(id); ok {
		a.s.OpenTab(*t)
		return
	}
	bd := newBoard(a, info.Path)
	a.boards[info.Path] = bd
	a.s.OpenTab(shell.Tab{ID: id, Kind: BoardKind, Title: BoardTitle(info.Name), Tip: info.Path, Content: bd})
	a.follow()
}

// ShowBoard is Show Project Board: the selected project's.
func (a *Area) ShowBoard() {
	show := func() {
		info := a.info(a.selected)
		if info == nil {
			a.s.Toast("No project yet: Open Project… or New Project…", shell.ToastError)
			return
		}
		a.OpenBoard(*info)
	}
	if !a.listed {
		a.RefreshProjects(show)
		return
	}
	show()
}

// ---- dialogs

func (a *Area) openDialog(kind, folder, host string) {
	if a.dlg != nil && a.dlg.close != nil {
		a.dlg.close()
	}
	d := &dialog{kind: kind, folder: folder, host: host}
	a.dlg = d
	var m shell.Modal
	switch kind {
	case "newProject":
		m = a.newProjectModal(d)
	case "newItem":
		m = a.newItemModal(d)
	case "importIssues":
		m = a.importModal(d)
	case "plan":
		m = a.planModal(d)
	default:
		return
	}
	m.OnClose = func() {
		if a.dlg == d {
			a.dlg = nil
		}
	}
	d.close = a.s.OpenModal(m)
}

// Dialog is the open dialog's kind ("" for none).
func (a *Area) Dialog() string {
	if a.dlg == nil {
		return ""
	}
	return a.dlg.kind
}

// CloseDialog closes the open dialog.
func (a *Area) CloseDialog() {
	if d := a.dlg; d != nil {
		a.dlg = nil
		if d.close != nil {
			d.close()
		}
	}
}

// OpenPlan is Plan with Agent…: it asks for the goal and the agent in the
// panel ("panel") or the board that asked ("board") (store.ts openPlan).
func (a *Area) OpenPlan(folder, host string) {
	if !a.needProject(folder) {
		return
	}
	if host == "panel" {
		a.s.ShowPanel(PanelID)
	}
	a.openDialog("plan", folder, host)
}

// PlanWithAgent asks Go for the planning prompt and puts it into a chat
// draft with the agent: the user reads it, adds words and sends it.
// When the planning tool is off the user is told what to switch on. done
// gets the error to show in the dialog, "" on success (store.ts
// planWithAgent).
func (a *Area) PlanWithAgent(folder, goal, agent string, done func(string)) {
	shell.Go(a.s, func() (fp.PlanPrompt, error) { return a.b.PlanPrompt(folder, strings.TrimSpace(goal)) }, func(plan fp.PlanPrompt, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		if !plan.ToolOn {
			a.s.Toast(PlanToolOff, shell.ToastInfo)
		}
		root := shell.RootOf(a.s.Workspace().Roots, folder)
		if root == "" {
			root = a.s.ActiveRoot()
		}
		none := "No chat with " + agent + " could be opened."
		if !a.s.Bus.Publish(agentreq.AskRequest{Prompt: plan.Prompt, Root: root, Agent: agent, Done: func(id string) {
			if id == "" {
				done(none)
				return
			}
			done("")
		}}) {
			done(none)
		}
	})
}
