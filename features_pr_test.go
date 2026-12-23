package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"flint/internal/feature"
	"flint/internal/github"
)

// fakeHub records the pull requests and comments of a run across several
// repositories; a repository named in fail gets an error.
type fakeHub struct {
	mu       sync.Mutex
	prs      []github.NewPullRequest
	comments []string
	fail     map[string]bool
}

func (h *fakeHub) CreatePullRequest(_ context.Context, dir string, p github.NewPullRequest) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.prs = append(h.prs, p)
	if h.fail[dir] {
		return "", errors.New("GitHub refused")
	}
	return fmt.Sprintf("https://github.com/acme/r%d/pull/%d", len(h.prs), 40+len(h.prs)), nil
}

func (h *fakeHub) CommentIssue(_ context.Context, owner, name string, number int, body string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.comments = append(h.comments, fmt.Sprintf("%s/%s#%d: %s", owner, name, number, body))
	return nil
}

func TestCreatePullRequestsForAJointGroup(t *testing.T) {
	j := newJointFixture(t, 3, 0)
	made := j.createJoint("Add a flag\n\nEverywhere.")
	h := featureHost{j.app}
	ctx := context.Background()
	ids := []string{made[0].ID, made[1].ID, made[2].ID}
	hub := &fakeHub{}
	j.app.prHub = hub
	bare := map[string]string{}
	for i, task := range made {
		bare[task.ID] = filepath.Join(t.TempDir(), fmt.Sprintf("origin%d.git", i))
		gitT(t, task.Checkout, "init", "-q", "--bare", "-b", "main", bare[task.ID])
		gitT(t, task.Checkout, "remote", "add", "origin", bare[task.ID])
	}
	pushed := func(i int) bool {
		return strings.Contains(gitT(t, made[i].Checkout, "ls-remote", bare[made[i].ID]), made[i].Branch)
	}

	// Nothing to offer: refused without asking.
	asked := 0
	j.app.ask = func(_, _, _ string) bool { asked++; return true }
	if _, err := h.CreatePullRequests(ctx, ids, "Add a flag"); err == nil || !strings.Contains(err.Error(), "no repository has commits") || asked != 0 {
		t.Fatalf("without commits: %v (asked %d)", err, asked)
	}

	// Commits in the first two repositories; the third has none.
	commitT(t, made[0].Worktree, "b.txt", "b\n", "work")
	commitT(t, made[1].Worktree, "b.txt", "b\n", "work")
	var question string
	j.app.ask = func(title, msg, _ string) bool { asked++; question = title + "\n" + msg; return false }
	if _, err := h.CreatePullRequests(ctx, ids, "Add a flag"); !errors.Is(err, errPRDeclined) || len(hub.prs) != 0 || pushed(0) || pushed(1) {
		t.Fatalf("declined: %v, %d pull requests", err, len(hub.prs))
	}
	if asked != 1 || !strings.Contains(question, "Create 2 pull requests?") || !strings.Contains(question, made[0].Branch) || !strings.Contains(question, "left out") {
		t.Errorf("one question for all, asked %d:\n%s", asked, question)
	}

	// Yes: one pull request per repository with commits, then a comment on each linking the other.
	j.app.ask = func(_, _, _ string) bool { return true }
	hub.fail = map[string]bool{}
	res, err := h.CreatePullRequests(ctx, ids, "Add a flag")
	if err != nil {
		t.Fatal(err)
	}
	if len(res) != 3 || res[0].URL == "" || res[1].URL == "" || !res[2].Skipped || !strings.Contains(res[2].Error, "no commits beyond main") {
		t.Fatalf("results %+v", res)
	}
	if !pushed(0) || !pushed(1) || pushed(2) {
		t.Error("branches pushed:", pushed(0), pushed(1), pushed(2))
	}
	if len(hub.prs) != 2 || hub.prs[0].Title != "Add a flag" || !strings.Contains(hub.prs[0].Body, "Everywhere.") || !strings.Contains(hub.prs[0].Body, "Part of one change across 3 repositories") {
		t.Errorf("pull requests %+v", hub.prs)
	}
	if len(hub.comments) != 2 || !strings.Contains(hub.comments[0], res[1].URL) || !strings.Contains(hub.comments[1], res[0].URL) ||
		strings.Contains(hub.comments[0], res[0].URL) {
		t.Errorf("comments %q", hub.comments)
	}
	if got := j.app.taskStore().Joint(made[0].Joint); got[0].PullRequest != res[0].URL || got[2].PullRequest != "" {
		t.Errorf("stored pull requests %+v", got)
	}

	// Again: the existing pull requests are kept, nothing is made, nothing asked.
	asked = 0
	j.app.ask = func(_, _, _ string) bool { asked++; return true }
	commitT(t, made[2].Worktree, "c.txt", "c\n", "work")
	prs := len(hub.prs)
	res, err = h.CreatePullRequests(ctx, ids, "Add a flag")
	if err != nil || len(hub.prs) != prs+1 || asked != 1 || res[0].URL == "" || res[1].URL == "" || res[2].URL == "" {
		t.Fatalf("again: %+v, %v (asked %d, %d new)", res, err, asked, len(hub.prs)-prs)
	}
	// Only the new pull request is commented on; the first two already have the comment.
	if len(hub.comments) != 3 || !strings.Contains(hub.comments[2], "r3#43") ||
		!strings.Contains(hub.comments[2], res[0].URL) || !strings.Contains(hub.comments[2], res[1].URL) {
		t.Errorf("comments after the second call %q", hub.comments)
	}
}

