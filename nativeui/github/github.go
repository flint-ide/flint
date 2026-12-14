// Package github is the GitHub area of Flint's native window
// (docs/design/native-ui.md): the Pull Requests side panel, a pull request
// in a tab (header, checks, description, files, commits, reviews and the
// review bar), a changed file of it side by side with its review threads,
// a failed CI run's log in a tab, the status bar's CI of the current
// branch, and signing in to GitHub where the panel needs it.
//
// It ports frontend/src/components/github/* (PullRequestsPanel,
// PullRequestView, PullRequestDiffView, ReviewThread, ReviewBar, CIStatus,
// CILogView, PrBadge), components/layout/CIWidget.tsx,
// components/accounts/{SignInWithGitHub,GitHubError}.tsx, the stores
// store/pullRequests.ts and store/ci.ts, lib/prReview.ts, lib/prMenu.ts
// and the GitHub commands of commands/featureCommands.ts. ✦ Review with
// Agent and ✦ Address Review Comments (the row menu and
// commands/prCommands.ts, store/prAgent.ts) hand the work to the agents
// area (agentreq.AskRequest). The CI of agent tasks' pull requests, with
// their ✦ Fix CI and ✦ Review comments (components/tasks/TaskCI.tsx), is
// followed here for the agents area (taskci.go). Not here yet: the PR tab's
// agent buttons and a thread's ✦ Ask agent (components/github/
// ReviewAgent.tsx), the CI banner's Fix with agent (store/ci.ts; its
// prompt, CIFixPrompt, is here), components/review/* and
// commands/reviewCommands.ts.
package github

