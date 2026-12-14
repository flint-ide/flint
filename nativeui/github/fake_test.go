package github

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"

	"flint/internal/accounts"
	gh "flint/internal/github"
)

// fakeBackend records the calls the area makes and answers from its fields.
type fakeBackend struct {
	mu    sync.Mutex
	calls []string

	status     gh.Status
	items      []gh.PullRequest
	listErr    error
	details    map[int]gh.Details
	detailsErr error
	fileDiff   gh.FileDiff
	actErr     error // Reply, SetResolved, AddComment, SubmitReview, DiscardReview, Checkout
	branch     string
	checks     gh.BranchChecks
	checksErr  error
	log        CILog
	rerunErr   error
	poll       int
	provider   Provider
	code       SignInCode
	finish     chan error // FinishSignIn waits for it
	cliErr     error
	draft      ReviewDraft
	draftErr   error
	reports    map[int64]CIReport // CIFailure, by run
	failureErr error
}

func newFake() *fakeBackend {
	return &fakeBackend{
		status:  gh.Status{State: "ok", Repo: gh.Repo{NameWithOwner: "acme/widgets", URL: "https://github.com/acme/widgets"}},
		details: map[int]gh.Details{},
		branch:  "feature",
		poll:    30,
		finish:  make(chan error, 1),
	}
}

func (f *fakeBackend) rec(format string, args ...any) {
	f.mu.Lock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
	f.mu.Unlock()
}

// called reports whether a call starting with prefix was made.
func (f *fakeBackend) called(prefix string) bool { return f.count(prefix) > 0 }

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

func (f *fakeBackend) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeBackend) set(fn func()) {
	f.mu.Lock()
	fn()
	f.mu.Unlock()
}

func (f *fakeBackend) Check(dir string, force bool) gh.Status {
	f.rec("Check %s %v", dir, force)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.status
}

func (f *fakeBackend) List(dir string, filter gh.ListFilter, force bool) ([]gh.PullRequest, error) {
	f.rec("List %s %s/%s %v", dir, filter.Who, filter.State, force)
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.items), f.listErr
}

func (f *fakeBackend) Details(dir string, number int, force bool) (gh.Details, error) {
	f.rec("Details %s %d %v", dir, number, force)
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.detailsErr != nil {
		return gh.Details{}, f.detailsErr
	}
	d, ok := f.details[number]
	if !ok {
		return gh.Details{}, errors.New("no such pull request")
	}
	return d, nil
}

func (f *fakeBackend) FileDiff(dir string, number int, path string) (gh.FileDiff, error) {
	f.rec("FileDiff %s %d %s", dir, number, path)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.fileDiff, nil
}

func (f *fakeBackend) act(format string, args ...any) error {
	f.rec(format, args...)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.actErr
}

func (f *fakeBackend) Reply(dir string, number int, threadID, body string) error {
	return f.act("Reply %s %d %s %s", dir, number, threadID, body)
}
func (f *fakeBackend) SetResolved(dir string, number int, threadID string, resolved bool) error {
	return f.act("SetResolved %s %d %s %v", dir, number, threadID, resolved)
}
func (f *fakeBackend) AddComment(dir string, number int, c gh.NewComment) error {
	return f.act("AddComment %s %d %s:%d %s %s review=%v", dir, number, c.Path, c.Line, c.Side, c.Body, c.Review)
}
func (f *fakeBackend) SubmitReview(dir string, number int, event, body string) error {
	return f.act("SubmitReview %s %d %s %s", dir, number, event, body)
}
func (f *fakeBackend) DiscardReview(dir string, number int) error {
	return f.act("DiscardReview %s %d", dir, number)
}
func (f *fakeBackend) Checkout(dir string, number int) error {
	return f.act("Checkout %s %d", dir, number)
}

func (f *fakeBackend) BranchChecks(dir, branch string) (gh.BranchChecks, error) {
	f.rec("BranchChecks %s %s", dir, branch)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.checks, f.checksErr
}

func (f *fakeBackend) CILog(dir string, runID, jobID int64) (CILog, error) {
	f.rec("CILog %s %d %d", dir, runID, jobID)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.log, nil
}

func (f *fakeBackend) CIFailure(dir string, runID int64, jobIDs []int64) (CIReport, error) {
	f.rec("CIFailure %s %d %v", dir, runID, jobIDs)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reports[runID], f.failureErr
}

func (f *fakeBackend) RerunFailed(dir string, runID int64) error {
	f.rec("RerunFailed %s %d", dir, runID)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rerunErr
}

func (f *fakeBackend) Branch(dir string) (string, error) {
	f.rec("Branch %s", dir)
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.branch, nil
}

func (f *fakeBackend) CIPollSeconds() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.poll
}

func (f *fakeBackend) GitHubProvider() (Provider, error) {
	f.rec("GitHubProvider")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.provider, nil
}

func (f *fakeBackend) StartSignIn() (SignInCode, error) {
	f.rec("StartSignIn")
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.code, nil
}

func (f *fakeBackend) OpenSignInPage(id string) error {
	f.rec("OpenSignInPage %s", id)
	return nil
}

func (f *fakeBackend) FinishSignIn(ctx context.Context, id string) (accounts.Account, error) {
	f.rec("FinishSignIn %s", id)
	select {
	case err := <-f.finish:
		if err != nil {
			return accounts.Account{}, err
		}
		return accounts.Account{Host: "github.com", Login: "octo"}, nil
	case <-ctx.Done():
		return accounts.Account{}, errors.New("sign-in cancelled")
	}
}

func (f *fakeBackend) CancelSignIn(id string) { f.rec("CancelSignIn %s", id) }

func (f *fakeBackend) ImportGitHubCLI() (accounts.Account, error) {
	f.rec("ImportGitHubCLI")
	f.mu.Lock()
	defer f.mu.Unlock()
	return accounts.Account{Host: "github.com", Login: "octo"}, f.cliErr
}

func (f *fakeBackend) ReviewDraft(dir string, number int, thread string) (ReviewDraft, error) {
	f.rec("ReviewDraft %s %d %s", dir, number, thread)
	return f.draft, f.draftErr
}

func (f *fakeBackend) OpenURL(url string) error {
	f.rec("OpenURL %s", url)
	return nil
}

var _ Backend = (*fakeBackend)(nil)