func TestCreatePullRequestsFailureInOneGoesOn(t *testing.T) {
	j := newJointFixture(t, 2, 0)
	made := j.createJoint("Add a flag")
	h := featureHost{j.app}
	hub := &fakeHub{fail: map[string]bool{made[0].Worktree: true}}
	j.app.prHub = hub
	j.app.ask = func(_, _, _ string) bool { return true }
	for i, task := range made {
		bare := filepath.Join(t.TempDir(), fmt.Sprintf("o%d.git", i))
		gitT(t, task.Checkout, "init", "-q", "--bare", "-b", "main", bare)
		gitT(t, task.Checkout, "remote", "add", "origin", bare)
		commitT(t, task.Worktree, "b.txt", "b\n", "work")
	}
	res, err := h.CreatePullRequests(context.Background(), []string{made[0].ID, made[1].ID}, "T")
	if err != nil || len(res) != 2 || res[0].URL != "" || !strings.Contains(res[0].Error, "GitHub refused") || res[1].URL == "" {
		t.Fatalf("results %+v, %v", res, err)
	}
	if len(hub.comments) != 0 {
		t.Errorf("comments %q with one pull request", hub.comments)
	}
}

func TestCreatePullRequestsRefusals(t *testing.T) {
	j := newJointFixture(t, 2, 0)
	made := j.createJoint("x")
	single := j.create("alone")
	h := featureHost{j.app}
	ctx := context.Background()
	j.app.prHub = &fakeHub{}
	for _, c := range []struct {
		name  string
		ids   []string
		title string
		want  string
	}{
		{"one task", []string{made[0].ID}, "T", "2 to 10"},
		{"a task on its own", []string{made[0].ID, single.ID}, "T", "not one joint group"},
		{"no title", []string{made[0].ID, made[1].ID}, " ", "one-line title"},
		{"two lines", []string{made[0].ID, made[1].ID}, "a\nb", "one-line title"},
		{"unknown task", []string{made[0].ID, "../x"}, "T", "invalid agent task id"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, err := h.CreatePullRequests(ctx, c.ids, c.title); err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("err = %v, want %q", err, c.want)
			}
		})
	}
	j.app.prHub, j.app.github = nil, nil
	if _, err := h.CreatePullRequests(ctx, []string{made[0].ID, made[1].ID}, "T"); err == nil || !strings.Contains(err.Error(), "GitHub is not available") {
		t.Errorf("without GitHub: %v", err)
	}
	if _, _, _, ok := parsePullURL("https://github.com/a/b/issues/3"); ok {
		t.Error("an issue URL parsed as a pull request")
	}
	if o, n, num, ok := parsePullURL("https://github.com/acme/web/pull/42"); !ok || o != "acme" || n != "web" || num != 42 {
		t.Errorf("parsePullURL = %s %s %d %v", o, n, num, ok)
	}
	var _ feature.Host = h
}

func TestCreatePullRequestsRetryDoesNotRepeatComments(t *testing.T) {
	j := newJointFixture(t, 3, 0)
	made := j.createJoint("Add a flag")
	h := featureHost{j.app}
	hub := &fakeHub{fail: map[string]bool{made[2].Worktree: true}}
	j.app.prHub = hub
	j.app.ask = func(_, _, _ string) bool { return true }
	ids := []string{made[0].ID, made[1].ID, made[2].ID}
	for i, task := range made {
		bare := filepath.Join(t.TempDir(), fmt.Sprintf("o%d.git", i))
		gitT(t, task.Checkout, "init", "-q", "--bare", "-b", "main", bare)
		gitT(t, task.Checkout, "remote", "add", "origin", bare)
		commitT(t, task.Worktree, "b.txt", "b\n", "work")
	}
	res, err := h.CreatePullRequests(context.Background(), ids, "T")
	if err != nil || res[2].URL != "" || len(hub.comments) != 2 {
		t.Fatalf("first attempt: %+v, %v, comments %q", res, err, hub.comments)
	}
	hub.fail = nil
	res, err = h.CreatePullRequests(context.Background(), ids, "T")
	if err != nil || res[2].URL == "" {
		t.Fatalf("second attempt: %+v, %v", res, err)
	}
	if len(hub.comments) != 3 || !strings.Contains(hub.comments[2], "#"+fmt.Sprint(res[2].URL[strings.LastIndex(res[2].URL, "/")+1:])+":") {
		t.Errorf("comments %q: the existing pull requests must not be commented again", hub.comments)
	}
}

// The one question for a joint group names the secrets in each repository, and
// Ask Agent goes to the chat of the lead.
func TestCreatePullRequestsAsksAboutSecrets(t *testing.T) {
	j := newJointFixture(t, 2, 0)
	made := j.createJoint("Add a flag")
	hub := &fakeHub{}
	j.app.prHub = hub
	for _, task := range made {
		originT(t, task.Checkout)
	}
	commitT(t, made[0].Worktree, "a.txt", "a\n", "work")
	secretThenRemoved(t, made[1].Worktree)
	asked, sent := choices(j.app, askAboutPushed), agentAsks(j.app)
	_, err := featureHost{j.app}.CreatePullRequests(context.Background(), []string{made[0].ID, made[1].ID}, "T")
	if !errors.Is(err, errPRDeclined) || len(hub.prs) != 0 {
		t.Fatalf("%v, %d pull requests", err, len(hub.prs))
	}
	if len(*asked) != 1 || strings.Count((*asked)[0], "deploy.js:2") != 1 || !strings.Contains((*asked)[0], "Create 2 pull requests?") {
		t.Errorf("questions %q", *asked)
	}
	if len(*sent) != 1 || (*sent)[0].Root != made[0].Worktree || !strings.Contains((*sent)[0].Prompt, "deploy.js:2") {
		t.Errorf("asked the agent %+v", *sent)
	}
}