import (
	"context"
	"strconv"
	"strings"
	"time"

	"flint/internal/accounts"
	gh "flint/internal/github"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: GitHubAPI's methods (api_github.go,
// api_ci.go), the branch from GitAPI.Status, the CI settings, AccountsAPI's
// sign-in for GitHub (api_accounts.go) and the app's link opener. Every
// call is made off the UI goroutine.
type Backend interface {
	Check(dir string, force bool) gh.Status
	List(dir string, filter gh.ListFilter, force bool) ([]gh.PullRequest, error)
	Details(dir string, number int, force bool) (gh.Details, error)
	FileDiff(dir string, number int, path string) (gh.FileDiff, error)
	Reply(dir string, number int, threadID, body string) error
	SetResolved(dir string, number int, threadID string, resolved bool) error
	AddComment(dir string, number int, comment gh.NewComment) error
	SubmitReview(dir string, number int, event, body string) error
	DiscardReview(dir string, number int) error
	Checkout(dir string, number int) error
	BranchChecks(dir, branch string) (gh.BranchChecks, error)
	CILog(dir string, runID, jobID int64) (CILog, error)
	// RerunFailed asks the user first (a native dialog in Go) and fails
	// with an error containing "cancelled" when they decline.
	RerunFailed(dir string, runID int64) error

	// Branch is the checked-out branch of the repository dir is in ("" when
	// detached): GitAPI.Status(dir).Branch.
	Branch(dir string) (string, error)
	// CIPollSeconds is settings.CI.PollSeconds.
	CIPollSeconds() int

	// GitHubProvider is GitHub's entry of AccountsAPI.Providers.
	GitHubProvider() (Provider, error)
	StartSignIn() (SignInCode, error)
	OpenSignInPage(id string) error
	FinishSignIn(ctx context.Context, id string) (accounts.Account, error)
	CancelSignIn(id string)
	// ImportGitHubCLI asks the user first (a native dialog in Go).
	ImportGitHubCLI() (accounts.Account, error)

	// OpenURL opens an http(s) link in the browser.
	OpenURL(url string) error
	// ReviewDraft is GitHubAPI.ReviewDraft: the agent's draft of a pull
	// request's unresolved review feedback (threadID: one thread).
	ReviewDraft(dir string, number int, threadID string) (ReviewDraft, error)
	// CIFailure is GitHubAPI.CIFailure: the failed jobs of a run (jobIDs:
	// only these) with their logs, redacted and bounded, for Fix with
	// agent.
	CIFailure(dir string, runID int64, jobIDs []int64) (CIReport, error)
}

// CILog mirrors main.CILog: a run's failed-steps log for the log tab.
type CILog struct {
	Text string
	// Files maps paths as the log writes them to workspace paths (relative
	// to the folder asked about).
	Files map[string]string
	// Truncated: the start is missing.
	Truncated bool
}

// Provider mirrors the parts of main.ProviderInfo the sign-in shows.
type Provider struct {
	Host string
	// SignIn is "" when "Sign in" can start, else why not.
	SignIn string
	// Account is the signed-in account (nil when none).
	Account *accounts.Account
}

// SignInCode mirrors main.SignInCode.
type SignInCode struct {
	ID        string
	UserCode  string
	ExpiresIn int // seconds
}

// The ids of the area's panel, tab kinds and tabs (store/editor.ts,
// panels/index.ts).
const (
	PanelID     = "pulls"
	PanelOrder  = 40
	KindPR      = "pr"
	KindPRDiff  = "prdiff"
	KindCILog   = "cilog"
	panelTitle  = "Pull Requests"
	signInIntro = "Sign in to GitHub to see and review this repository's pull requests. Flint keeps the token in the system keyring."
)

// PRTabID is a pull request tab's id (editor.ts pullRequestTabId).
func PRTabID(root string, number int) string { return "pr:" + detailsKey(root, number) }

// DiffTabID is a pull request file's tab id (editor.ts pullRequestDiffTabId).
func DiffTabID(root string, number int, path string) string {
	return "prdiff:" + detailsKey(root, number) + ":" + path
}

// CILogTabID is a CI log tab's id (editor.ts ciLogTabId).
func CILogTabID(root string, runID, jobID int64) string {
	return "cilog:" + root + "#" + strconv.FormatInt(runID, 10) + "/" + strconv.FormatInt(jobID, 10)
}

func detailsKey(root string, number int) string { return root + "#" + strconv.Itoa(number) }

// Who and ListState are the list's filters (pullRequests.ts).
var (
	whoOptions = []controls.Option{
		{Value: "all", Label: "All"},
		{Value: "mine", Label: "Created by me"},
		{Value: "review", Label: "Review requested"},
	}
	stateOptions = []controls.Option{
		{Value: "open", Label: "Open"},
		{Value: "closed", Label: "Closed"},
		{Value: "merged", Label: "Merged"},
		{Value: "all", Label: "All states"},
	}
)

// Area is the GitHub area.
type Area struct {
	s   *shell.Shell
	b   Backend
	kit *controls.Kit
	// Now is the clock of "5m ago"; time.Now by default.
	Now func() time.Time
	// After runs f on the UI goroutine after d (CI polling) and returns a
	// stop function; time.AfterFunc + Post by default.
	After func(d time.Duration, f func()) (stop func())

	list    listState
	details map[string]*detailsEntry
	busy    map[string]string // what a pull request is busy with, by detailsKey
	ci      *ciEntry          // the current branch's
	ciRoot  string            // the root the current entry follows
	ciSeq   int
	signIn  signInState
	panel   *panel
	threads map[string]*threadView // by thread id: open state and unsent replies
	// drafting are the review drafts being built (prAgent.ts busy).
	drafting map[string]bool
	// taskCI are the agent tasks' pull requests followed, by task id.
	taskCI map[string]*taskCIEntry
}

// listState is the list of pullRequests.ts.
type listState struct {
	root          string
	who, state    string
	query         string
	status        *gh.Status
	items         []gh.PullRequest
	loading       bool
	err           string
	seq           int
	shown, active bool
}

// detailsEntry is a pull request opened in tabs (pullRequests.ts DetailsEntry).
type detailsEntry struct {
	data    *gh.Details
	loading bool
	err     string
	seq     int
	waiters []func()
}

// Install registers the area: the Pull Requests panel and its command, the
// tab kinds, the GitHub commands, the status bar's CI and the bus
// subscriptions. Start does the first backend calls.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper), Now: time.Now,
		details: map[string]*detailsEntry{}, busy: map[string]string{}, drafting: map[string]bool{}}
	a.After = func(d time.Duration, f func()) func() {
		t := time.AfterFunc(d, func() { s.Post(f); s.Invalidate() })
		return func() { t.Stop() }
	}
	a.list.who, a.list.state = "all", "open"
	a.panel = newPanel(a)
	if _, err := s.AddPanel(shell.SidePanel{ID: PanelID, Title: panelTitle, Icon: "updown", Order: PanelOrder, Content: a.panel,
		Command: &shell.PanelCommand{ID: "github.pullRequests", Title: "Pull Requests…", Category: "GitHub", Keywords: "pr review github list"}}); err != nil {
		panic("github: " + err.Error())
	}
	for _, k := range []shell.TabKind{{ID: KindPR, Icon: "updown"}, {ID: KindPRDiff, Icon: "updown"}, {ID: KindCILog, Icon: "terminal"}} {
		if _, err := s.RegisterTabKind(k); err != nil {
			panic("github: " + err.Error())
		}
	}
	s.Commands.RegisterAll(
		shell.Command{ID: "github.refresh", Title: "Refresh Pull Requests", Category: "GitHub", Keywords: "pr reload github",
			When: func() bool { return a.panelShown() || a.activePR() != nil }, Run: a.refreshCommand},
		shell.Command{ID: "github.openInBrowser", Title: "Open Pull Request on GitHub", Category: "GitHub", Keywords: "pr browser web",
			When: func() bool { p := a.activePR(); return p != nil && p.data() != nil },
			Run: func() {
				if p := a.activePR(); p != nil && p.data() != nil {
					a.OpenInBrowser(p.data().URL)
				}
			}},
		shell.Command{ID: "github.checkout", Title: "Check Out Pull Request", Category: "GitHub", Keywords: "pr branch checkout fetch",
			When: func() bool { p := a.activePR(); return p != nil && p.data() != nil && p.data().State == "OPEN" },
			Run: func() {
				if p := a.activePR(); p != nil && p.data() != nil {
					a.Checkout(p.root, p.number, p.data().HeadRef)
				}
			}},
	)
	s.Commands.RegisterAll(a.agentCommands()...)
	a.installCIStatus()
	a.installTaskCI()
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) { a.workspaceChanged(e.Workspace) })
	return a
}

