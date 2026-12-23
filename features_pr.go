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

// prPlan is one task of CreatePullRequests.
type prPlan struct {
	task  agenttask.Task
	offer prOffer
	// res is set for a task that has a pull request already or nothing to
	// offer.
	res *feature.PullRequestResult
}

// planPullRequests reads what CreatePullRequests would publish for the tasks
// of one joint group.
func (h featureHost) planPullRequests(ctx context.Context, api *TaskAPI, ids []string) ([]*prPlan, error) {
	if len(ids) < 2 || len(ids) > agenttask.MaxJoint {
		return nil, fmt.Errorf("pull requests for 2 to %d agent tasks at once", agenttask.MaxJoint)
	}
	var plans []*prPlan
	joint := ""
	for _, id := range ids {
		task, err := h.a.stepTask(id)
		if err != nil {
			return nil, err
		}
		if task.Joint == "" || joint != "" && task.Joint != joint {
			return nil, errors.New("the agent tasks are not one joint group")
		}
		joint = task.Joint
		plans = append(plans, &prPlan{task: task})
	}
	for _, p := range plans {
		t := p.task
		skip := func(why string) { p.res = &feature.PullRequestResult{Task: t.ID, Skipped: true, Error: why} }
		switch {
		case t.PullRequest != "":
			p.res = &feature.PullRequestResult{Task: t.ID, URL: t.PullRequest}
		case !isDir(t.Worktree):
			skip("its worktree is gone")
		default:
			wr, err := api.git.repo(ctx, t.Worktree)
			if err == nil {
				p.offer, err = api.offer(ctx, wr, t, len(plans))
			}
			switch {
			case errors.Is(err, errNoCommits):
				skip("no commits beyond " + t.Base)
			case err != nil:
				skip(err.Error())
			}
		}
	}
	return plans, nil
}

// PullRequestTexts is what CreatePullRequests would publish now, one for each
// task that would get a pull request.
func (h featureHost) PullRequestTexts(ctx context.Context, ids []string) ([]feature.PullRequestText, error) {
	plans, err := h.planPullRequests(ctx, &TaskAPI{app: h.a, git: &GitAPI{app: h.a}}, ids)
	if err != nil {
		return nil, err
	}
	out := []feature.PullRequestText{}
	for _, p := range plans {
		if p.res == nil {
			out = append(out, feature.PullRequestText{Task: p.task.ID, Body: p.offer.body})
		}
	}
	return out, nil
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
	hub := a.hub()
	if hub == nil {
		return nil, errors.New("GitHub is not available")
	}
	api := &TaskAPI{app: a, git: &GitAPI{app: a}, pr: hub}
	plans, err := h.planPullRequests(ctx, api, ids)
	if err != nil {
		return nil, err
	}
	var out []feature.PullRequestResult
	var todo []*prPlan
	for _, p := range plans {
		if p.res == nil {
			todo = append(todo, p)
		}
	}
	if len(todo) == 0 {
		return nil, errors.New("no repository has commits beyond its base without a pull request")
	}
	var msg strings.Builder
	found := map[string][]foundSecret{}
	for _, p := range todo {
		wr, err := api.git.repo(ctx, p.task.Worktree)
		if err != nil {
			return nil, err
		}
		secrets := checkTaskPush(ctx, wr, p.task)
		if note := secrets.note(); note != "" {
			msg.WriteString(filepath.Base(p.task.Checkout) + ": " + note + "\n\n")
		}
		if len(secrets.found) > 0 {
			found[p.task.Worktree] = secrets.found
		}
	}
	fmt.Fprintf(&msg, "Flint will push %d branches and open a pull request for each on GitHub, titled:\n\n%s\n\n", len(todo), title)
	for _, p := range todo {
		fmt.Fprintf(&msg, "- %s: push %s (%d commit(s)) into %s\n", filepath.Base(p.task.Checkout), p.task.Branch, p.offer.ahead, p.task.Base)
		for _, line := range p.offer.recorded {
			msg.WriteString("    " + line + "\n")
		}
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
	recorded := ""
	if a.currentSettings().AgentTasks.PullRequestEvidence {
		recorded = ", what Flint recorded (above; flint run pr <run> --preview prints it)"
	}
	fmt.Fprintf(&msg, "\nEach description is the task's text%s and a note that the pull requests belong together, and each pull request gets a comment linking the others. Uncommitted changes are not included.", recorded)
	if !a.askPush(fmt.Sprintf("Create %d pull requests?", len(todo)), msg.String(), "Push and Create", len(found) > 0, func() {
		api.askAboutSecrets(todo[0].task.Worktree, &todo[0].task, found)
	}) {
		return nil, errPRDeclined
	}
	created := map[string]bool{}
	for _, p := range todo {
		t := p.task
		wr, err := api.git.repo(ctx, t.Worktree)
		url := ""
		if err == nil {
			url, err = api.publish(ctx, wr, p.offer, title)
		}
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
