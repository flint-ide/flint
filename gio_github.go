//go:build gio && !headless

package main

import (
	"context"
	"errors"

	"flint/internal/accounts"
	gh "flint/internal/github"
	nativegh "flint/nativeui/github"
)

// The GitHub area (nativeui/github): pull requests, their review, the
// current branch's CI and signing in to GitHub, on GitHubAPI, GitAPI's
// status and AccountsAPI. It takes no events of its own: accounts:changed
// and git:changed belong to the settings and git areas.

func init() {
	registerGioArea(gioArea{name: "github", order: nativegh.PanelOrder, install: func(env *gioAreaEnv) func() {
		api, ok := gioService[*GitHubAPI](env)
		if !ok {
			return nil
		}
		acc, _ := gioService[*AccountsAPI](env)
		a := nativegh.Install(env.shell, gioGitHub{api: api, accounts: acc, app: env.host.app})
		return a.Start
	}})
}

// gioGitHub is nativegh.Backend on the bound APIs.
type gioGitHub struct {
	api      *GitHubAPI
	accounts *AccountsAPI // nil when the accounts service is off
	app      *App
}

var errNoAccounts = errors.New("accounts are not available")

func (g gioGitHub) Check(dir string, force bool) gh.Status { return g.api.Check(dir, force) }
func (g gioGitHub) List(dir string, f gh.ListFilter, force bool) ([]gh.PullRequest, error) {
	return g.api.List(dir, f, force)
}
func (g gioGitHub) Details(dir string, number int, force bool) (gh.Details, error) {
	return g.api.Details(dir, number, force)
}
func (g gioGitHub) FileDiff(dir string, number int, path string) (gh.FileDiff, error) {
	return g.api.FileDiff(dir, number, path)
}
func (g gioGitHub) Reply(dir string, number int, threadID, body string) error {
	return g.api.Reply(dir, number, threadID, body)
}
func (g gioGitHub) SetResolved(dir string, number int, threadID string, resolved bool) error {
	return g.api.SetResolved(dir, number, threadID, resolved)
}
func (g gioGitHub) AddComment(dir string, number int, c gh.NewComment) error {
	return g.api.AddComment(dir, number, c)
}
func (g gioGitHub) SubmitReview(dir string, number int, event, body string) error {
	return g.api.SubmitReview(dir, number, event, body)
}
func (g gioGitHub) DiscardReview(dir string, number int) error {
	return g.api.DiscardReview(dir, number)
}
func (g gioGitHub) Checkout(dir string, number int) error { return g.api.Checkout(dir, number) }
func (g gioGitHub) BranchChecks(dir, branch string) (gh.BranchChecks, error) {
	return g.api.BranchChecks(dir, branch)
}
func (g gioGitHub) CILog(dir string, runID, jobID int64) (nativegh.CILog, error) {
	l, err := g.api.CILog(dir, runID, jobID)
	return nativegh.CILog{Text: l.Text, Files: l.Files, Truncated: l.Truncated}, err
}
func (g gioGitHub) RerunFailed(dir string, runID int64) error { return g.api.RerunFailed(dir, runID) }

func (g gioGitHub) CIFailure(dir string, runID int64, jobIDs []int64) (nativegh.CIReport, error) {
	r, err := g.api.CIFailure(dir, runID, jobIDs)
	out := nativegh.CIReport{RunID: r.RunID, Workflow: r.Workflow, Title: r.Title, URL: r.URL, Branch: r.Branch, SHA: r.SHA,
		Attempt: r.Attempt, More: r.More}
	for _, j := range r.Jobs {
		job := nativegh.CIJob{Name: j.Name, URL: j.URL, Step: j.Step, StepNumber: j.StepNumber, Lines: j.Lines, Omitted: j.Omitted,
			NoLog: j.NoLog, LogCut: j.LogCut}
		for _, f := range j.Files {
			job.Files = append(job.Files, nativegh.CIFileRef{Text: f.Text, Path: f.Path, Line: f.Line, Column: f.Column})
		}
		out.Jobs = append(out.Jobs, job)
	}
	return out, err
}

func (g gioGitHub) Branch(dir string) (string, error) {
	st, err := g.api.git.Status(dir)
	return st.Branch, err
}
func (g gioGitHub) CIPollSeconds() int { return g.app.currentSettings().CI.PollSeconds }

func (g gioGitHub) GitHubProvider() (nativegh.Provider, error) {
	if g.accounts == nil {
		return nativegh.Provider{}, errNoAccounts
	}
	for _, p := range g.accounts.Providers() {
		if p.ID == gh.ProviderID {
			return nativegh.Provider{Host: p.Host, SignIn: p.SignIn, Account: p.Account}, nil
		}
	}
	return nativegh.Provider{}, errUnknownProvr
}
func (g gioGitHub) StartSignIn() (nativegh.SignInCode, error) {
	if g.accounts == nil {
		return nativegh.SignInCode{}, errNoAccounts
	}
	c, err := g.accounts.StartSignIn(gh.ProviderID)
	return nativegh.SignInCode{ID: c.ID, UserCode: c.UserCode, ExpiresIn: c.ExpiresIn}, err
}
func (g gioGitHub) OpenSignInPage(id string) error {
	if g.accounts == nil {
		return errNoAccounts
	}
	return g.accounts.OpenSignInPage(id)
}
func (g gioGitHub) FinishSignIn(ctx context.Context, id string) (accounts.Account, error) {
	if g.accounts == nil {
		return accounts.Account{}, errNoAccounts
	}
	return g.accounts.FinishSignIn(ctx, id)
}
func (g gioGitHub) CancelSignIn(id string) {
	if g.accounts != nil {
		g.accounts.CancelSignIn(id)
	}
}
func (g gioGitHub) ImportGitHubCLI() (accounts.Account, error) {
	if g.accounts == nil {
		return accounts.Account{}, errNoAccounts
	}
	return g.accounts.ImportGitHubCLI()
}

func (g gioGitHub) OpenURL(link string) error { return g.app.openURL(link) }

func (g gioGitHub) ReviewDraft(dir string, number int, threadID string) (nativegh.ReviewDraft, error) {
	d, err := g.api.ReviewDraft(dir, number, threadID)
	return nativegh.ReviewDraft{Prompt: d.Prompt, Number: d.Number, Threads: d.Threads, LeftOut: d.LeftOut,
		HeadBranch: d.HeadBranch, Branch: d.Branch, OnBranch: d.OnBranch, Open: d.Open}, err
}

var _ nativegh.Backend = gioGitHub{}
