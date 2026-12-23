package main

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/git"
)

// madeUpToken has the shape of a GitHub token. It is put together here, so no
// scanner takes this file for a leak.
var madeUpToken = "ghp_" + "Zk3vQ8sLw1Xn7Rb5" + "Tc9Yd2Hf6Jg4Mp0Aa8Ue"

// choices answers the app's questions with buttons with answer, and returns
// the questions asked so far.
func choices(a *App, answer string) *[]string {
	var asked []string
	a.choose = func(title, msg string, buttons []string) string {
		asked = append(asked, fmt.Sprintf("%s\n%s\n%q", title, msg, buttons))
		return answer
	}
	return &asked
}

// agentAsks records what the window is told to put in an agent's draft.
func agentAsks(a *App) *[]AskAgent {
	var got []AskAgent
	a.emitHook = func(name string, data ...any) {
		if name == eventAskAgent {
			got = append(got, data[0].(AskAgent))
		}
	}
	return &got
}

// secretThenRemoved leaves two commits in dir: one adds a token, the next
// takes it out again. It returns the first.
func secretThenRemoved(t *testing.T, dir string) string {
	t.Helper()
	commitT(t, dir, "deploy.js", "// deploys\nconst token = '"+madeUpToken+"'\n", "deploy")
	hash := gitT(t, dir, "rev-parse", "HEAD")
	commitT(t, dir, "deploy.js", "// deploys\nconst token = process.env.TOKEN\n", "read the token from the environment")
	return hash
}

func TestCreatePullRequestAsksAboutSecrets(t *testing.T) {
	f := newTaskFixture(t)
	refs := originT(t, f.repo)
	pr := &fakePR{}
	f.api.pr = pr
	v := f.create("Deploy script")
	hash := secretThenRemoved(t, v.Worktree)
	plain := answers(f.app, true)
	sent := agentAsks(f.app)

	for _, answer := range []string{"", askAboutPushed} {
		asked := choices(f.app, answer)
		if _, err := f.api.CreatePullRequest(v.ID); !errors.Is(err, errPRDeclined) {
			t.Fatalf("answer %q: %v", answer, err)
		}
		if len(*asked) != 1 || !strings.Contains((*asked)[0], "deploy.js:2 in commit "+hash[:9]+": GitHub token") ||
			!strings.Contains((*asked)[0], "has to be revoked") || !strings.Contains((*asked)[0], "Flint will push the branch") {
			t.Fatalf("questions %q", *asked)
		}
		if strings.Contains((*asked)[0], madeUpToken[4:12]) {
			t.Error("the question shows the secret")
		}
	}
	if out := refs(); out != "" {
		t.Errorf("pushed after a no: %s", out)
	}
	if len(*plain) != 0 {
		t.Errorf("a second question: %q", *plain)
	}
	if len(*sent) != 1 || (*sent)[0].Root != v.Worktree || (*sent)[0].Task == nil || (*sent)[0].Task.ID != v.ID {
		t.Fatalf("asked the agent %+v", *sent)
	}
	if p := (*sent)[0].Prompt; !strings.Contains(p, "deploy.js:2 in commit "+hash[:9]) || strings.Contains(p, madeUpToken[4:12]) {
		t.Errorf("prompt %q", p)
	}

	choices(f.app, pushAnyway)
	if _, err := f.api.CreatePullRequest(v.ID); err != nil {
		t.Fatal(err)
	}
	if out := refs(); !strings.Contains(out, "refs/heads/"+v.Branch) {
		t.Error("not pushed after a yes")
	}
}

func TestCreatePullRequestWithoutSecretsAsksAsBefore(t *testing.T) {
	f := newTaskFixture(t)
	originT(t, f.repo)
	f.api.pr = &fakePR{}
	v := f.create("Tidy up")
	commitT(t, v.Worktree, "a.go", "package a\n", "a")
	asked := answers(f.app, true)
	if _, err := f.api.CreatePullRequest(v.ID); err != nil {
		t.Fatal(err)
	}
	if len(*asked) != 1 || strings.Contains((*asked)[0], "secret") {
		t.Errorf("questions %q", *asked)
	}
}

