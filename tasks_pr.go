package main

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"flint/internal/agenttask"
	"flint/internal/git"
	"flint/internal/github"
	"flint/internal/prtext"
)

// The pull requests of agent tasks: what is pushed, the description with what
// Flint recorded about the task (docs/design/pull-request-evidence.md), and
// opening them after the user's yes.

var (
	errPRDeclined = errors.New("pull request not created: cancelled")
	errNoCommits  = errors.New("no commits")
)

// prOffer is a pull request the user is asked about.
type prOffer struct {
	task   agenttask.Task
	commit string // the branch's, which the description is about
	ahead  int
	body   string
	// recorded sums up Flint's part of the body for the question (nil: it has
	// none).
	recorded []string
}

// PullRequestText is what Create PR would publish now.
type PullRequestText struct {
	Title string `json:"title"`
	Body  string `json:"body"`
	// Branch is pushed and merges into Base; Commit is its newest commit.
	Branch string `json:"branch"`
	Base   string `json:"base"`
	Commit string `json:"commit"`
}

// PullRequestText returns the title and the description CreatePullRequest
// would publish now, for reading them first. It publishes nothing and ends
// with ctx.
func (t *TaskAPI) PullRequestText(ctx context.Context, id string) (PullRequestText, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return PullRequestText{}, err
	}
	o, err := with(t.git, task.Worktree, gitTimeout, func(run context.Context, r *git.Repo) (prOffer, error) {
		run, cancel := context.WithCancel(run)
		defer cancel()
		defer context.AfterFunc(ctx, cancel)()
		return t.offer(run, r, task, 1)
	})
	if err != nil {
		return PullRequestText{}, err
	}
	return PullRequestText{Title: task.Title, Body: o.body, Branch: task.Branch, Base: task.Base, Commit: o.commit}, nil
}

// offer reads what a pull request of task would publish: the description is
// the task's text, what Flint recorded, and with repos over 1 that it is one
// of so many.
func (t *TaskAPI) offer(ctx context.Context, r *git.Repo, task agenttask.Task, repos int) (prOffer, error) {
	o := prOffer{task: task, body: task.Prompt}
	var err error
	if o.ahead, err = r.Ahead(ctx, task.Base, task.Branch); err != nil {
		return o, err
	}
	if o.ahead == 0 {
		return o, fmt.Errorf("%s has %w beyond %s yet: commit the agent's work first", task.Branch, errNoCommits, task.Base)
	}
	if o.commit, err = r.Resolve(ctx, git.HeadRef(task.Branch)); err != nil {
		return o, err
	}
	if t.app.currentSettings().AgentTasks.PullRequestEvidence {
		var part string
		part, o.recorded = prtext.Write(t.recorded(ctx, r, task, o.commit))
		o.body = prtext.Join(task.Prompt, part)
	}
	if repos > 1 {
		o.body += fmt.Sprintf("\n\n---\nPart of one change across %d repositories (a Flint workflow run). The other pull requests are linked in the comments.", repos)
	}
	return o, nil
}

// recorded is what Flint knows about the commit of task. What cannot be read
// is said in the description and does not stand in the way of it.
func (t *TaskAPI) recorded(ctx context.Context, r *git.Repo, task agenttask.Task, commit string) prtext.Facts {
	f := prtext.Facts{
		Commit: commit, Run: t.app.features.TaskEvidence(ctx, task.ID),
		Folders: []string{task.Worktree, task.Checkout, cleanFolder(task.Worktree), cleanFolder(task.Checkout)},
	}
	st, err := r.CommitStat(ctx, task.Base, commit, taskChangesLimit)
	if err == nil {
		f.Changed = st.Count
		var texts map[string]git.ChangeText
		if texts, err = r.CommitTexts(ctx, st.MergeBase, commit, st.Files); err == nil {
			f.Files, err = t.app.riskOrder(ctx, task, st.Files, texts)
		}
	}
	if err != nil {
		t.app.logf("read the changes of task %s for its pull request: %v", task.ID, err)
		f.NoFiles = true
	}
	return f
}

// publish pushes the offered commit, opens the pull request and keeps its URL
// with the task.
func (t *TaskAPI) publish(ctx context.Context, r *git.Repo, o prOffer, title string) (string, error) {
	remote, err := r.PushRemote(ctx)
	if err != nil {
		return "", err
	}
	// The user said yes to this commit and to a description of it.
	if now, err := r.Resolve(ctx, git.HeadRef(o.task.Branch)); err != nil || now != o.commit {
		return "", errors.Join(err, fmt.Errorf("%s changed while Flint asked: nothing was pushed, create the pull request again", o.task.Branch))
	}
	if err := r.PushBranch(ctx, o.task.Branch); err != nil {
		return "", err
	}
	url, err := t.pr.CreatePullRequest(ctx, o.task.Worktree, github.NewPullRequest{
		Base: o.task.Base, Head: o.task.Branch, Title: title, Body: o.body, HeadRemote: remote,
	})
	if err != nil {
		return "", err
	}
	if err := t.app.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		return s.Update(o.task.ID, func(x agenttask.Task) agenttask.Task { x.PullRequest = url; return x }), nil
	}); err != nil {
		t.app.logf("save pull request of task: %v", err)
	}
	return url, nil
}

// CreatePullRequest pushes the task's branch and opens a pull request into
// its base through the GitHub API, after the user confirmed in a native dialog
// (it publishes the branch and the description). It returns the URL.
func (t *TaskAPI) CreatePullRequest(id string) (string, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return "", err
	}
	dirty := false
	var secrets pushCheck
	o, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (prOffer, error) {
		dirty, _ = r.Dirty(ctx)
		o, err := t.offer(ctx, r, task, 1)
		if err == nil {
			secrets = checkTaskPush(ctx, r, task)
		}
		return o, err
	})
	if err != nil {
		return "", err
	}
	msg := fmt.Sprintf("Flint will push the branch %s (%d commit(s)) and open a pull request into %s on GitHub titled:\n\n%s\n\n%s",
		task.Branch, o.ahead, task.Base, task.Title, describes(o))
	if dirty {
		msg += "\n\nUncommitted changes in the worktree are not included."
	}
	if note := secrets.note(); note != "" {
		msg = note + "\n\n" + msg
	}
	if !t.app.askPush("Create a pull request?", msg, "Push and Create", len(secrets.found) > 0, func() {
		t.askAboutSecrets(task.Worktree, &task, map[string][]foundSecret{task.Worktree: secrets.found})
	}) {
		return "", errPRDeclined
	}
	url, err := with(t.git, task.Worktree, gitRemoteTimeout, func(ctx context.Context, r *git.Repo) (string, error) {
		return t.publish(ctx, r, o, task.Title)
	})
	if err != nil {
		return "", err
	}
	t.app.tasksChanged()
	return url, nil
}

// describes says in the question what the description holds.
func describes(o prOffer) string {
	if o.recorded == nil {
		return "Its description is the task's text."
	}
	return "Its description is the task's text and what Flint recorded:\n- " + strings.Join(o.recorded, "\n- ") +
		"\n\nTo read it first: PR text above the task's changed files, or flint task pr " + o.task.ID + " --preview."
}
