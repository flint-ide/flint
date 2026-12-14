// Command demo draws the GitHub area of the native window on a fake
// backend, for looking at it by hand and for screenshots: a sandbox without a
// GitHub account can't show the real panel with data. Nothing here talks to
// GitHub; the pull requests, checks and threads are made up.
//
//	demo [panel|pr|diff|log|signin]
package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"sync"
	"time"

	"gioui.org/app"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/accounts"
	gh "flint/internal/github"
	nativegh "flint/nativeui/github"
	"flint/nativeui/shell"
	"flint/nativeui/theme"
)

const root = "/home/demo/acme-widgets"

func main() {
	view := "pr"
	if len(os.Args) > 1 {
		view = os.Args[1]
	}
	go func() {
		if err := run(view); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		os.Exit(0)
	}()
	app.Main()
}

// host is the shell's Host on a Gio window.
type host struct {
	mu    sync.Mutex
	posts []func()
	w     *app.Window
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

func run(view string) error {
	w := new(app.Window)
	w.Option(app.Title("Flint GitHub area (demo, fake data)"), app.Size(unit.Dp(1400), unit.Dp(900)))
	h := &host{w: w}
	th := theme.Default(true)
	th.UIFont = []string{"Go"}
	s := shell.New(shell.Options{Host: h, Theme: th})
	s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Icon: "files", Order: 10})
	b := &fake{signedIn: view != "signin"}
	a := nativegh.Install(s, b)
	s.SetWorkspace(shell.Workspace{Roots: []string{root}, Trusted: map[string]bool{root: true}})
	a.Start()
	s.ShowPanel(nativegh.PanelID)
	switch view {
	case "pr":
		a.OpenPullRequest(root, 42, "Add a token bucket rate limiter")
	case "diff":
		a.OpenPullRequest(root, 42, "Add a token bucket rate limiter")
		a.OpenFile(root, 42, "internal/limit/bucket.go")
	case "log":
		a.OpenCILog(root, 9001, 77, "CI / test (ubuntu)")
	}
	var ops op.Ops
	for {
		switch e := w.Event().(type) {
		case app.DestroyEvent:
			return e.Err
		case app.FrameEvent:
			for _, f := range h.take() {
				f()
			}
			gtx := app.NewContext(&ops, e)
			s.Layout(gtx)
			e.Frame(gtx.Ops)
		}
	}
}

// fake is a GitHub with one repository and a few pull requests.
type fake struct {
	mu       sync.Mutex
	signedIn bool
}

func ago(d time.Duration) string { return time.Now().Add(-d).UTC().Format(time.RFC3339) }

func (f *fake) Check(dir string, force bool) gh.Status {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.signedIn {
		return gh.Status{State: "unauthenticated", Message: "not signed in to GitHub", Host: "github.com"}
	}
	return gh.Status{State: "ok", Host: "github.com", Repo: gh.Repo{Owner: "acme", Name: "widgets", NameWithOwner: "acme/widgets", URL: "https://github.com/acme/widgets"}}
}

func (f *fake) List(dir string, filter gh.ListFilter, force bool) ([]gh.PullRequest, error) {
	time.Sleep(150 * time.Millisecond)
	return []gh.PullRequest{
		{Number: 42, Title: "Add a token bucket rate limiter", Author: "alice", HeadRef: "rate-limit", BaseRef: "main", State: "OPEN",
			ReviewDecision: "CHANGES_REQUESTED", Checks: gh.CheckCounts{Failure: 1, Success: 3}, UpdatedAt: ago(2 * time.Hour)},
		{Number: 41, Title: "Docs: explain the retry budget", Author: "bob", HeadRef: "docs-retry", BaseRef: "main", State: "OPEN",
			ReviewDecision: "APPROVED", Checks: gh.CheckCounts{Success: 4}, UpdatedAt: ago(5 * time.Hour)},
		{Number: 39, Title: "Bump the HTTP client to v2", Author: "dependabot", HeadRef: "deps/http-v2", BaseRef: "main", State: "OPEN",
			ReviewDecision: "REVIEW_REQUIRED", Checks: gh.CheckCounts{Pending: 2, Success: 1}, UpdatedAt: ago(26 * time.Hour)},
		{Number: 37, Title: "WIP: streaming exports", Author: "carol", HeadRef: "stream-export", BaseRef: "main", State: "OPEN", Draft: true,
			UpdatedAt: ago(4 * 24 * time.Hour)},
	}, nil
}

