package workflows

import (
	"slices"
	"strings"
	"testing"

	"flint/internal/feature"
)

// multiRun is a stored run across api and web whose steps are those of
// multiWorkflow, resolved.
func multiRun(t *testing.T) Run {
	t.Helper()
	w, err := Parse("multi", []byte(multiWorkflow))
	if err != nil {
		t.Fatal(err)
	}
	steps, err := Resolve(w, func(string) (Workflow, bool) { return Workflow{}, false })
	if err != nil {
		t.Fatal(err)
	}
	r := NewRun("0123456789abcdef", "multi", steps, "Add it", "claude", "/src/api", 100)
	r.Task = "0000000000000001"
	r.Repos = []RunRepo{{Name: "api", Dir: "/src/api", Task: "0000000000000001"}, {Name: "web", Dir: "/src/web", Task: "0000000000000002"}}
	return r
}

func TestStepRepos(t *testing.T) {
	r := multiRun(t)
	cases := []struct {
		step      int
		repos     []int
		work, cht string
		alone     bool
	}{
		{0, []int{0, 1}, "0000000000000001", "0000000000000001", false}, // Plan: all
		{1, []int{0, 1}, "0000000000000001", "0000000000000001", false}, // Both
		{2, []int{1}, "0000000000000002", "0000000000000002", true},     // Web
		{3, []int{0}, "0000000000000001", "0000000000000001", true},     // Test api (repo)
		{4, []int{1}, "0000000000000002", "0000000000000002", true},     // Test web
		{5, []int{0}, "0000000000000001", "0000000000000001", true},     // Review
		{6, []int{0, 1}, "0000000000000001", "0000000000000001", false}, // Approve
	}
	for _, c := range cases {
		if got := r.stepRepos(c.step); !slices.Equal(got, c.repos) {
			t.Errorf("step %d: repos %v, want %v", c.step, got, c.repos)
		}
		if got := r.workTask(c.step); got != c.work {
			t.Errorf("step %d: work task %s, want %s", c.step, got, c.work)
		}
		if got := r.chatTask(c.step); got != c.cht || r.stepAlone(c.step) != c.alone {
			t.Errorf("step %d: chat task %s alone %v, want %s %v", c.step, got, r.stepAlone(c.step), c.cht, c.alone)
		}
	}
	r.Steps[1].Repos = []string{"web", "api"}
	if got := r.workTask(1); got != "0000000000000002" || r.chatTask(1) != r.Task {
		t.Errorf("a step in web and api: work %s, chat %s", got, r.chatTask(1))
	}
	one := r
	one.Repos = nil
	if one.stepRepos(2) != nil || one.workTask(2) != one.Task || one.stepAlone(2) || !slices.Equal(one.tasks(), []string{one.Task}) {
		t.Error("a run in one repository")
	}
}

func TestReposLost(t *testing.T) {
	const reason = "the worktree of web is gone"
	r := multiRun(t)
	// A step that is running fails, attempts kept.
	running := r.Started(101)
	if _, ok := running.Next(); ok {
		t.Fatal("started")
	}
	got := running.ReposLost(reason, 102)
	if got.State != StateFailed || got.Error != reason || got.Records[0].State != StepFailed || got.Records[0].Attempts != running.Records[0].Attempts {
		t.Errorf("running: %s %q %+v", got.State, got.Error, got.Records[0])
	}
	// A run between steps, paused, and waiting at a gate: failed with the reason.
	paused, err := r.Pause(101)
	if err != nil {
		t.Fatal(err)
	}
	for name, in := range map[string]Run{"pending": r, "paused": paused, "waiting": func() Run { w := r; w.State = StateWaiting; return w }()} {
		if got := in.ReposLost(reason, 103); got.State != StateFailed || got.Error != reason || got.Updated != 103 {
			t.Errorf("%s: %s %q", name, got.State, got.Error)
		}
	}
	// Failed for another reason: the reason is replaced; over or single: untouched.
	if f := running.Interrupted(102).ReposLost(reason, 103); f.Error != reason {
		t.Errorf("failed: %q", f.Error)
	}
	done := r
	done.State = StateDone
	single := r
	single.Repos = nil
	if got := done.ReposLost(reason, 104); got.State != StateDone || single.ReposLost(reason, 104).State != StateRunning {
		t.Error("an over run or a run in one repository was failed")
	}
}