// commitsMadeByAgents makes the app's features say that agents made these.
func commitsMadeByAgents(a *App, hashes ...string) {
	a.features = feature.New([]feature.Module{{ID: "blame", New: func(feature.Host) feature.Instance {
		return feature.Instance{AgentCommits: func(context.Context, *git.Repo, []string) (map[string]bool, error) {
			made := map[string]bool{}
			for _, h := range hashes {
				made[h] = true
			}
			return made, nil
		}}
	}}}, featureHost{a})
}

func TestPushAsksAboutSecretsOfAgents(t *testing.T) {
	f := newTaskFixture(t)
	refs := originT(t, f.repo)
	hash := secretThenRemoved(t, f.repo)
	api := &GitAPI{app: f.app}
	pushed := func() bool {
		return strings.HasPrefix(refs(), gitT(t, f.repo, "rev-parse", "HEAD"))
	}

	// An agent made the second commit only: the user's own is their business.
	commitsMadeByAgents(f.app, gitT(t, f.repo, "rev-parse", "HEAD"))
	asked := choices(f.app, "")
	sent := agentAsks(f.app)
	commitsMadeByAgents(f.app, hash)
	if err := api.Push(f.repo); !errors.Is(err, errPushDeclined) || pushed() {
		t.Fatalf("Push = %v, pushed %v", err, pushed())
	}
	if len(*asked) != 1 || !strings.Contains((*asked)[0], "deploy.js:2") {
		t.Fatalf("questions %q", *asked)
	}
	choices(f.app, askAboutPushed)
	if err := api.Push(f.repo); !errors.Is(err, errPushDeclined) || len(*sent) != 1 || (*sent)[0].Root != f.repo || (*sent)[0].Task != nil {
		t.Fatalf("Ask Agent: %v, %+v", err, *sent)
	}

	// Commits that come while the question is open were not looked at.
	f.app.choose = func(string, string, []string) string {
		commitT(t, f.repo, "late.txt", "late\n", "late")
		return pushAnyway
	}
	if err := api.Push(f.repo); err == nil || pushed() {
		t.Fatalf("a branch that moved: %v, pushed %v", err, pushed())
	}

	asked = choices(f.app, "")
	commitsMadeByAgents(f.app, gitT(t, f.repo, "rev-parse", "HEAD"))
	if err := api.Push(f.repo); err != nil || !pushed() || len(*asked) != 0 {
		t.Errorf("no agent's commit holds one: %v, pushed %v, asked %q", err, pushed(), *asked)
	}
}

func TestPushOfATaskBranchIsCheckedWhole(t *testing.T) {
	f := newTaskFixture(t)
	originT(t, f.repo)
	v := f.create("Deploy script")
	secretThenRemoved(t, v.Worktree)
	asked := choices(f.app, "")
	if err := (&GitAPI{app: f.app}).Push(v.Worktree); !errors.Is(err, errPushDeclined) || len(*asked) != 1 {
		t.Errorf("Push = %v, asked %q", err, *asked)
	}
}

func TestPushCheckNote(t *testing.T) {
	if note := (pushCheck{}).note(); note != "" {
		t.Errorf("nothing found: %q", note)
	}
	var many pushCheck
	for i := range 20 {
		many.found = append(many.found, foundSecret{commit: "0123456789abcdef", path: "a\nb.js", line: i + 1, kind: "API key"})
	}
	many.partial = true
	note := many.note()
	for _, want := range []string{"- a?b.js:1 in commit 012345678: API key\n", "- and 12 more\n", "only in a part of these commits"} {
		if !strings.Contains(note, want) {
			t.Errorf("no %q in\n%s", want, note)
		}
	}
	if note := (pushCheck{err: errors.New("git is gone")}).note(); !strings.Contains(note, "could not look for secrets") || !strings.Contains(note, "git is gone") {
		t.Errorf("a check that failed: %q", note)
	}
	p := secretsPrompt(map[string][]foundSecret{"/a": many.found, "/b": append(many.found, append(many.found, many.found...)...)})
	if !strings.Contains(p, "In /a:\n") || !strings.Contains(p, "- and 30 more\n") {
		t.Errorf("prompt:\n%s", p)
	}
}
