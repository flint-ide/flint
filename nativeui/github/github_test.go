package github

import (
	"gioui.org/io/key"

	"errors"
	"flint/nativeui/agents/agentreq"
	"image"
	"slices"
	"strings"
	"testing"
	"time"

	"gioui.org/f32"
	"gioui.org/io/input"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	gh "flint/internal/github"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

const root = "/p"

func samplePR(n int, title string) gh.PullRequest {
	return gh.PullRequest{Number: n, Title: title, Author: "alice", HeadRef: "feat-" + title, BaseRef: "main", State: "OPEN",
		ReviewDecision: "REVIEW_REQUIRED", Checks: gh.CheckCounts{Success: 2}, UpdatedAt: "2026-12-14T10:00:00Z", URL: "https://github.com/acme/widgets/pull/1"}
}

func sampleDetails(n int) gh.Details {
	return gh.Details{
		Number: n, Title: "Add rate limiting", URL: "https://github.com/acme/widgets/pull/7", State: "OPEN", Author: "alice",
		BaseRef: "main", HeadRef: "rate", HeadOID: "0123456789abcdef", Additions: 12, Deletions: 3, Labels: []string{"api"},
		Body:    "Adds a **token bucket**.\n\nSee [docs](https://example.com).",
		Files:   []gh.File{{Path: "main.go", Status: "modified", Additions: 10, Deletions: 3}, {Path: "limit/bucket.go", Status: "added", Additions: 2}},
		Commits: []gh.Commit{{OID: "0123456789", Headline: "Add the bucket", Author: "alice", Date: "2026-12-13T10:00:00Z"}},
		Checks: []gh.Check{
			{Name: "test", Workflow: "CI", State: "failure", Conclusion: "FAILURE", URL: "https://github.com/acme/widgets/actions/runs/5/job/9", RunID: 5, JobID: 9},
			{Name: "lint", Workflow: "CI", State: "success", Conclusion: "SUCCESS"},
		},
		Reviews: []gh.Review{{Author: "bob", State: "CHANGES_REQUESTED", Body: "Please add tests.", SubmittedAt: "2026-12-14T09:00:00Z"}},
		Threads: []gh.Thread{
			{ID: "T1", Path: "main.go", Line: 2, Side: "RIGHT", CanReply: true, CanResolve: true,
				Comments: []gh.Comment{{ID: "C1", Author: "bob", Body: "Why **this**?", CreatedAt: "2026-12-14T09:00:00Z", URL: "https://github.com/x"}}},
			{ID: "T2", Path: "main.go", Line: 0, OriginalLine: 9, Side: "LEFT", Outdated: true, Resolved: true, ResolvedBy: "alice",
				Comments: []gh.Comment{{ID: "C2", Author: "bob", Body: "old"}}},
		},
		PendingReviewID: "R1", PendingReviewComments: 2,
	}
}

func setup(t *testing.T) (*shell.Shell, *shelltest.Host, *fakeBackend, *Area) {
	t.Helper()
	s, h := shelltest.New(t, false)
	f := newFake()
	var a *Area
	h.Do(func() {
		s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Order: 10})
		a = Install(s, f)
		a.Now = func() time.Time { return time.Date(2026, 12, 14, 12, 0, 0, 0, time.UTC) }
		s.SetWorkspace(shell.Workspace{Roots: []string{root}, Trusted: map[string]bool{root: true}})
	})
	return s, h, f, a
}

// frame lays the whole window out once, as the window would.
type frame struct {
	router input.Router
	ops    op.Ops
}

func (fr *frame) run(s *shell.Shell, size image.Point) {
	fr.ops.Reset()
	gtx := layout.Context{Ops: &fr.ops, Now: time.Now(), Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1},
		Constraints: layout.Exact(size), Source: fr.router.Source()}
	s.Layout(gtx)
	fr.router.Frame(&fr.ops)
}

func (fr *frame) click(x, y int, b pointer.Buttons) {
	p := f32.Pt(float32(x), float32(y))
	fr.router.Queue(
		pointer.Event{Kind: pointer.Move, Source: pointer.Mouse, Position: p},
		pointer.Event{Kind: pointer.Press, Source: pointer.Mouse, Buttons: b, Position: p},
		pointer.Event{Kind: pointer.Release, Source: pointer.Mouse, Position: p},
	)
}