func TestValidRunRepos(t *testing.T) {
	r := multiRun(t)
	if err := validRun(r); err != nil {
		t.Fatalf("a valid run: %v", err)
	}
	cases := []struct {
		name string
		edit func(r *Run)
		err  string
	}{
		{"one repository listed", func(r *Run) { r.Repos = r.Repos[:1] }, "1 repositories"},
		{"eleven", func(r *Run) {
			for len(r.Repos) < 11 {
				n := string(rune('a' + len(r.Repos)))
				r.Repos = append(r.Repos, RunRepo{Name: "r" + n, Dir: "/src/" + n, Task: "00000000000000" + string(rune('1'+len(r.Repos)%9)) + n})
			}
		}, "11 repositories"},
		{"bad name", func(r *Run) { r.Repos[1].Name = "Web!" }, "invalid repository name"},
		{"same name", func(r *Run) { r.Repos[1].Name = "api" }, "invalid repository name"},
		{"relative checkout", func(r *Run) { r.Repos[1].Dir = "web" }, "invalid repository checkout"},
		{"bad task", func(r *Run) { r.Repos[1].Task = "x" }, "invalid repository task"},
		{"same task", func(r *Run) { r.Repos[1].Task = r.Repos[0].Task }, "invalid repository task"},
		{"lead is not the run's task", func(r *Run) { r.Repos[0].Task = "0000000000000009" }, "first repository"},
		{"lead's checkout", func(r *Run) { r.Dir = "/src/other" }, "first repository"},
		{"a step names another repository", func(r *Run) { r.Steps[2].Repos = []string{"mobile"} }, "which the run does not work in"},
		{"a script without repo", func(r *Run) { r.Steps[3].Repo = "" }, "script without repo"},
		{"a review of both", func(r *Run) { r.Steps[5].Repos = []string{"api", "web"} }, "does not name one repository"},
		{"a bad name in a step", func(r *Run) { r.Steps[2].Repos = []string{"A b"} }, "invalid repository name"},
		{"names in a run in one repository", func(r *Run) { r.Repos = nil }, "names repositories, but the run has one"},
		{"repos on a script", func(r *Run) { r.Steps[3].Repos = []string{"api"} }, "use repo"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := multiRun(t)
			c.edit(&r)
			if err := validRun(r); err == nil || !strings.Contains(err.Error(), c.err) {
				t.Errorf("err = %v, want %q", err, c.err)
			}
		})
	}
	// A run in one repository, as stored before this existed, is valid.
	single := r
	single.Repos = nil
	for i := range single.Steps {
		single.Steps[i].Repos, single.Steps[i].Repo, single.Steps[i].Parallel = nil, "", ""
	}
	if err := validRun(single); err != nil {
		t.Errorf("a run without repos: %v", err)
	}
}

func TestReposBlock(t *testing.T) {
	r := multiRun(t)
	tasks := map[string]feature.AgentTask{
		"0000000000000001": {Worktree: "/src/api.worktrees/x", Branch: "flint/x", Base: "main"},
		"0000000000000002": {Worktree: "/src/web.worktrees/x", Branch: "flint/x", Base: "develop"},
	}
	all := reposBlock(r, 1, tasks)
	for _, want := range []string{
		"===== Repositories =====\nThis run works in 2 repositories, each in its own worktree on its own branch. This step works in:\n",
		"- /src/api.worktrees/x (your working directory): repository api, branch flint/x (from main)\n",
		"- /src/web.worktrees/x: repository web, branch flint/x (from develop)\n",
		"Commit in each folder on its own branch.\n",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("all repositories: missing %q in\n%s", want, all)
		}
	}
	if strings.Contains(all, "not part of this step") {
		t.Errorf("a step in all repositories names others:\n%s", all)
	}
	web := reposBlock(r, 2, tasks)
	if !strings.Contains(web, "one of them, your working directory:\n- /src/web.worktrees/x (your working directory): repository web") ||
		!strings.Contains(web, "The run's other repositories (api) are not part of this step: do not change them.") {
		t.Errorf("a step in web:\n%s", web)
	}
	review := reposBlock(r, 5, tasks)
	if strings.Contains(review, "Commit in each folder") || !strings.Contains(review, "repository api") {
		t.Errorf("a review:\n%s", review)
	}
	single := r
	single.Repos = nil
	if reposBlock(single, 1, tasks) != "" || stepPromptWith(single, 1, true, "") != stepPrompt(single, 1, true) {
		t.Error("a run in one repository got a repositories section")
	}
	// The section comes after the intro and before the step's text.
	p := stepPromptWith(r, 2, true, web)
	if i, j, k := strings.Index(p, promptHead), strings.Index(p, promptRepos), strings.Index(p, promptStep); !(i < j && j < k) {
		t.Errorf("section order %d %d %d", i, j, k)
	}
}