// Start follows the current branch's CI (CIWidget.tsx calls followCI when
// the window starts).
func (a *Area) Start() { a.followCurrent() }

// prRef is the pull request a tab shows.
type prRef struct {
	a      *Area
	root   string
	number int
}

func (p *prRef) data() *gh.Details {
	if e := p.a.details[detailsKey(p.root, p.number)]; e != nil {
		return e.data
	}
	return nil
}

// activePR is the pull request of the active tab (its overview or one of
// its files), nil for none (featureCommands.ts activePullRequest).
func (a *Area) activePR() *prRef {
	t, ok := a.s.Tab(a.s.ActiveTab())
	if !ok {
		return nil
	}
	switch c := t.Content.(type) {
	case *prTab:
		return &prRef{a, c.root, c.number}
	case *diffTab:
		return &prRef{a, c.root, c.number}
	}
	return nil
}

func (a *Area) panelShown() bool {
	id, visible := a.s.ActivePanel()
	return visible && id == PanelID
}

// refreshCommand is github.refresh: the active pull request and, while the
// panel is shown, the list.
func (a *Area) refreshCommand() {
	if p := a.activePR(); p != nil {
		a.LoadDetails(p.root, p.number, true, nil)
	}
	if a.panelShown() {
		a.LoadList(a.list.root, true)
	}
}

// workspaceChanged closes the tabs of projects that left the workspace
// (editor.ts closePaths) and follows the new active project.
func (a *Area) workspaceChanged(ws shell.Workspace) {
	for _, kind := range []string{KindPR, KindPRDiff, KindCILog} {
		for _, t := range a.s.TabsOfKind(kind) {
			if r, ok := t.Content.(interface{ rootDir() string }); ok && !contains(ws.Roots, r.rootDir()) {
				a.s.CloseTab(t.ID)
			}
		}
	}
	a.followCurrent()
}

func contains(roots []string, root string) bool {
	for _, r := range roots {
		if r == root {
			return true
		}
	}
	return false
}

// currentRoot is the project the panel and the CI follow: the active tab's,
// else the primary one (PullRequestsPanel.tsx, useGit's folder).
func (a *Area) currentRoot() string { return a.s.ActiveRoot() }

