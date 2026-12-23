package main

import (
	"context"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/testrun"
)

// originT gives the repository of f a remote that takes pushes.
func originT(t *testing.T, repo string) (refs func() string) {
	t.Helper()
	bare := filepath.Join(t.TempDir(), "origin.git")
	gitT(t, repo, "init", "-q", "--bare", "-b", "main", bare)
	gitT(t, repo, "remote", "add", "origin", bare)
	return func() string { return gitT(t, repo, "ls-remote", bare) }
}

// The description is the task's text and what Flint recorded about the commit
// it pushes, and the preview is what gets published.
func TestPullRequestDescription(t *testing.T) {
	f, v := riskTask(t)
	originT(t, f.repo)
	pr := &fakePR{}
	f.api.pr = pr
	gitT(t, v.Worktree, "add", "-A")
	gitT(t, v.Worktree, "commit", "-q", "-m", "work")
	writeT(t, filepath.Join(v.Worktree, "draft.txt"), "not committed\n")
	writeT(t, filepath.Join(v.Worktree, "notes.txt"), "not committed\n")

	preview, err := f.api.PullRequestText(context.Background(), v.ID)
	if err != nil {
		t.Fatal(err)
	}
	head := gitT(t, v.Worktree, "rev-parse", "HEAD")
	if preview.Title != "Work" || preview.Branch != v.Branch || preview.Base != "main" || preview.Commit != head {
		t.Errorf("preview %+v", preview)
	}
	if !strings.HasPrefix(preview.Body, "Work\n\n---\n\n### What Flint recorded\n") {
		t.Errorf("the task's text does not come first:\n%s", preview.Body)
	}
	for _, want := range []string{
		"for commit " + head[:12], "none, because no workflow run took this task",
		"**To look at first:** 1 of 4 files", "- `.github/workflows/ci.yml`: touches CI and builds", "Only renamed, reformatted or generated: 1 file.", "not measured",
	} {
		if !strings.Contains(preview.Body, want) {
			t.Errorf("no %q in\n%s", want, preview.Body)
		}
	}
	for _, no := range []string{"draft.txt", filepath.Dir(f.repo)} {
		if strings.Contains(preview.Body, no) {
			t.Errorf("%q would be published:\n%s", no, preview.Body)
		}
	}

	var question string
	f.app.ask = func(_, msg, _ string) bool { question = msg; return true }
	if _, err := f.api.CreatePullRequest(v.ID); err != nil {
		t.Fatal(err)
	}
	if len(pr.calls) != 1 || pr.calls[0].Body != preview.Body {
		t.Errorf("published other text than the preview:\n%+v", pr.calls)
	}
	for _, want := range []string{"\n- To look at first: 1 of 4 files", "flint task pr " + v.ID + " --preview", "Uncommitted changes"} {
		if !strings.Contains(question, want) {
			t.Errorf("no %q in the question:\n%s", want, question)
		}
	}
}

func TestPullRequestDescriptionSwitchedOff(t *testing.T) {
	f, v := riskTask(t)
	gitT(t, v.Worktree, "add", "-A")
	gitT(t, v.Worktree, "commit", "-q", "-m", "work")
	f.app.settings.AgentTasks.PullRequestEvidence = false
	if p, err := f.api.PullRequestText(context.Background(), v.ID); err != nil || p.Body != "Work" {
		t.Errorf("description %q, %v", p.Body, err)
	}
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := f.api.PullRequestText(ended, v.ID); err == nil {
		t.Error("a request nobody waits for any more went on")
	}
}

// Coverage counts in a description only for the text of the pushed commit,
// also where git writes it into the worktree with CRLF.
func TestPullRequestDescriptionCoverage(t *testing.T) {
	f, v := riskTask(t)
	c := &CoverageAPI{app: f.app, git: f.api.git}
	line := func() string {
		t.Helper()
		p, err := f.api.PullRequestText(context.Background(), v.ID)
		if err != nil {
			t.Fatal(err)
		}
		_, rest, _ := strings.Cut(p.Body, "**Changed lines the tests ran:** ")
		rest, _, _ = strings.Cut(rest, "\n")
		return rest
	}
	gitT(t, v.Worktree, "reset", "-q", "--hard") // only a.py differs
	gitT(t, v.Worktree, "clean", "-qfd")
	file := loadLCOV(t, c, testrun.LangPy, v.Worktree, "a.py", false)
	commitT(t, v.Worktree, "a.py", "a = 1\n", "a")
	if got := line(); got != "1 of 1." {
		t.Errorf("measured on the pushed text: %q", got)
	}
	writeT(t, file, "a = 1\n# edited since\n")
	if got := line(); got != "1 of 1." {
		t.Errorf("edited, not committed: %q", got)
	}
	commitT(t, v.Worktree, "a.py", "a = 1\n# edited since\n", "b")
	if got := line(); got != "1 file not measured." {
		t.Errorf("committed since the run: %q", got)
	}
	gitT(t, v.Worktree, "config", "core.autocrlf", "true")
	loadLCOVOf(t, c, testrun.LangPy, v.Worktree, "a.py", "a = 1\r\n", false)
	gitT(t, v.Worktree, "commit", "-q", "-a", "-m", "c")
	if got := line(); got != "1 of 1." {
		t.Errorf("a worktree with CRLF: %q", got)
	}
}