func TestInstallRegistersPanelTabsAndCommands(t *testing.T) {
	s, h, _, _ := setup(t)
	h.Do(func() {
		if !slices.Contains(s.Panels(), PanelID) {
			t.Errorf("panels %v", s.Panels())
		}
		cmd, ok := s.Commands.Get("github.pullRequests")
		if !ok || cmd.Title != "Pull Requests…" || cmd.Category != "GitHub" {
			t.Errorf("panel command %+v", cmd)
		}
		for _, id := range []string{"github.refresh", "github.openInBrowser", "github.checkout"} {
			c, ok := s.Commands.Get(id)
			if !ok {
				t.Errorf("no %s", id)
				continue
			}
			if c.When() { // no pull request tab, panel hidden
				t.Errorf("%s available", id)
			}
		}
	})
}

func TestPanelLoadsTheListWhenShown(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() { f.items = []gh.PullRequest{samplePR(1, "alpha"), samplePR(12, "beta")} })
	h.Do(func() { s.ShowPanel(PanelID) })
	var fr frame
	h.Do(func() { fr.run(s, image.Pt(1200, 800)) })
	h.Eventually(t, func() bool { return len(a.list.items) == 2 && !a.list.loading })
	if !f.called("Check /p false") || !f.called("List /p all/open false") {
		t.Fatalf("calls %q", f.Calls())
	}
	// Filters reload; the search narrows in place.
	h.Do(func() { a.SetListFilter("mine", "merged") })
	h.Eventually(t, func() bool { return f.called("List /p mine/merged false") })
	h.Do(func() {
		a.list.query = "#1"
		if got := SearchPullRequests(a.list.items, a.list.query); len(got) != 2 {
			t.Errorf("#1 → %d", len(got))
		}
		fr.run(s, image.Pt(1200, 800))
	})
	// github.refresh forces while the panel is shown.
	h.Do(func() {
		c, _ := s.Commands.Get("github.refresh")
		if !c.When() {
			t.Error("refresh unavailable with the panel shown")
		}
		c.Run()
	})
	h.Eventually(t, func() bool { return f.called("Check /p true") && f.called("List /p mine/merged true") })
}

func TestPanelShowsSignInWhenUnauthenticated(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() {
		f.status = gh.Status{State: "unauthenticated", Message: "not signed in to GitHub"}
		f.provider = Provider{Host: "github.com"}
		f.code = SignInCode{ID: "c1", UserCode: "ABCD-1234", ExpiresIn: 900}
	})
	var fr frame
	h.Do(func() { s.ShowPanel(PanelID); fr.run(s, image.Pt(1200, 800)) })
	h.Eventually(t, func() bool { return a.list.status != nil && a.list.status.State == "unauthenticated" })
	if f.called("List") {
		t.Fatal("listed without an account")
	}
	h.Do(func() { fr.run(s, image.Pt(1200, 800)) }) // draws the sign-in, which loads the provider
	h.Eventually(t, func() bool { return a.signIn.provider != nil })
	h.Do(func() { a.StartSignIn() })
	h.Eventually(t, func() bool { return a.signIn.phase == "code" })
	h.Do(func() {
		fr.run(s, image.Pt(1200, 800))
		a.OpenSignInPage()
	})
	h.Eventually(t, func() bool { return f.called("OpenSignInPage c1") && f.called("FinishSignIn c1") })
	f.set(func() { f.status = gh.Status{State: "ok"} })
	f.finish <- nil
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Signed in to github.com as octo") })
	h.Eventually(t, func() bool { return f.called("Check /p true") && a.signIn.phase == "" })

	// Cancelling a sign-in under way.
	h.Do(func() { a.StartSignIn() })
	h.Eventually(t, func() bool { return a.signIn.phase == "code" })
	h.Do(func() { a.CancelSignIn() })
	h.Eventually(t, func() bool { return f.called("CancelSignIn c1") })

	// The GitHub CLI's token; a declined import says nothing.
	h.Do(func() { a.ImportGitHubCLI() })
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "Using the GitHub CLI's token: signed in to github.com as octo")
	})
	f.set(func() { f.cliErr = errors.New("import cancelled") })
	h.Do(func() { a.ImportGitHubCLI() })
	h.Eventually(t, func() bool { return f.count("ImportGitHubCLI") == 2 && !a.signIn.busy })
	h.Do(func() {
		if a.signIn.err != "" {
			t.Errorf("declined import shows %q", a.signIn.err)
		}
	})
}

