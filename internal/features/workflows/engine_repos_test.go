package workflows

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
	"flint/internal/usage"
)

// A run across two repositories, api (the fixture's folder, the lead) and
// web, on the fake host: one joint group, steps that choose where they work.

const multiWorkflow = `## Plan

Plan the change in api and web.

## Both

Implement it everywhere.

## Web
repos: web

Do the web part.

## Test api
type: script
run: test
repo: api
parallel: tests

## Test web
type: script
run: test
repo: web
parallel: tests

## Review
type: review
repos: api

## Approve
type: gate
`

// twoRepos makes web the fixture's second open, trusted repository (its
// remote is acme/web; the fixture's own is acme/api) and returns its folder.
func (f *fixture) twoRepos() string {
	f.t.Helper()
	web := filepath.Join(tempDir(f.t), "web")
	if err := os.MkdirAll(web, 0o755); err != nil {
		f.t.Fatal(err)
	}
	f.h.SetRoots(f.root, web)
	f.h.SetTrusted(web)
	f.h.SetRepository(f.root, "git@github.com:acme/api.git")
	f.h.SetRepository(web, "git@github.com:acme/web.git")
	return web
}

// startMulti starts workflow across api and web.
func (f *fixture) startMulti(workflow, web string) RunView {
	f.t.Helper()
	v, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: workflow, Description: "Add a --verbose flag"})
	if err != nil {
		f.t.Fatal(err)
	}
	return v
}