func (f *fake) Details(dir string, number int, force bool) (gh.Details, error) {
	time.Sleep(200 * time.Millisecond)
	if number != 42 {
		return gh.Details{}, errors.New("pull request not in the demo")
	}
	return gh.Details{
		Number: 42, Title: "Add a token bucket rate limiter", URL: "https://github.com/acme/widgets/pull/42", State: "OPEN",
		Author: "alice", BaseRef: "main", HeadRef: "rate-limit", HeadOID: "9f3c2a17d0b44e21", ReviewDecision: "CHANGES_REQUESTED",
		UpdatedAt: ago(2 * time.Hour), Additions: 86, Deletions: 12, Labels: []string{"api", "performance"},
		Body: "Adds a **token bucket** in front of the public API, so a client that loops can't starve the others.\n\n" +
			"- `limit.Bucket` refills at `rate` tokens per second, up to `burst`\n- the middleware answers `429` with `Retry-After`\n\n" +
			"Closes #31. See [the design note](https://example.com/rate-limits).",
		Files: []gh.File{
			{Path: "internal/limit/bucket.go", Status: "added", Additions: 54},
			{Path: "internal/api/middleware.go", Status: "modified", Additions: 27, Deletions: 9},
			{Path: "README.md", Status: "modified", Additions: 5, Deletions: 3},
		},
		Commits: []gh.Commit{
			{OID: "1a2b3c4d5e", Headline: "limit: add a token bucket", Author: "alice", Date: ago(30 * time.Hour)},
			{OID: "9f3c2a17d0", Headline: "api: answer 429 with Retry-After", Author: "alice", Date: ago(3 * time.Hour)},
		},
		Checks: []gh.Check{
			{Name: "test (ubuntu)", Workflow: "CI", State: "failure", Conclusion: "FAILURE", URL: "https://github.com/acme/widgets/actions/runs/9001/job/77", RunID: 9001, JobID: 77},
			{Name: "lint", Workflow: "CI", State: "success", Conclusion: "SUCCESS", URL: "https://github.com/acme/widgets/actions/runs/9001/job/78", RunID: 9001, JobID: 78},
			{Name: "build", Workflow: "CI", State: "success", Conclusion: "SUCCESS"},
			{Name: "codecov/patch", State: "success", Conclusion: "SUCCESS"},
		},
		Reviews: []gh.Review{
			{Author: "bob", State: "CHANGES_REQUESTED", Body: "The bucket isn't safe for concurrent use yet, see the comment on `Take`.", SubmittedAt: ago(90 * time.Minute)},
			{Author: "carol", State: "APPROVED", SubmittedAt: ago(4 * time.Hour)},
		},
		Threads: []gh.Thread{
			{ID: "T1", Path: "internal/limit/bucket.go", Line: 21, Side: "RIGHT", CanReply: true, CanResolve: true,
				Comments: []gh.Comment{
					{ID: "C1", Author: "bob", Body: "`Take` reads and writes `tokens` without the lock. Two requests can both get the last token.", CreatedAt: ago(90 * time.Minute), URL: "https://github.com/acme/widgets/pull/42#discussion_r1"},
					{ID: "C2", Author: "alice", Body: "Good catch, I'll take `mu` here.", CreatedAt: ago(70 * time.Minute), URL: "https://github.com/acme/widgets/pull/42#discussion_r2"},
				}},
			{ID: "T2", Path: "internal/limit/bucket.go", Line: 8, Side: "RIGHT", Resolved: true, ResolvedBy: "alice", CanUnresolve: true, CanReply: true,
				Comments: []gh.Comment{{ID: "C3", Author: "carol", Body: "Nit: name it `burst` like the docs.", CreatedAt: ago(5 * time.Hour)}}},
			{ID: "T3", Path: "internal/limit/bucket.go", Line: 0, OriginalLine: 30, Side: "RIGHT", Outdated: true, CanReply: true, CanResolve: true,
				Comments: []gh.Comment{{ID: "C4", Author: "bob", Body: "Is `time.Now` mockable here?", CreatedAt: ago(28 * time.Hour)}}},
		},
		PendingReviewID: "PRR_1", PendingReviewComments: 1,
		Repo: gh.Repo{NameWithOwner: "acme/widgets", URL: "https://github.com/acme/widgets"},
	}, nil
}

const bucketBase = ""