func TestOpenPullRequestLoadsDetailsAndDrawsTheTab(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() { f.details[7] = sampleDetails(7) })
	h.Do(func() { a.OpenPullRequest(root, 7, "Add rate limiting") })
	h.Eventually(t, func() bool { d, _, _ := a.Details(root, 7); return d != nil })
	var fr frame
	h.Do(func() {
		tab, ok := s.Tab(PRTabID(root, 7))
		if !ok || tab.Title != "#7 Add rate limiting" || tab.Kind != KindPR {
			t.Fatalf("tab %+v", tab)
		}
		fr.run(s, image.Pt(1200, 900))
		pt := tab.Content.(*prTab)
		pt.checksOpen, pt.commitsOpen = true, true
		fr.run(s, image.Pt(1200, 900))
		fr.run(s, image.Pt(1200, 900))
		for _, id := range []string{"github.refresh", "github.openInBrowser", "github.checkout"} {
			if c, _ := s.Commands.Get(id); !c.When() {
				t.Errorf("%s unavailable on a pull request tab", id)
			}
		}
		c, _ := s.Commands.Get("github.openInBrowser")
		c.Run()
	})
	h.Eventually(t, func() bool { return f.called("OpenURL https://github.com/acme/widgets/pull/7") })
	// Opening again reuses the tab and the request under way.
	h.Do(func() { a.OpenPullRequest(root, 7, "Renamed") })
	h.Do(func() {
		if n := len(s.TabsOfKind(KindPR)); n != 1 {
			t.Errorf("%d tabs", n)
		}
		if tab, _ := s.Tab(PRTabID(root, 7)); tab.Title != "#7 Renamed" {
			t.Errorf("title %q", tab.Title)
		}
	})
	// A file of it opens side by side; closing the last tab forgets the data.
	f.set(func() {
		f.fileDiff = gh.FileDiff{Path: "main.go", Base: "a\nb\nc\n", Head: "a\nB\nc\nd\n", Right: []gh.LineRange{{From: 1, To: 4}}}
	})
	h.Do(func() { a.OpenFile(root, 7, "main.go") })
	h.Eventually(t, func() bool { fr.run(s, image.Pt(1200, 900)); return f.called("FileDiff /p 7 main.go") })
	h.Eventually(t, func() bool {
		fr.run(s, image.Pt(1200, 900))
		tab, ok := s.Tab(DiffTabID(root, 7, "main.go"))
		return ok && tab.Content.(*diffTab).fd != nil
	})
	h.Do(func() {
		tab, _ := s.Tab(DiffTabID(root, 7, "main.go"))
		if tab.Title != "Δ main.go #7" {
			t.Errorf("diff tab %q", tab.Title)
		}
		dt := tab.Content.(*diffTab)
		dt.line.SetText("2")
		fr.run(s, image.Pt(1200, 900))
		dt.draft = &draftLine{side: SideRight, line: 2}
		fr.run(s, image.Pt(1200, 900))
		fr.run(s, image.Pt(1200, 900))
		s.CloseTab(PRTabID(root, 7))
		if d, _, _ := a.Details(root, 7); d == nil {
			t.Error("data dropped while a file tab is open")
		}
		s.CloseTab(DiffTabID(root, 7, "main.go"))
		if d, _, _ := a.Details(root, 7); d != nil {
			t.Error("data kept after the last tab closed")
		}
	})
}