func TestRunAcrossTwoRepositories(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	f.h.SetRunResult("test", feature.RunResult{ID: "run-t", Output: "ok"}, nil)
	v := f.startMulti("multi", web)

	// One joint group with a task per repository, the first the lead.
	calls := f.h.JointRequested()
	if len(calls) != 1 || len(calls[0].Reqs) != 2 || calls[0].Agent != "claude" || len(f.h.Requested()) != 0 {
		t.Fatalf("joint calls %+v", calls)
	}
	if calls[0].Reqs[0].Dir != f.root || calls[0].Reqs[1].Dir != web || !strings.HasPrefix(calls[0].Reqs[0].Origin, originPrefix+v.ID) {
		t.Errorf("requests %+v", calls[0].Reqs)
	}
	r, _ := f.e.get(v.ID)
	if len(r.Repos) != 2 || r.Repos[0].Name != "api" || r.Repos[1].Name != "web" || r.Repos[0].Task != r.Task || r.Repos[1].Task == "" || r.Repos[0].Dir != r.Dir {
		t.Fatalf("repos %+v, task %s", r.Repos, r.Task)
	}
	apiTask, webTask := r.Repos[0].Task, r.Repos[1].Task
	if v.Repos[1].Name != "web" || v.Repos[1].Branch == "" || v.Steps[2].Repos[0] != "web" || len(v.Steps[1].Repos) != 0 {
		t.Errorf("view repos %+v, steps %+v", v.Repos, v.Steps)
	}
	for _, task := range []string{apiTask, webTask} {
		if tr, ok := f.e.taskRun(task); !ok || tr.ID != v.ID {
			t.Errorf("taskRun(%s) = %+v, %v", task, tr, ok)
		}
	}

	// A step in all repositories: the lead's chat, which works in every worktree.
	f.finishFirst(v.ID, "RESULT: DONE")
	chat := f.chatOf(v.ID, 1)
	both := f.h.StepChats()[0]
	if both.Task != apiTask || both.Alone || !strings.Contains(both.Prompt, "===== Repositories =====\nThis run works in 2 repositories") ||
		!strings.Contains(both.Prompt, "repository api") || !strings.Contains(both.Prompt, "repository web") || !strings.Contains(both.Prompt, "Commit in each folder") {
		t.Errorf("step in all repositories: %+v", both)
	}
	f.finishChat(v.ID, 1, "RESULT: DONE")
	_ = chat

	// A step in web: its chat runs in web's worktree alone, with the others named as not part of it.
	f.chatOf(v.ID, 2)
	only := f.h.StepChats()[1]
	if only.Task != webTask || !only.Alone || !strings.Contains(only.Prompt, "one of them, your working directory") ||
		!strings.Contains(only.Prompt, "The run's other repositories (api) are not part of this step") {
		t.Errorf("step in web: %+v", only)
	}
	f.finishChat(v.ID, 2, "RESULT: DONE")

	// The same configuration in two repositories, at once: each in its own repository's task.
	r = f.waitFor(v.ID, "the tests", func(r Run) bool { return r.Current == 5 || r.Current == 6 })
	var tasks []string
	for _, c := range f.h.Runs() {
		tasks = append(tasks, c.Task)
	}
	slices.Sort(tasks)
	want := []string{apiTask, webTask}
	slices.Sort(want)
	if !slices.Equal(tasks, want) {
		t.Errorf("tests ran for %v, want %v", tasks, want)
	}

	// A review in api reads api's worktree alone.
	f.chatOf(v.ID, 5)
	review := f.h.StepChats()[2]
	if review.Task != apiTask || !review.Alone || !review.Reviewer {
		t.Errorf("review %+v", review)
	}
	f.finishChat(v.ID, 5, "RESULT: PASS")
	r = f.waitFor(v.ID, "the gate", func(r Run) bool { return r.State == StateWaiting })

	// Pull requests are offered once a repository has commits and no pull request.
	if slices.Contains(Actions(r), ActionPullRequests) {
		t.Error("pull requests offered without commits")
	}
	f.h.UpdateAgentTask(webTask, func(a *feature.AgentTask) { a.Ahead = 2 })
	views := f.api.Runs()
	if len(views) != 1 || !slices.Contains(views[0].Actions, ActionPullRequests) || views[0].Repos[1].Ahead != 2 {
		t.Fatalf("view %+v", views)
	}
	f.h.SetPullRequests([]feature.PullRequestResult{{Task: apiTask, Skipped: true, Error: "no commits beyond main"}, {Task: webTask, URL: "https://github.com/acme/web/pull/1"}}, nil)
	res, err := f.api.CreatePullRequests(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	pc := f.h.PullRequestCalls()
	if len(pc) != 1 || !slices.Equal(pc[0].Tasks, []string{apiTask, webTask}) || pc[0].Title != r.Title {
		t.Errorf("calls %+v", pc)
	}
	if len(res) != 2 || res[0].Repo != "api" || !res[0].Skipped || res[1].Repo != "web" || res[1].URL == "" {
		t.Errorf("results %+v", res)
	}

	// Once the last gate is approved the run is done and still offers them.
	f.h.UpdateAgentTask(webTask, func(a *feature.AgentTask) { a.PullRequest = "" })
	if err := f.api.Approve(v.ID); err != nil {
		t.Fatal(err)
	}
	f.waitFor(v.ID, "done", func(r Run) bool { return r.State == StateDone })
	if views := f.api.Runs(); len(views) != 1 || !slices.Contains(views[0].Actions, ActionPullRequests) {
		t.Errorf("a done run: %+v", views)
	}

	// A stopped run shows its repositories and offers them too.
	v2 := f.startMulti("multi", web)
	r2, _ := f.e.get(v2.ID)
	f.h.UpdateAgentTask(r2.Repos[1].Task, func(a *feature.AgentTask) { a.Ahead = 1 })
	if err := f.api.Stop(v2.ID); err != nil {
		t.Fatal(err)
	}
	for _, view := range f.api.Runs() {
		if view.ID == v2.ID && (view.State != StateStopped || view.Repos[1].Branch == "" || !slices.Contains(view.Actions, ActionPullRequests)) {
			t.Errorf("a stopped run: %+v", view)
		}
	}
}

func TestRunCostAcrossRepositories(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	r, _ := f.e.get(v.ID)
	chat := func(n int64) usage.Totals { return usage.Totals{InputTokens: n, OutputTokens: n} }
	// The lead's chat is shared by both tasks (counted once); web's own chat only under web.
	f.h.SetTaskUsage(r.Repos[0].Task, usage.TaskUsage{Chats: map[string]usage.Totals{"shared": chat(100)}, Total: chat(100)})
	f.h.SetTaskUsage(r.Repos[1].Task, usage.TaskUsage{Chats: map[string]usage.Totals{"shared": chat(100), "alone": chat(10)}, Total: chat(110)})
	cost, err := f.api.RunCost(v.ID)
	if err != nil {
		t.Fatal(err)
	}
	if cost.Total.InputTokens != 110 || cost.Other.InputTokens != 110 {
		t.Errorf("cost %+v", cost) // the shared chat once, web's own chat added
	}
}

func TestStartAcrossRepositoriesIsChecked(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	writeFile(t, filepath.Join(ProjectDir(f.root), "noscript.md"), "## Plan\n\nplan\n\n## Test\ntype: script\nrun: test\n")
	writeFile(t, filepath.Join(ProjectDir(f.root), "noreview.md"), "## Plan\n\nplan\n\n## Review\ntype: review\n")
	writeFile(t, filepath.Join(ProjectDir(f.root), "mobile.md"), "## Plan\n\nplan\n\n## Test\ntype: script\nrun: test\nrepo: mobile\n")
	writeFile(t, filepath.Join(ProjectDir(f.root), "codexweb.md"), "## Plan\n\nplan\n\n## Web\nagent: codex\nrepos: web\n\nweb\n\n## Both\nagent: codex\n\nboth\n")
	writeFile(t, filepath.Join(ProjectDir(f.root), "codexone.md"), "## Plan\n\nplan\n\n## Web\nagent: codex\nrepos: web\n\nweb\n")
	other := filepath.Join(tempDir(t), "other")
	if err := os.MkdirAll(other, 0o755); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(tempDir(t), "outside")
	if err := os.MkdirAll(outside, 0o755); err != nil {
		t.Fatal(err)
	}
	f.h.SetRoots(f.root, web, other)
	f.h.SetTrusted(other)
	f.h.SetRepository(other, "git@github.com:acme/web.git") // a second "web"

	cases := []struct {
		name     string
		workflow string
		repos    []string
		trust    bool
		err      string
	}{
		{"a script without repo", "noscript", []string{web}, true, "step Test: say which repository it runs in: repo: api or repo: web"},
		{"an unknown repository", "mobile", []string{web}, true, "step Test works in mobile, which this run does not work in: its repositories are api, web"},
		{"a step in several on Codex", "codexweb", []string{web}, true, "step Both works in every repository of the run, but codex runs on codex, which cannot work in several folders at once"},
		{"the same repository twice", "multi", []string{f.root}, true, "is the same repository as another folder"},
		{"outside the workspace", "multi", []string{outside}, true, "is not in an open workspace folder"},
		{"two named web", "multi", []string{web, other}, true, "two repositories of this run are called web"},
		{"too many", "multi", make([]string, MaxRepos), true, "at most"},
		{"a folder that is not a repository", "multi", []string{filepath.Join(f.root, "sub-not-open")}, true, "no such file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := f.api.Start(StartRequest{Dir: f.root, Repos: c.repos, Workflow: c.workflow, Description: "x"})
			if err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("err = %v, want %q", err, c.err)
			}
			if len(f.h.JointRequested()) != 0 || len(f.h.AllAgentTasks()) != 0 {
				t.Errorf("tasks were made: %+v", f.h.AllAgentTasks())
			}
		})
	}

	// An untrusted repository.
	f.h.SetUntrusted(web)
	if _, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: "multi", Description: "x"}); err == nil || !strings.Contains(err.Error(), "Restricted Mode") {
		t.Errorf("untrusted: %v", err)
	}
	f.h.SetTrusted(web)

	// A step in one repository may use any agent; a refused group creates no run.
	if v, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: "codexone", Description: "x"}); err != nil {
		t.Errorf("a Codex step in one repository: %v", err)
	} else if len(v.Repos) != 2 {
		t.Errorf("view %+v", v)
	}
	// A review without repos reads the lead's repository.
	if v, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: "noreview", Description: "x"}); err != nil {
		t.Errorf("a review without repos: %v", err)
	} else if got := v.Steps[1].Repos; len(got) != 1 || got[0] != "api" {
		t.Errorf("review repos %v", got)
	}
	f.h.SetCreateError(errors.New("boom"))
	if _, err := f.api.Start(StartRequest{Dir: f.root, Repos: []string{web}, Workflow: "multi", Description: "x"}); err == nil {
		t.Error("a refused group started")
	}
	if n := len(f.e.list()); n != 2 {
		t.Errorf("%d runs after a refusal, want the 2 that started", n)
	}
}

