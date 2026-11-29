package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/feature"
	"flint/internal/github"
)

// prHub is what CreatePullRequests asks of GitHub: github.Client's.
type prHub interface {
	prCreator
	CommentIssue(ctx context.Context, owner, name string, number int, body string) error
}

// hub is the GitHub client of CreatePullRequests (nil: none).
func (a *App) hub() prHub {
	switch {
	case a.prHub != nil:
		return a.prHub
	case a.github != nil:
		return a.github
	}
	return nil
}

// maxPRTitle bounds the title of the pull requests of CreatePullRequests.
const maxPRTitle = 200

// prPlan is one task of CreatePullRequests: what it would push.
type prPlan struct {
	task  agenttask.Task
	ahead int
	// done is set for a task that has a pull request already or nothing to
	// offer.
	res *feature.PullRequestResult
}

// CreatePullRequests is TaskAPI.CreatePullRequest for the tasks of one joint
// group (a workflow run across several repositories): one native question
// for all of them, then each branch pushed and its pull request opened in
// turn, then one comment on each linking the others. A pull request cannot
// be taken back, so a failure in one repository does not stop the others.
func (h featureHost) CreatePullRequests(ctx context.Context, ids []string, title string) ([]feature.PullRequestResult, error) {
	a := h.a
	title = strings.TrimSpace(title)
	if title == "" || len(title) > maxPRTitle || strings.ContainsAny(title, "\r\n") {
		return nil, errors.New("a pull request needs a one-line title")
	}
	if len(ids) < 2 || len(ids) > agenttask.MaxJoint {
		return nil, fmt.Errorf("pull requests for 2 to %d agent tasks at once", agenttask.MaxJoint)
	}
	var plans []*prPlan
	joint := ""
	for _, id := range ids {
		task, err := a.stepTask(id)
		if err != nil {
			return nil, err
		}
		if task.Joint == "" || joint != "" && task.Joint != joint {
			return nil, errors.New("the agent tasks are not one joint group")
		}
		joint = task.Joint
		plans = append(plans, &prPlan{task: task})
	}
	hub := a.hub()
	if hub == nil {
		return nil, errors.New("GitHub is not available")
	}
	api := &TaskAPI{app: a, git: &GitAPI{app: a}, pr: hub}
	var out []feature.PullRequestResult
	var todo []*prPlan
	for _, p := range plans {
		t := p.task
		switch {
		case t.PullRequest != "":
			p.res = &feature.PullRequestResult{Task: t.ID, URL: t.PullRequest}
		case !isDir(t.Worktree):
			p.res = &feature.PullRequestResult{Task: t.ID, Skipped: true, Error: "its worktree is gone"}
		default:
			wr, err := api.git.repo(ctx, t.Worktree)
			if err == nil {
				p.ahead, err = wr.Ahead(ctx, t.Base, t.Branch)
			}
			switch {
			case err != nil:
				p.res = &feature.PullRequestResult{Task: t.ID, Skipped: true, Error: err.Error()}
			case p.ahead == 0:
				p.res = &feature.PullRequestResult{Task: t.ID, Skipped: true, Error: "no commits beyond " + t.Base}
			default:
				todo = append(todo, p)
			}
		}
	}
	if len(todo) == 0 {
		return nil, errors.New("no repository has commits beyond its base without a pull request")
	}
	var msg strings.Builder
	fmt.Fprintf(&msg, "Flint will push %d branches and open a pull request for each on GitHub, titled:\n\n%s\n\n", len(todo), title)
	for _, p := range todo {
		fmt.Fprintf(&msg, "- %s: push %s (%d commit(s)) into %s\n", filepath.Base(p.task.Checkout), p.task.Branch, p.ahead, p.task.Base)
	}
	for _, p := range plans {
		if p.res != nil {
			note := p.res.Error
			if p.res.URL != "" {
				note = "already has " + p.res.URL
			}
			fmt.Fprintf(&msg, "- %s: left out (%s)\n", filepath.Base(p.task.Checkout), note)
		}
	}
	msg.WriteString("\nEach description is the task's text with a note that the pull requests belong together, and each pull request gets a comment linking the others. Uncommitted changes are not included.")
	if !a.askUser(fmt.Sprintf("Create %d pull requests?", len(todo)), msg.String(), "Push and Create") {
		return nil, errPRDeclined
	}
	created := map[string]bool{}
	for _, p := range todo {
		t := p.task
		url, err := h.createOne(ctx, api, t, title, len(plans))
		if err != nil {
			p.res = &feature.PullRequestResult{Task: t.ID, Error: err.Error()}
			continue
		}
		p.res = &feature.PullRequestResult{Task: t.ID, URL: url}
		created[url] = true
	}
	a.tasksChanged()
	var links []string
	for _, p := range plans {
		out = append(out, *p.res)
		if p.res.URL != "" {
			links = append(links, p.res.URL)
		}
	}
	h.linkPullRequests(ctx, hub, links, created)
	return out, nil
}

// createOne pushes task's branch and opens its pull request, and keeps the
// URL with the task.
func (h featureHost) createOne(ctx context.Context, api *TaskAPI, t agenttask.Task, title string, n int) (string, error) {
	wr, err := api.git.repo(ctx, t.Worktree)
	if err != nil {
		return "", err
	}
	remote, err := wr.PushRemote(ctx)
	if err != nil {
		return "", err
	}
	if err := wr.PushBranch(ctx, t.Branch); err != nil {
		return "", err
	}
	body := t.Prompt + fmt.Sprintf("\n\n---\nPart of one change across %d repositories (a Flint workflow run). The other pull requests are linked in the comments.", n)
	url, err := api.pr.CreatePullRequest(ctx, t.Worktree, github.NewPullRequest{
		Base: t.Base, Head: t.Branch, Title: title, Body: body, HeadRemote: remote,
	})
	if err != nil {
		return "", err
	}
	if err := h.a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		return s.Update(t.ID, func(x agenttask.Task) agenttask.Task { x.PullRequest = url; return x }), nil
	}); err != nil {
		h.a.logf("save pull request of task: %v", err)
	}
	return url, nil
}

// linkPullRequests comments on each pull request of urls with the others'
// links, but only on those in created (opened by this call), so a second
// attempt after a partial failure does not repeat the comment on pull
// requests that already have it. A failure is logged: the pull requests exist
// and are in the result.
func (h featureHost) linkPullRequests(ctx context.Context, hub prHub, urls []string, created map[string]bool) {
	if len(urls) < 2 {
		return
	}
	for i, u := range urls {
		if !created[u] {
			continue
		}
		owner, name, number, ok := parsePullURL(u)
		if !ok {
			continue
		}
		var others []string
		for j, o := range urls {
			if j != i {
				others = append(others, o)
			}
		}
		body := "Pull requests of the same change: " + strings.Join(others, ", ")
		if err := hub.CommentIssue(ctx, owner, name, number, body); err != nil {
			h.a.logf("comment on pull request %s: %v", u, err)
		}
	}
}

// parsePullURL splits https://host/owner/name/pull/N.
func parsePullURL(raw string) (owner, name string, number int, ok bool) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", 0, false
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(parts) != 4 || parts[2] != "pull" {
		return "", "", 0, false
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n <= 0 {
		return "", "", 0, false
	}
	return parts[0], parts[1], n, true
}