func TestReviewActions(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() { f.details[7] = sampleDetails(7) })
	h.Do(func() { a.OpenPullRequest(root, 7, "x") })
	h.Eventually(t, func() bool { d, _, _ := a.Details(root, 7); return d != nil })

	var ok bool
	h.Do(func() { a.Reply(root, 7, "T1", "done", func(r bool) { ok = r }) })
	h.Eventually(t, func() bool { return ok && a.Busy(root, 7) == "" })
	if !f.called("Reply /p 7 T1 done") || !f.called("Details /p 7 true") {
		t.Fatalf("calls %q", f.Calls())
	}
	h.Do(func() { a.SetResolved(root, 7, "T1", true) })
	h.Eventually(t, func() bool { return f.called("SetResolved /p 7 T1 true") && a.Busy(root, 7) == "" })
	ok = false
	h.Do(func() {
		a.AddComment(root, 7, gh.NewComment{Path: "main.go", Line: 2, Side: SideRight, Body: "hm", Review: true}, func(r bool) { ok = r })
	})
	h.Eventually(t, func() bool { return ok })
	if !f.called("AddComment /p 7 main.go:2 RIGHT hm review=true") {
		t.Fatalf("calls %q", f.Calls())
	}

	// Submitting toasts and reloads the list of the same root.
	h.Do(func() { a.list.root = root; a.SubmitReview(root, 7, "APPROVE", "", nil) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Approved #7") })
	h.Eventually(t, func() bool { return f.called("List /p all/open true") })

	// Discard asks first; Cancel does nothing.
	h.Do(func() { a.DiscardReview(root, 7, 2) })
	answer(t, s, h, "Discard your pending review and its 2 comments?", false)
	h.Do(func() { a.DiscardReview(root, 7, 1) })
	answer(t, s, h, "Discard your pending review and its comment?", true)
	h.Eventually(t, func() bool { return f.count("DiscardReview") == 1 })

	// Check out asks, then follows the branch's CI.
	h.Do(func() { a.Checkout(root, 7, "rate") })
	answer(t, s, h, "Check out #7 (rate) in this folder?", true)
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Checked out #7 (rate)") })

	// Errors are toasts; "not signed in" shows the panel instead.
	f.set(func() { f.actErr = errors.New("boom") })
	ok = true
	h.Do(func() { a.Reply(root, 7, "T1", "x", func(r bool) { ok = r }) })
	h.Eventually(t, func() bool { return !ok && slices.Contains(s.Toasts(), "boom") })
	f.set(func() { f.actErr = errors.New("not signed in to GitHub") })
	h.Do(func() { a.SetResolved(root, 7, "T1", false) })
	h.Eventually(t, func() bool { id, vis := s.ActivePanel(); return id == PanelID && vis })
}

// answer waits for the confirmation whose title starts like q and answers it.
func answer(t *testing.T, s *shell.Shell, h *shelltest.Host, q string, yes bool) {
	t.Helper()
	var d *shell.Dialog
	h.Eventually(t, func() bool { d = s.Dialogs.Current(); return d != nil })
	if !strings.HasPrefix(d.Title+" "+d.Message, strings.TrimSpace(q[:min(len(q), 20)])) {
		t.Errorf("asked %q / %q, want %q", d.Title, d.Message, q)
	}
	i := shell.DialogCancel
	if yes {
		i = 0
	}
	s.Dialogs.Answer(d, i)
	h.Eventually(t, func() bool { return s.Dialogs.Current() != d })
}

func TestCIFollowsTheCurrentBranch(t *testing.T) {
	s, h, f, a := setup(t)
	var polls []time.Duration
	h.Do(func() {
		a.After = func(d time.Duration, fn func()) func() { polls = append(polls, d); return func() {} }
	})
	f.set(func() {
		f.checks = gh.BranchChecks{PR: &gh.PullRequestRef{Number: 7, Title: "Add rate limiting", State: "OPEN", HeadSHA: "abc"},
			Checks: []gh.Check{{Name: "test", Workflow: "CI", State: "pending"}}, Counts: gh.CheckCounts{Pending: 1}}
	})
	h.Do(func() { a.Start() })
	h.Eventually(t, func() bool { _, _, d, _, _, _ := a.CI(); return d != nil && d.PR != nil })
	if !f.called("Branch /p") || !f.called("BranchChecks /p feature") {
		t.Fatalf("calls %q", f.Calls())
	}
	var fr frame
	h.Do(func() {
		fr.run(s, image.Pt(1200, 800))
		if len(polls) != 1 || polls[0] != 30*time.Second {
			t.Errorf("polls %v", polls)
		}
	})
	// The same checks again back off; a failure stops polling.
	h.Do(func() { a.RefreshCI() })
	h.Eventually(t, func() bool { return len(polls) == 2 })
	h.Do(func() {
		if polls[1] != 45*time.Second {
			t.Errorf("backed off to %v", polls[1])
		}
	})
	f.set(func() {
		f.checks.Checks[0].State, f.checks.Counts = "failure", gh.CheckCounts{Failure: 1}
		f.checks.Checks[0].RunID = 5
	})
	h.Do(func() { a.RefreshCI() })
	h.Eventually(t, func() bool { _, _, _, st, _, _ := a.CI(); return st == RollupFailure })
	h.Do(func() {
		if len(polls) != 2 {
			t.Errorf("polled while nothing runs: %v", polls)
		}
		s.ShowPanel(PanelID)
		fr.run(s, image.Pt(1200, 800)) // the banner with Log and Rerun
	})
	// Rerun asks in Go; a declined rerun says nothing.
	f.set(func() { f.rerunErr = errors.New("re-run cancelled") })
	h.Do(func() { a.RerunFailed(root, 5, "CI") })
	h.Eventually(t, func() bool { return f.called("RerunFailed /p 5") })
	f.set(func() { f.rerunErr = nil })
	h.Do(func() { a.RerunFailed(root, 5, "CI") })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Re-running the failed jobs of CI") })
	if slices.ContainsFunc(s.Toasts(), func(m string) bool { return strings.Contains(m, "cancelled") }) {
		t.Error("a declined rerun was reported")
	}
	// The log opens in a tab; its references open files.
	f.set(func() {
		f.log = CILog{Text: "── test › Run ──\nmain.go:3:1: undefined: x\nok", Files: map[string]string{"main.go": "main.go"}}
	})
	var opened []files.OpenFileRequest
	shell.Subscribe(s.Bus, func(r files.OpenFileRequest) { opened = append(opened, r) })
	h.Do(func() { a.OpenCILog(root, 5, 9, "CI / test") })
	h.Eventually(t, func() bool { return f.called("CILog /p 5 9") })
	h.Eventually(t, func() bool {
		tab, ok := s.Tab(CILogTabID(root, 5, 9))
		return ok && tab.Content.(*logTab).log != nil
	})
	h.Do(func() {
		tab, _ := s.Tab(CILogTabID(root, 5, 9))
		if tab.Title != "Log: CI / test" {
			t.Errorf("log tab %q", tab.Title)
		}
		fr.run(s, image.Pt(1200, 800))
		lt := tab.Content.(*logTab)
		lt.open(FindPathLinks(lt.lines[1])[0])
		lt.open(PathLink{Path: "other.go"})
	})
	h.Eventually(t, func() bool { return len(opened) == 1 })
	if opened[0] != (files.OpenFileRequest{Path: "/p/main.go", Line: 3}) {
		t.Errorf("opened %+v", opened)
	}
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "other.go is not in this workspace") })

	// Without an account the status bar offers the sign-in.
	f.set(func() { f.checksErr = errors.New("not signed in to GitHub") })
	h.Do(func() { a.forgetCI(); a.followCurrent() })
	h.Eventually(t, func() bool { _, _, _, _, err, ok := a.CI(); return ok && IsSignInError(err) })
}