// A run in one repository takes a file with repos and repo as long as they
// name that repository, and drops them.
func TestKeysInARunInOneRepository(t *testing.T) {
	f := newFixture(t)
	f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "api.md"), "## Plan\n\nplan\n\n## Test\ntype: script\nrun: test\nrepo: api\n")
	writeFile(t, filepath.Join(ProjectDir(f.root), "web.md"), "## Plan\n\nplan\n\n## Test\ntype: script\nrun: test\nrepo: web\n")
	v, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "api", Description: "x"})
	if err != nil || len(v.Repos) != 0 {
		t.Fatalf("matching name: %+v, %v", v, err)
	}
	r, _ := f.e.get(v.ID)
	if len(r.Repos) != 0 || r.Steps[1].Repo != "" {
		t.Errorf("run %+v", r)
	}
	if len(f.h.Requested()) != 1 || len(f.h.JointRequested()) != 0 {
		t.Errorf("tasks: %+v", f.h.Requested())
	}
	if _, err := f.api.Start(StartRequest{Dir: f.root, Workflow: "web", Description: "x"}); err == nil || !strings.Contains(err.Error(), "its repositories are api") {
		t.Errorf("another name: %v", err)
	}
}

// Artifacts are checked in the step's first repository.
func TestArtifactsAcrossRepositories(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "art.md"),
		"## Plan\n\nplan\n\n## Out\nrepos: web, api\nartifacts: OUT.md\n\nwrite it\n\n## Out api\nrepos: api\nartifacts: OUT.md\n\nwrite it\n")
	v := f.startMulti("art", web)
	r, _ := f.e.get(v.ID)
	for _, task := range r.tasks() {
		if err := os.MkdirAll(f.h.AllAgentTasks()[task].Worktree, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	apiWT, webWT := f.h.AllAgentTasks()[r.Repos[0].Task].Worktree, f.h.AllAgentTasks()[r.Repos[1].Task].Worktree
	writeFile(t, filepath.Join(apiWT, "OUT.md"), "in api\n")
	ctx := context.Background()
	// Step 1 names web first: the file must be in web.
	if _, release, err := f.e.checkArtifacts(ctx, r, 1); err == nil || !strings.Contains(err.Error(), "OUT.md") {
		t.Errorf("a file in the other repository counted: %v", err)
	} else {
		release()
	}
	writeFile(t, filepath.Join(webWT, "OUT.md"), "in web\n")
	kept, release, err := f.e.checkArtifacts(ctx, r, 1)
	if err != nil || len(kept) != 1 || kept[0].Repo != "web" {
		t.Fatalf("artifacts %+v, %v", kept, err)
	}
	release()
	kept, release, err = f.e.checkArtifacts(ctx, r, 2)
	if err != nil || len(kept) != 1 || kept[0].Repo != "api" {
		t.Fatalf("artifacts %+v, %v", kept, err)
	}
	release()
	// Later prompts say where the file is.
	r.Records[1].State, r.Records[1].Artifacts = StepDone, []Artifact{{Path: "OUT.md", Repo: "web"}}
	if got := filesBlock(r, 2); !strings.Contains(got, "- OUT.md (from Out, in web)") {
		t.Errorf("files block %q", got)
	}
}

// A condition on changed files reads the step's repositories only.
func TestConditionAcrossRepositories(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "cond.md"),
		"## Plan\n\nplan\n\n## Web docs\nrepos: web\nif: changed docs/**\n\nw\n\n## All docs\nif: changed docs/**\n\na\n")
	v := f.startMulti("cond", web)
	r, _ := f.e.get(v.ID)
	apiWT, webWT := f.h.AllAgentTasks()[r.Repos[0].Task].Worktree, f.h.AllAgentTasks()[r.Repos[1].Task].Worktree
	changed := map[string][]string{apiWT: {"docs/a.md"}, webWT: {"src/main.go"}}
	f.e.changedPaths = func(_ context.Context, wt, _ string) ([]string, error) { return changed[wt], nil }
	cs := &changeSet{e: f.e}
	if c := f.e.evalCondition(context.Background(), r, 1, cs); c.holds || !strings.Contains(c.why, "no changed file matches docs/**") {
		t.Errorf("web only: %+v", c)
	}
	if c := f.e.evalCondition(context.Background(), r, 2, cs); !c.holds {
		t.Errorf("all repositories: %+v", c)
	}
	changed[webWT] = []string{"docs/w.md"}
	if c := f.e.evalCondition(context.Background(), r, 1, &changeSet{e: f.e}); !c.holds {
		t.Errorf("web changed: %+v", c)
	}
	// Flint cannot tell for one repository: the step runs, with it named.
	f.e.changedPaths = func(_ context.Context, wt, _ string) ([]string, error) {
		if wt == webWT {
			return nil, errors.New("git failed")
		}
		return nil, nil
	}
	if c := f.e.evalCondition(context.Background(), r, 2, &changeSet{e: f.e}); !c.holds || !strings.HasPrefix(c.note, "web: could not tell which files changed") {
		t.Errorf("unreadable: %+v", c)
	}
}