func TestRunViewRepos(t *testing.T) {
	r := multiRun(t)
	tasks := map[string]feature.AgentTask{
		"0000000000000001": {State: "working", Branch: "flint/x", Base: "main", Worktree: "/w/api", Ahead: 0},
		"0000000000000002": {State: "finished", Branch: "flint/x", Base: "main", Worktree: "/w/web", Ahead: 2, PullRequest: ""},
	}
	v := withRepos(runView(r, "working"), r, tasks)
	if len(v.Repos) != 2 || v.Repos[1].Name != "web" || v.Repos[1].Ahead != 2 || v.Repos[0].TaskState != "working" {
		t.Errorf("repos %+v", v.Repos)
	}
	if v.Steps[2].Repos[0] != "web" || len(v.Steps[1].Repos) != 0 || v.Steps[3].Repos[0] != "api" {
		t.Errorf("steps %+v", v.Steps)
	}
	if slices.Contains(v.Actions, ActionPullRequests) {
		t.Error("pull requests offered while a step runs")
	}
	r.State = StateWaiting
	if v := withRepos(runView(r, "working"), r, tasks); !slices.Contains(v.Actions, ActionPullRequests) {
		t.Errorf("actions %v", v.Actions)
	}
	r.State = StateDone
	if v := withRepos(runView(r, ""), r, tasks); !slices.Contains(v.Actions, ActionPullRequests) {
		t.Errorf("a done run: actions %v", v.Actions)
	}
	r.State = StateStopped
	if v := withRepos(runView(r, ""), r, tasks); !slices.Contains(v.Actions, ActionPullRequests) || v.Repos[1].Branch == "" {
		t.Errorf("a stopped run: actions %v, repos %+v", v.Actions, v.Repos)
	}
	r.State = StateWaiting
	tasks["0000000000000002"] = feature.AgentTask{Ahead: 2, PullRequest: "https://x/y/pull/1"}
	if v := withRepos(runView(r, "working"), r, tasks); slices.Contains(v.Actions, ActionPullRequests) {
		t.Error("pull requests offered when each has one")
	}
	single := r
	single.Repos = nil
	if v := withRepos(runView(single, ""), single, tasks); len(v.Repos) != 0 || v.Repos == nil {
		t.Errorf("a run in one repository: %+v", v.Repos)
	}
}

// A step in several repositories is not handed to a fallback agent that
// works in one folder only; a step in one repository is.
func TestFallbackIgnoresStepsInSeveralRepositories(t *testing.T) {
	avail := []string{"claude", "codex"}
	solo := policy{fallback: "codex", available: avail, fallbackSolo: true}
	cases := []struct {
		name     string
		step     int
		p        policy
		fallback bool
	}{
		{"all repositories, Codex", 0, solo, false},
		{"one repository, Codex", 2, solo, true},
		{"all repositories, Claude Code", 0, policy{fallback: "codex", available: avail}, true},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := multiRun(t)
			for r.Current != c.step {
				r = r.Started(101)
				r = r.Passed("", 102)
			}
			r = r.Started(103)
			got := limited(r, LimitAgent, "limit", c.p, 1000)
			if c.fallback != (got.Hold == nil && got.Records[c.step].Agent == "codex") {
				t.Errorf("hold %+v agent %q", got.Hold, got.Records[c.step].Agent)
			}
			if !c.fallback && (got.Hold == nil || !slices.ContainsFunc(got.Log, func(e LogEntry) bool { return strings.Contains(e.Text, "several repositories") })) {
				t.Errorf("hold %+v log %+v", got.Hold, got.Log)
			}
		})
	}
}
