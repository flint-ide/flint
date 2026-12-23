package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"flint/internal/agenttask"
	"flint/internal/git"
	"flint/internal/redact"
)

// Before Flint publishes commits an agent made, it looks for credentials in
// the lines they add (docs/design/push-secrets.md): a push cannot be taken
// back. What it finds is told by file, line, commit and kind, never by value,
// in the question before the push; the user decides.

const (
	// maxPushCommits and maxPushDiff bound what one check reads; the question
	// says when there was more.
	maxPushCommits = 1000
	maxPushDiff    = 32 << 20
	// maxPushLine bounds what is read of one line (generated code).
	maxPushLine = 4 << 10
	// maxFoundSecrets bounds what one check keeps, maxNamedSecrets what a
	// question lists and maxAskedSecrets what the agent is told.
	maxFoundSecrets = 200
	maxNamedSecrets = 8
	maxAskedSecrets = 50
	// pushCheckTimeout bounds the check.
	pushCheckTimeout = 20 * time.Second

	pushAnyway     = "Push Anyway"
	askAboutPushed = "✦ Ask Agent"
	// eventAskAgent hands the window a question for an agent's chat draft.
	eventAskAgent = "agent:ask"
)

var errPushDeclined = errors.New("not pushed: cancelled")

// foundSecret is a line that looks like it holds a credential.
type foundSecret struct {
	commit, path string
	line         int
	kind         string
}

func (f foundSecret) String() string {
	return fmt.Sprintf("%s:%d in commit %s: %s", shortText(strings.ToValidUTF8(noControls(f.path), "?"), 160), f.line, f.commit[:min(len(f.commit), 9)], shortText(f.kind, 80))
}

// noControls keeps a path from writing lines of its own into a question.
func noControls(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return '?'
		}
		return r
	}, s)
}

// pushCheck is what looking through the commits of a push gave.
type pushCheck struct {
	found []foundSecret
	// partial: there was more than the check reads.
	partial bool
	err     error
}

// scanCommits looks through the lines the commits add, each commit by itself:
// a secret a later commit takes out is published all the same.
func scanCommits(ctx context.Context, r *git.Repo, hashes []string) pushCheck {
	var c pushCheck
	seen := map[[2]string]bool{}
	c.partial, c.err = r.AddedLines(ctx, hashes, maxPushDiff, func(l git.AddedLine) {
		if len(c.found) >= maxFoundSecrets {
			return
		}
		kind := redact.Leak(l.Path, l.Text[:min(len(l.Text), maxPushLine)], l.Next[:min(len(l.Next), maxPushLine)])
		// The same line again (a rebase, a file moved and back) is one finding.
		if key := [2]string{l.Path, l.Text}; kind != "" && !seen[key] {
			seen[key] = true
			c.found = append(c.found, foundSecret{commit: l.Commit, path: l.Path, line: l.Line, kind: kind})
		}
	})
	return c
}

// checkTaskPush looks through the commits that pushing the task's branch
// would publish, whoever made them.
func checkTaskPush(ctx context.Context, r *git.Repo, task agenttask.Task) pushCheck {
	ctx, cancel := context.WithTimeout(ctx, pushCheckTimeout)
	defer cancel()
	remote, err := r.PushRemote(ctx)
	if err != nil {
		return pushCheck{err: err}
	}
	hashes, more, err := r.Outgoing(ctx, task.Branch, remote, task.Base, maxPushCommits)
	if err != nil {
		return pushCheck{err: err}
	}
	c := scanCommits(ctx, r, hashes)
	c.partial = c.partial || more
	return c
}

// note is what a question about a push says of its check, "" when it found
// nothing and read everything.
func (c pushCheck) note() string {
	var b strings.Builder
	if len(c.found) > 0 {
		b.WriteString("These commits seem to hold secrets:\n\n")
		for _, f := range c.found[:min(len(c.found), maxNamedSecrets)] {
			b.WriteString("- " + f.String() + "\n")
		}
		if more := len(c.found) - maxNamedSecrets; more > 0 {
			fmt.Fprintf(&b, "- and %d more\n", more)
		}
		b.WriteString("\nWhoever can read the repository could read them, even if a later commit takes them out. A secret that was pushed before has to be revoked: removing it is not enough.")
	}
	limit := ""
	switch {
	case c.err != nil:
		limit = "Flint could not look for secrets in these commits: " + shortText(redact.Secrets(c.err.Error()), 200)
	case c.partial:
		limit = fmt.Sprintf("Flint looked for secrets only in a part of these commits (at most %d commits and %d MB of changes).", maxPushCommits, maxPushDiff>>20)
	}
	if limit != "" && b.Len() > 0 {
		b.WriteString("\n\n")
	}
	return b.String() + limit
}

// askPush asks the user about a push: with title, msg and ok when the check
// found nothing, else with what it found and Cancel as the way out. ask hands
// the findings to an agent when the user chooses that; the push is off then.
func (a *App) askPush(title, msg, ok string, found bool, ask func()) bool {
	if !found {
		return a.askUser(title, msg, ok)
	}
	switch a.chooseUser(title, msg, []string{pushAnyway, askAboutPushed}) {
	case pushAnyway:
		return true
	case askAboutPushed:
		ask()
	}
	return false
}