// The yes is for the commit the question described.
func TestPullRequestRefusesABranchThatMoved(t *testing.T) {
	f, v := riskTask(t)
	refs := originT(t, f.repo)
	pr := &fakePR{}
	f.api.pr = pr
	commitT(t, v.Worktree, "b.txt", "b\n", "work")
	f.app.ask = func(string, string, string) bool {
		commitT(t, v.Worktree, "b.txt", "more\n", "the agent went on")
		return true
	}
	if _, err := f.api.CreatePullRequest(v.ID); err == nil || !strings.Contains(err.Error(), "changed while Flint asked") {
		t.Errorf("err = %v", err)
	}
	if len(pr.calls) != 0 || strings.Contains(refs(), v.Branch) {
		t.Error("something was published")
	}
}

func TestJointPullRequestDescriptions(t *testing.T) {
	j := newJointFixture(t, 3, 0)
	made := j.createJoint("Add a flag\n\nEverywhere.")
	h := featureHost{j.app}
	hub := &fakeHub{}
	j.app.prHub = hub
	var ids []string
	for i, task := range made {
		originT(t, task.Checkout)
		ids = append(ids, task.ID)
		if i < 2 {
			commitT(t, task.Worktree, []string{"Dockerfile", "b.txt"}[i], "b\n", "work")
		}
	}
	texts, err := h.PullRequestTexts(t.Context(), ids)
	if err != nil || len(texts) != 2 || len(hub.prs) != 0 {
		t.Fatalf("texts %+v, %v", texts, err)
	}
	const note = "Part of one change across 3 repositories"
	for i, want := range []string{"1 of 1 file, by fixed rules", "0 of 1 file, by fixed rules"} {
		if body := texts[i].Body; texts[i].Task != ids[i] || !strings.HasPrefix(body, "Add a flag\n\nEverywhere.\n\n---\n\n### What Flint recorded") || !strings.Contains(body, want) || !strings.Contains(body, note) {
			t.Errorf("text %d: %+v", i, texts[i])
		}
	}
	var question string
	j.app.ask = func(_, msg, _ string) bool { question = msg; return true }
	res, err := h.CreatePullRequests(t.Context(), ids, "Add a flag")
	if err != nil || len(hub.prs) != 2 || hub.prs[0].Body != texts[0].Body || hub.prs[1].Body != texts[1].Body {
		t.Fatalf("%+v, %v, published %+v", res, err, hub.prs)
	}
	if !strings.Contains(question, "    To look at first: 1 of 1 file\n") || !strings.Contains(question, "--preview") {
		t.Errorf("question:\n%s", question)
	}
}

func TestCLITaskPullRequestPreview(t *testing.T) {
	f, reg := cliApp(t)
	flint, _ := cliSocket(t, f, reg, nil)
	v := f.create("Edit b")
	if _, errs, code := flint("task", "pr", v.ID, "--preview"); code != 1 || !strings.Contains(errs, "no commits beyond main") {
		t.Errorf("without commits = %d %q", code, errs)
	}
	commitT(t, v.Worktree, "b.txt", "b\n", "work")
	f.app.ask = func(string, string, string) bool { t.Error("a preview asked"); return false }
	if out, errs, code := flint("task", "pr", v.ID, "--preview"); code != 0 || !strings.HasPrefix(out, "Edit b\n\nEdit b\n\n---\n\n### What Flint recorded\n") {
		t.Errorf("preview = %d %q\n%s", code, errs, out)
	}
	if out, _, code := flint("task", "pr", v.ID, "--preview", "--json"); code != 0 || !strings.Contains(out, `"body": "Edit b\n\n---`) {
		t.Errorf("json = %d\n%s", code, out)
	}
}