// OpenInBrowser opens an http(s) link (pullRequests.ts openInBrowser).
func (a *Area) OpenInBrowser(u string) {
	if !IsWebURL(u) {
		return
	}
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.OpenURL(u) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// LoadList loads the list for root, checking the account and repository
// first; force skips Go's cache (pullRequests.ts loadPullRequests).
func (a *Area) LoadList(root string, force bool) {
	l := &a.list
	l.seq++
	seq := l.seq
	if root != l.root {
		l.items, l.status = nil, nil
	}
	l.root, l.loading, l.err = root, root != "", ""
	if root == "" {
		return
	}
	who, state := l.who, l.state
	type result struct {
		status gh.Status
		items  []gh.PullRequest
	}
	shell.Go(a.s, func() (result, error) {
		st := a.b.Check(root, force)
		if st.State != "ok" {
			return result{status: st}, nil
		}
		items, err := a.b.List(root, gh.ListFilter{Who: who, State: state}, force)
		return result{st, items}, err
	}, func(r result, err error) {
		if seq != l.seq {
			return
		}
		l.loading = false
		if err != nil {
			l.err = err.Error()
			return
		}
		st := r.status
		l.status, l.items = &st, r.items
	})
}

// SetListFilter changes whose and which pull requests the list shows and
// loads it again (pullRequests.ts setListFilter).
func (a *Area) SetListFilter(who, state string) {
	if who != "" {
		a.list.who = who
	}
	if state != "" {
		a.list.state = state
	}
	a.LoadList(a.list.root, false)
}

// LoadDetails loads (or refreshes) a pull request shown in a tab; calls at
// the same time share one request unless force. then, if not nil, runs
// once it is done (pullRequests.ts loadDetails).
func (a *Area) LoadDetails(root string, number int, force bool, then func()) {
	key := detailsKey(root, number)
	e := a.details[key]
	if e == nil {
		e = &detailsEntry{}
		a.details[key] = e
	}
	if then != nil {
		e.waiters = append(e.waiters, then)
	}
	if e.loading && !force {
		return
	}
	e.loading = true
	e.seq++
	seq := e.seq
	shell.Go(a.s, func() (gh.Details, error) { return a.b.Details(root, number, force) }, func(d gh.Details, err error) {
		if seq != e.seq {
			return
		}
		e.loading = false
		if err != nil {
			e.err = err.Error()
		} else {
			e.data, e.err = &d, ""
		}
		w := e.waiters
		e.waiters = nil
		for _, f := range w {
			f()
		}
	})
}

// Details is what is loaded of a pull request (nil before), its error and
// whether a load is running.
func (a *Area) Details(root string, number int) (d *gh.Details, err string, loading bool) {
	if e := a.details[detailsKey(root, number)]; e != nil {
		return e.data, e.err, e.loading
	}
	return nil, "", false
}

// Busy is what a pull request is busy with ("" for nothing).
func (a *Area) Busy(root string, number int) string { return a.busy[detailsKey(root, number)] }

// dropDetails forgets a closed pull request's data unless another of its
// tabs is still open (pullRequests.ts dropDetails).
func (a *Area) dropDetails(root string, number int, closing string) {
	for _, kind := range []string{KindPR, KindPRDiff} {
		for _, t := range a.s.TabsOfKind(kind) {
			if t.ID == closing {
				continue
			}
			if r, ok := t.Content.(interface{ pr() (string, int) }); ok {
				if rr, n := r.pr(); rr == root && n == number {
					return
				}
			}
		}
	}
	delete(a.details, detailsKey(root, number))
}

// OpenPullRequest opens a pull request's tab and loads it
// (pullRequests.ts openPullRequest, editor.ts openPullRequest).
func (a *Area) OpenPullRequest(root string, number int, title string) {
	id := PRTabID(root, number)
	label := "#" + strconv.Itoa(number) + " " + title
	if t, ok := a.s.Tab(id); ok {
		if title != "" && t.Title != label {
			a.s.SetTabTitle(id, label)
		}
		a.s.OpenTab(*t)
	} else {
		if title == "" {
			label = "#" + strconv.Itoa(number)
		}
		a.s.OpenTab(shell.Tab{ID: id, Kind: KindPR, Title: label, Tip: label, Path: root, Content: newPRTab(a, root, number)})
	}
	a.LoadDetails(root, number, false, nil)
}

// OpenFile opens a changed file of a pull request side by side, next to the
// pull request's tabs (editor.ts openPullRequestDiff).
func (a *Area) OpenFile(root string, number int, path string) {
	id := DiffTabID(root, number, path)
	if t, ok := a.s.Tab(id); ok {
		a.s.OpenTab(*t)
		return
	}
	// shell.OpenTab opens after the active tab: activate the last tab of
	// this pull request first so the file lands next to its siblings.
	prID := PRTabID(root, number)
	last := ""
	for _, tid := range a.s.Tabs() {
		if tid == prID || strings.HasPrefix(tid, "prdiff:"+detailsKey(root, number)+":") {
			last = tid
		}
	}
	if last != "" && last != a.s.ActiveTab() {
		a.s.ActivateTab(last)
	}
	base := path[strings.LastIndex(path, "/")+1:]
	a.s.OpenTab(shell.Tab{ID: id, Kind: KindPRDiff, Title: "Δ " + base + " #" + strconv.Itoa(number), Tip: path, Path: root,
		Content: newDiffTab(a, root, number, path)})
}

// OpenCILog opens a run's (or job's) failed-steps log in a tab (ci.ts openCILog).
func (a *Area) OpenCILog(root string, runID, jobID int64, label string) {
	id := CILogTabID(root, runID, jobID)
	if t, ok := a.s.Tab(id); ok {
		a.s.OpenTab(*t)
		return
	}
	title := "Log: " + label
	a.s.OpenTab(shell.Tab{ID: id, Kind: KindCILog, Title: title, Tip: title, Path: root, Content: newLogTab(a, root, runID, jobID, label)})
}

// act runs a review action: marks the pull request busy, reports errors
// (a sign-in error asks to sign in), and reloads the pull request
// afterwards; done gets whether it worked (pullRequests.ts act).
func (a *Area) act(root string, number int, what string, run func() error, done func(ok bool)) {
	key := detailsKey(root, number)
	a.busy[key] = what
	finish := func(ok bool) {
		delete(a.busy, key)
		if done != nil {
			done(ok)
		}
	}
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, run() }, func(_ struct{}, err error) {
		if err != nil {
			a.reportError(err.Error())
			finish(false)
			return
		}
		a.LoadDetails(root, number, true, func() { finish(true) })
	})
}