func TestWorkspaceChangeClosesTabsOfRemovedFolders(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() { f.details[7] = sampleDetails(7) })
	h.Do(func() {
		a.OpenPullRequest(root, 7, "x")
		a.OpenCILog(root, 5, 0, "CI")
		if len(s.TabsOfKind(KindPR))+len(s.TabsOfKind(KindCILog)) != 2 {
			t.Error("tabs not open")
		}
		s.SetWorkspace(shell.Workspace{Roots: []string{"/q"}})
	})
	h.Eventually(t, func() bool { return len(s.TabsOfKind(KindPR))+len(s.TabsOfKind(KindCILog)) == 0 })
}

func TestRowMenu(t *testing.T) {
	s, h, f, a := setup(t)
	pr := samplePR(3, "gamma")
	h.Do(func() {
		items := a.rowMenu(root, pr)
		var labels []string
		for _, it := range items {
			labels = append(labels, it.Label)
		}
		want := []string{"Open #3", "", "✦ Review with Agent", "✦ Address Review Comments", "", "Check Out", "Open on GitHub", "", "Copy Link", "Copy Number"}
		if !slices.Equal(labels, want) {
			t.Errorf("menu %q", labels)
		}
		items[len(items)-1].Run()
		items[6].Run()
		if items[2].Hint != "Alt-click sends" || items[2].RunMods == nil || items[3].RunMods == nil {
			t.Errorf("agent items: %+v %+v", items[2], items[3])
		}
	})
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Copied #3") && f.called("OpenURL "+pr.URL) })
	// ⌥ on "Review with Agent" sends the request right away.
	var asks []agentreq.AskRequest
	h.Do(func() {
		shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) })
		a.rowMenu(root, pr)[2].RunMods(key.ModAlt)
		a.rowMenu(root, pr)[2].RunMods(0)
	})
	h.Eventually(t, func() bool { return len(asks) == 2 })
	if !asks[0].Send || asks[1].Send {
		t.Errorf("sends: %v %v", asks[0].Send, asks[1].Send)
	}
}

func TestPanelRowClicks(t *testing.T) {
	s, h, f, a := setup(t)
	f.set(func() { f.items = []gh.PullRequest{samplePR(1, "alpha")}; f.details[1] = sampleDetails(1) })
	var fr frame
	h.Do(func() { s.ShowPanel(PanelID); fr.run(s, image.Pt(1200, 800)) })
	h.Eventually(t, func() bool { return len(a.list.items) == 1 })
	// Find the row: draw until it is there, then click below the header.
	h.Do(func() { fr.run(s, image.Pt(1200, 800)); fr.run(s, image.Pt(1200, 800)) })
	clicked := false
	for y := 60; y < 300 && !clicked; y += 6 {
		h.Do(func() {
			fr.click(120, y, pointer.ButtonPrimary)
			fr.run(s, image.Pt(1200, 800))
			fr.run(s, image.Pt(1200, 800))
			_, clicked = s.Tab(PRTabID(root, 1))
		})
	}
	if !clicked {
		t.Fatal("clicking the list opened no pull request")
	}
}