const bucketHead = `package limit

import (
	"sync"
	"time"
)

// Bucket is a token bucket: rate tokens a second, up to burst.
type Bucket struct {
	mu     sync.Mutex
	rate   float64
	burst  float64
	tokens float64
	last   time.Time
}

// New returns a full bucket.
func New(rate, burst float64) *Bucket {
	return &Bucket{rate: rate, burst: burst, tokens: burst, last: time.Now()}
}

// Take takes a token, reporting whether one was there.
func (b *Bucket) Take() bool {
	now := time.Now()
	b.tokens = min(b.burst, b.tokens+now.Sub(b.last).Seconds()*b.rate)
	b.last = now
	if b.tokens < 1 {
		return false
	}
	b.tokens--
	return true
}
`

func (f *fake) FileDiff(dir string, number int, path string) (gh.FileDiff, error) {
	time.Sleep(100 * time.Millisecond)
	return gh.FileDiff{Path: path, Status: "added", Base: bucketBase, Head: bucketHead, Right: []gh.LineRange{{From: 1, To: 34}}}, nil
}

func (f *fake) Reply(string, int, string, string) error        { return nil }
func (f *fake) SetResolved(string, int, string, bool) error    { return nil }
func (f *fake) AddComment(string, int, gh.NewComment) error    { return nil }
func (f *fake) SubmitReview(string, int, string, string) error { return nil }
func (f *fake) DiscardReview(string, int) error                { return nil }
func (f *fake) Checkout(string, int) error                     { return nil }
func (f *fake) RerunFailed(string, int64) error                { return errors.New("re-run cancelled") }
func (f *fake) Branch(string) (string, error)                  { return "rate-limit", nil }
func (f *fake) CIPollSeconds() int                             { return 30 }
func (f *fake) OpenURL(string) error                           { return nil }
func (f *fake) CIFailure(string, int64, []int64) (nativegh.CIReport, error) {
	return nativegh.CIReport{}, errors.New("no CI logs in the demo")
}
func (f *fake) ReviewDraft(string, int, string) (nativegh.ReviewDraft, error) {
	return nativegh.ReviewDraft{}, nil
}
func (f *fake) OpenSignInPage(string) error { return nil }
func (f *fake) CancelSignIn(string)         {}
func (f *fake) ImportGitHubCLI() (accounts.Account, error) {
	return accounts.Account{}, errors.New("cancelled")
}
func (f *fake) GitHubProvider() (nativegh.Provider, error) {
	return nativegh.Provider{Host: "github.com"}, nil
}
func (f *fake) StartSignIn() (nativegh.SignInCode, error) {
	return nativegh.SignInCode{ID: "c", UserCode: "WDJB-MJHT", ExpiresIn: 900}, nil
}
func (f *fake) FinishSignIn(ctx context.Context, _ string) (accounts.Account, error) {
	<-ctx.Done()
	return accounts.Account{}, errors.New("sign-in cancelled")
}

func (f *fake) BranchChecks(dir, branch string) (gh.BranchChecks, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if !f.signedIn {
		return gh.BranchChecks{}, errors.New("not signed in to GitHub")
	}
	return gh.BranchChecks{
		PR: &gh.PullRequestRef{Number: 42, Title: "Add a token bucket rate limiter", State: "OPEN", HeadRef: "rate-limit", HeadSHA: "9f3c2a1"},
		Checks: []gh.Check{
			{Name: "test (ubuntu)", Workflow: "CI", State: "failure", RunID: 9001, JobID: 77},
			{Name: "lint", Workflow: "CI", State: "success"},
		},
		Counts: gh.CheckCounts{Failure: 1, Success: 1},
	}, nil
}

func (f *fake) CILog(dir string, runID, jobID int64) (nativegh.CILog, error) {
	text := "── test (ubuntu) › Run go test ./... ──\n" +
		"go: downloading golang.org/x/sync v0.10.0\n" +
		"ok  \tgithub.com/acme/widgets/internal/api\t0.412s\n" +
		"--- FAIL: TestBucketConcurrent (0.03s)\n" +
		"    internal/limit/bucket_test.go:41: took 101 tokens from a bucket of 100\n" +
		"WARNING: DATA RACE\n" +
		"Write at 0x00c000126018 by goroutine 9:\n" +
		"  github.com/acme/widgets/internal/limit.(*Bucket).Take()\n" +
		"      internal/limit/bucket.go:25 +0x8c\n" +
		"FAIL\tgithub.com/acme/widgets/internal/limit\t0.051s\n" +
		"FAIL\n" +
		"Error: Process completed with exit code 1."
	return nativegh.CILog{Text: text, Files: map[string]string{
		"internal/limit/bucket_test.go": "internal/limit/bucket_test.go",
		"internal/limit/bucket.go":      "internal/limit/bucket.go",
	}}, nil
}

var _ nativegh.Backend = (*fake)(nil)