func TestRunChanges(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	r, _ := f.e.get(v.ID)
	f.h.UpdateAgentTask(r.Repos[1].Task, func(a *feature.AgentTask) { a.Ahead = 3 })
	f.e.changedPaths = func(_ context.Context, wt, base string) ([]string, error) {
		if strings.Contains(wt, "web") {
			return []string{"a", "b"}, nil
		}
		return nil, nil
	}
	got, err := f.api.RunChanges(v.ID)
	if err != nil || len(got) != 2 || got[0].Files != 0 || got[1].Files != 2 || got[1].Ahead != 3 || got[0].Repo != "api" {
		t.Fatalf("changes %+v, %v", got, err)
	}
	single := f.start("feature")
	if _, err := f.api.RunChanges(single.ID); err == nil {
		t.Error("changes of a run in one repository")
	}
	if _, err := f.api.CreatePullRequests(single.ID); err == nil || !strings.Contains(err.Error(), "one repository") {
		t.Errorf("pull requests of a run in one repository: %v", err)
	}
	if _, err := f.api.CreatePullRequests(v.ID); err == nil || !strings.Contains(err.Error(), "taking a step") {
		t.Errorf("pull requests while a step runs: %v", err)
	}
}

// A task removed while the run goes on fails the next step that needs every
// repository, instead of dropping the repository from it.
func TestStepFailsWhenARepositoryTaskIsRemoved(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	r, _ := f.e.get(v.ID)
	f.h.RemoveAgentTask(r.Repos[1].Task)
	f.finishFirst(v.ID, "RESULT: DONE")
	r = f.waitFor(v.ID, "the failed step", func(r Run) bool { return r.State == StateFailed })
	if !strings.Contains(r.Error, "the agent task of web was removed") || len(f.h.StepChats()) != 0 {
		t.Errorf("error %q, chats %d", r.Error, len(f.h.StepChats()))
	}
}