// reportError shows a GitHub error: "not signed in" asks to sign in,
// anything else is a toast.
func (a *Area) reportError(msg string) {
	if IsSignInError(msg) {
		a.RequestSignIn()
		return
	}
	a.s.Toast(msg, shell.ToastError)
}

// RequestSignIn asks the user to sign in (accounts.ts requestGitHubSignIn).
// The web UI opens a sign-in dialog; the native window shows the Pull
// Requests panel, which offers the sign-in once GitHub says so.
func (a *Area) RequestSignIn() {
	a.s.ShowPanel(PanelID)
	a.LoadList(a.currentRoot(), true)
}

// Reply answers a review thread.
func (a *Area) Reply(root string, number int, threadID, body string, done func(bool)) {
	a.act(root, number, "reply", func() error { return a.b.Reply(root, number, threadID, body) }, done)
}

// SetResolved resolves or unresolves a review thread.
func (a *Area) SetResolved(root string, number int, threadID string, resolved bool) {
	what := "unresolve"
	if resolved {
		what = "resolve"
	}
	a.act(root, number, what, func() error { return a.b.SetResolved(root, number, threadID, resolved) }, nil)
}

// AddComment comments on a line, at once or in my pending review.
func (a *Area) AddComment(root string, number int, c gh.NewComment, done func(bool)) {
	a.act(root, number, "comment", func() error { return a.b.AddComment(root, number, c) }, done)
}

// SubmitReview submits my review; the list is reloaded since the review
// decision changed (pullRequests.ts submitReview).
func (a *Area) SubmitReview(root string, number int, event, body string, done func(bool)) {
	a.act(root, number, "submit", func() error { return a.b.SubmitReview(root, number, event, body) }, func(ok bool) {
		if ok {
			a.s.Toast(SubmitToast(event, number), shell.ToastInfo)
			if a.list.root == root {
				a.LoadList(root, true)
			}
		}
		if done != nil {
			done(ok)
		}
	})
}

// DiscardReview deletes my pending review after asking.
func (a *Area) DiscardReview(root string, number, comments int) {
	a.s.Confirm(DiscardQuestion(comments), "Discard", func(ok bool) {
		if ok {
			a.act(root, number, "discard", func() error { return a.b.DiscardReview(root, number) }, nil)
		}
	})
}

// Checkout checks the pull request's branch out after asking
// (pullRequests.ts checkoutPullRequest); the CI follows the new branch.
func (a *Area) Checkout(root string, number int, branch string) {
	n := "#" + strconv.Itoa(number)
	a.s.Confirm("Check out "+n+" ("+branch+") in this folder?", "Check Out", func(ok bool) {
		if !ok {
			return
		}
		a.act(root, number, "checkout", func() error { return a.b.Checkout(root, number) }, func(ok bool) {
			if ok {
				a.s.Toast("Checked out "+n+" ("+branch+")", shell.ToastInfo)
				a.RefreshCI()
			}
		})
	})
}