// AskAgent is the data of eventAskAgent.
type AskAgent struct {
	Prompt string `json:"prompt"`
	// Root is the folder whose chat gets the prompt.
	Root string `json:"root"`
	// Task is the agent task whose chat that is, nil for none.
	Task *TaskView `json:"task"`
}

// askAboutSecrets puts the findings (by worktree) in the draft of the chat
// that works in the first folder: the task's, or a joint group's one.
func (t *TaskAPI) askAboutSecrets(root string, task *agenttask.Task, found map[string][]foundSecret) {
	e := AskAgent{Prompt: secretsPrompt(found), Root: root}
	if task != nil {
		lead := *task
		for _, m := range t.app.taskStore().Joint(task.Joint) {
			if m.Lead {
				lead = m
			}
		}
		e.Root = lead.Worktree
		if v, err := t.cliView(lead.ID); err == nil {
			e.Task = &v
		}
	}
	t.app.emit(eventAskAgent, e)
}

// secretsPrompt asks an agent to take the found secrets out of commits.
func secretsPrompt(found map[string][]foundSecret) string {
	var b strings.Builder
	b.WriteString("Flint stopped a push: commits that are not pushed yet seem to hold secrets.\n\n")
	folders := make([]string, 0, len(found))
	for dir := range found {
		folders = append(folders, dir)
	}
	slices.Sort(folders)
	left := maxAskedSecrets
	for _, dir := range folders {
		if len(folders) > 1 {
			b.WriteString("In " + dir + ":\n")
		}
		list := found[dir]
		for _, f := range list[:min(len(list), left)] {
			b.WriteString("- " + f.String() + "\n")
		}
		if more := len(list) - left; more > 0 {
			fmt.Fprintf(&b, "- and %d more\n", more)
		}
		left = max(0, left-len(list))
	}
	b.WriteString("\nLook at each one. If it is a real secret, take it out: read it from the environment or a file git ignores, " +
		"and rewrite the commits that are not pushed yet so that none of them holds it (a new commit on top is not enough). " +
		"Do not rewrite commits that are pushed, do not push, and do not repeat a secret in your answer or in a commit message. " +
		"Tell me which secrets I have to revoke, and which findings are made-up values that can stay.")
	return b.String()
}

// checkAgentPush looks through the commits a push of r's current branch would
// publish when agents made them: all of an agent task's branch, else those
// agent blame has on record. It returns the commit it looked at, "" when there
// was nothing to look at.
func (a *App) checkAgentPush(ctx context.Context, r *git.Repo) (commit string, c pushCheck) {
	ctx, cancel := context.WithTimeout(ctx, pushCheckTimeout)
	defer cancel()
	branch, commit := r.Head(ctx)
	if branch == "" || commit == "" {
		return "", pushCheck{} // the push itself refuses a detached HEAD
	}
	remote, err := r.PushRemote(ctx)
	if err != nil {
		return "", pushCheck{} // and says that there is no remote
	}
	task, isTask := taskContaining(a.taskStore(), cleanFolder(r.Root))
	hashes, more, err := r.Outgoing(ctx, branch, remote, task.Base, maxPushCommits)
	if err == nil && !isTask {
		var made map[string]bool
		made, err = a.features.AgentCommits(ctx, r, hashes)
		hashes = slices.DeleteFunc(hashes, func(h string) bool { return !made[h] })
	}
	if err != nil || len(hashes) == 0 {
		return "", pushCheck{err: err}
	}
	c = scanCommits(ctx, r, hashes)
	c.partial = c.partial || more
	return commit, c
}

// confirmPush asks before a push of agents' commits that seem to hold
// secrets. A check that fails does not hold up the user's own push: it is
// logged.
func (g *GitAPI) confirmPush(dir string) error {
	var commit, root string
	c, err := with(g, dir, gitTimeout, func(ctx context.Context, r *git.Repo) (c pushCheck, err error) {
		root = r.Root
		commit, c = g.app.checkAgentPush(ctx, r)
		return c, nil
	})
	if err != nil {
		return err
	}
	if c.err != nil {
		g.app.logf("look for secrets before the push of %s: %v", root, c.err)
	}
	if len(c.found) == 0 {
		return nil
	}
	yes := g.app.askPush("Push commits that seem to hold secrets?",
		"Agents made commits in "+filepath.Base(root)+" that this push would publish.\n\n"+c.note(), "", true, func() {
			api := &TaskAPI{app: g.app, git: g}
			var task *agenttask.Task
			if t, ok := taskContaining(g.app.taskStore(), cleanFolder(root)); ok {
				task = &t
			}
			api.askAboutSecrets(root, task, map[string][]foundSecret{root: c.found})
		})
	if !yes {
		return errPushDeclined
	}
	return do(g, dir, gitTimeout, func(ctx context.Context, r *git.Repo) error {
		if now, err := r.Resolve(ctx, "HEAD"); err != nil || now != commit {
			return errors.Join(err, errors.New("the branch changed while Flint asked: nothing was pushed, push again"))
		}
		return nil
	})
}
