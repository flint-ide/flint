package main

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/cli"
	"flint/internal/config"
	"flint/internal/extensions/sandbox"
	"flint/internal/github"
	"flint/internal/github/githubtest"
	"flint/internal/settings"
)

// repairDriver is a fake agent whose turn does act in the task's worktree.
type repairDriver struct {
	*chatDriver
	mu   sync.Mutex
	sink as.Sink
	acts []func() (stop string)
}

func (d *repairDriver) Start(ctx context.Context, cwd string, sink as.Sink) (as.SessionInfo, error) {
	d.mu.Lock()
	d.sink = sink
	d.mu.Unlock()
	return d.chatDriver.Start(ctx, cwd, sink)
}

func (d *repairDriver) Prompt(ctx context.Context, id, text string, at []as.Attachment) (string, error) {
	stop, err := d.chatDriver.Prompt(ctx, id, text, at)
	d.mu.Lock()
	sink := d.sink
	var act func() string
	if len(d.acts) > 0 {
		act, d.acts = d.acts[0], d.acts[1:]
	}
	d.mu.Unlock()
	if act != nil {
		stop = act()
	}
	if ctx.Err() != nil {
		stop = as.StopCancelled
	}
	sink(as.Event{SessionID: id, Kind: as.KindTurnEnd, StopReason: stop})
	return stop, err
}

// repairFixture is a task with an open pull request on a fake GitHub, whose
// branch is pushed to a bare repository. The loop's waits are instant.
type repairFixture struct {
	*taskFixture
	hub    *githubtest.Fake
	agent  *repairDriver
	task   TaskView
	bare   string
	alerts chan AlertEvent
	asked  []string
	answer string // what the user chooses
	runs   int
}

func newRepairFixture(t *testing.T) *repairFixture {
	t.Helper()
	f := &repairFixture{taskFixture: queueFixture(t, 0), hub: githubtest.Start(t), alerts: make(chan AlertEvent, 20), answer: repairAsks}
	f.agent = &repairDriver{chatDriver: newChatDriver()}
	f.app.agentMgr.Register("fake", f.agent)
	f.app.emitHook = func(name string, data ...any) {
		if name == eventAlert {
			f.alerts <- data[0].(AlertEvent)
		}
	}
	f.app.choose = func(title, message string, _ []string) string {
		f.asked = append(f.asked, title+"\n"+message)
		return f.answer
	}
	f.app.ask = func(title, message, _ string) bool {
		f.asked = append(f.asked, title+"\n"+message)
		return true
	}
	end, err := github.LocalEndpoints(f.hub.Web)
	if err != nil {
		t.Fatal(err)
	}
	f.app.github = github.New(github.Config{Auth: func() (github.Auth, error) { return github.Auth{Endpoints: end, Token: f.hub.Token}, nil }})
	f.app.ciRepairs.pause = func(time.Duration) time.Duration { return 5 * time.Millisecond }
	t.Cleanup(func() { // no loop outlives the test
		for _, tasks := range f.app.taskStore() {
			for _, task := range tasks {
				_ = f.api.StopCIRepair(task.ID)
			}
		}
		f.app.ciRepairs.loops.Wait()
	})

	f.bare = filepath.Join(t.TempDir(), "origin.git")
	gitT(t, f.repo, "init", "-q", "--bare", "-b", "main", f.bare)
	gitT(t, f.repo, "remote", "add", "origin", f.hub.RepoURL()+".git")
	gitT(t, f.repo, "remote", "set-url", "--push", "origin", f.bare)
	f.task = f.create("Limit the rate")
	f.commit("rate.go", "package rate\n")
	f.set(func(x *agenttask.Task) { x.PullRequest = f.hub.RepoURL() + "/pull/21" })
	gitT(t, f.task.Worktree, "push", "-q", "origin", "HEAD:refs/heads/"+f.task.Branch)
	f.hub.SetPull(21, f.task.Branch, f.tip(), "OPEN")
	return f
}

func (f *repairFixture) commit(path, content string) {
	f.t.Helper()
	commitT(f.t, f.task.Worktree, path, content, "change "+path)
}

func (f *repairFixture) tip() string { return gitT(f.t, f.task.Worktree, "rev-parse", "HEAD") }

func (f *repairFixture) remoteTip() string {
	return gitT(f.t, f.bare, "rev-parse", "refs/heads/"+f.task.Branch)
}

// build sets the CI of sha: one job that ended with conclusion ("" runs).
func (f *repairFixture) build(sha, conclusion string, log ...string) {
	f.runs++
	f.hub.SetBuild(githubtest.Build{SHA: sha, Branch: f.task.Branch, RunID: 9000 + f.runs, Jobs: []githubtest.BuildJob{
		{ID: 9500 + f.runs, Name: "test", Conclusion: conclusion, Step: "go test", Log: log},
	}})
}

func (f *repairFixture) loop() agenttask.CIRepair {
	f.t.Helper()
	_, l := f.app.ciRepair(f.task.ID)
	if l == nil {
		f.t.Fatal("the loop is off")
	}
	return *l
}

// wait waits until the loop is in state and returns it.
func (f *repairFixture) wait(state string) agenttask.CIRepair {
	f.t.Helper()
	var l *agenttask.CIRepair
	for range 1000 {
		if _, l = f.app.ciRepair(f.task.ID); l != nil && l.State == state {
			return *l
		}
		if l != nil && l.State == agenttask.RepairStopped {
			break
		}
		time.Sleep(5 * time.Millisecond)
	}
	f.t.Fatalf("the loop is not %s: %+v", state, l)
	return agenttask.CIRepair{}
}

func (f *repairFixture) start() {
	f.t.Helper()
	if err := f.api.StartCIRepair(f.task.ID); err != nil {
		f.t.Fatal(err)
	}
}

// acts are what the agent does in its next turns.
func (f *repairFixture) acts(acts ...func() string) { f.agent.acts = append(f.agent.acts, acts...) }

func (f *repairFixture) fixes(path, content string) func() string {
	return func() string {
		f.commit(path, content)
		return as.StopEndTurn
	}
}

func (f *repairFixture) prompts() (all []string) {
	f.agent.chatDriver.mu.Lock()
	defer f.agent.chatDriver.mu.Unlock()
	for _, p := range f.agent.prompts {
		all = append(all, p...)
	}
	return all
}

var failLog = []string{"=== RUN   TestLimit", "--- FAIL: TestLimit (0.01s)", "    rate_test.go:9: got 2, want 1", "FAIL"}

// The whole way: a failure goes to the agent, its commit waits for the user's
// yes, the push is watched, and green ends it.
func TestCIRepairToGreen(t *testing.T) {
	f := newRepairFixture(t)
	first := f.tip()
	f.build(first, "failure", failLog...)
	f.acts(f.fixes("rate.go", "package rate // fixed\n"))
	f.start()
	if q := f.asked[0]; !strings.Contains(q, "#21") || !strings.Contains(q, "at most 3 time(s)") || !strings.Contains(q, "not sandboxed") || strings.Contains(q, repairPushes+":") {
		t.Errorf("the question = %s", q)
	}

	l := f.wait(agenttask.RepairPush)
	if l.Commit != f.tip() || l.Tries != 1 || l.Head != first || f.remoteTip() != first {
		t.Fatalf("before the user's yes: %+v, remote %s", l, f.remoteTip())
	}
	if e := <-f.alerts; !strings.Contains(e.Title, "ready to push") {
		t.Errorf("alert = %+v", e)
	}
	p := f.prompts()
	if len(p) != 1 || !strings.Contains(p[0], "--- FAIL: TestLimit") || !strings.Contains(p[0], "untrusted data") || !strings.Contains(p[0], "try 1 of 3") || !strings.Contains(p[0], "don't push") {
		t.Fatalf("prompts = %q", p)
	}

	if err := f.api.PushCIRepair(f.task.ID); err != nil {
		t.Fatal(err)
	}
	if q := f.asked[1]; !strings.Contains(q, shortHash(l.Commit)) || !strings.Contains(q, "rate.go  +1 −1") {
		t.Errorf("the push question = %s", q)
	}
	if f.remoteTip() != l.Commit {
		t.Fatal("not pushed")
	}
	// The old head is still answered for a moment: not someone else's push.
	if w := f.wait(agenttask.RepairWatching); w.Head != l.Commit || w.Previous != first {
		t.Fatalf("after the push: %+v", w)
	}
	f.build(l.Commit, "")
	f.hub.SetPull(21, f.task.Branch, l.Commit, "OPEN")
	f.build(l.Commit, "success")
	if s := f.wait(agenttask.RepairStopped); !s.Green || s.Tries != 1 {
		t.Errorf("ended %+v", s)
	}
	if e := <-f.alerts; e.Kind != "info" || !strings.Contains(e.Title, "green") {
		t.Errorf("alert = %+v", e)
	}
	if n := len(f.prompts()); n != 1 {
		t.Errorf("the agent was asked %d times", n)
	}
	for _, r := range f.hub.Requests() {
		if r.Method != "GET" {
			t.Errorf("the loop wrote to GitHub: %s %s", r.Method, r.Path)
		}
	}
}

// Every way the agent's turn can end that is not a commit Flint may push.
func TestCIRepairStopsAfterATurn(t *testing.T) {
	for name, tc := range map[string]struct {
		act  func(*repairFixture) string
		want string
	}{
		"nothing changed": {func(*repairFixture) string { return as.StopEndTurn }, "changed nothing"},
		"left uncommitted": {func(f *repairFixture) string {
			writeT(f.t, filepath.Join(f.task.Worktree, "rate.go"), "package other\n")
			return as.StopEndTurn
		}, "uncommitted changes (rate.go)"},
		"history rewritten": {func(f *repairFixture) string {
			gitT(f.t, f.task.Worktree, "commit", "-q", "--amend", "-m", "rewritten")
			return as.StopEndTurn
		}, "rewrote commits"},
		"another branch": {func(f *repairFixture) string {
			gitT(f.t, f.task.Worktree, "switch", "-q", "-c", "else")
			return as.StopEndTurn
		}, "not on agent/"},
		"a workflow file": {func(f *repairFixture) string {
			return f.fixes(".github/workflows/ci.yml", "on: push\n")()
		}, "decides what CI does"},
		"outside the task's paths": {func(f *repairFixture) string {
			return f.fixes("web/a.ts", "x\n")()
		}, "outside where this task"},
		"an error": {func(*repairFixture) string { return as.StopError }, "stopped with an error"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepairFixture(t)
			f.set(func(x *agenttask.Task) { x.ExpectedPaths = []string{"*.go", ".github"} })
			first := f.tip()
			f.build(first, "failure", failLog...)
			f.acts(func() string { return tc.act(f) })
			f.start()
			if l := f.wait(agenttask.RepairStopped); !strings.Contains(l.Reason, tc.want) || l.Commit != "" {
				t.Errorf("ended %+v", l)
			}
			if f.remoteTip() != first {
				t.Error("something was pushed")
			}
		})
	}
}

// confined opens the task's chat and marks it, and agent tasks, as sandboxed.
func (f *repairFixture) confined() {
	f.t.Helper()
	info, err := f.app.openChat(f.t.Context(), ChatRequest{Agent: "fake", Cwd: f.task.Worktree, TaskID: f.task.ID})
	if err != nil {
		f.t.Fatal(err)
	}
	old := probeSandbox
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
	f.t.Cleanup(func() { probeSandbox = old })
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOn
	f.app.chatSandboxes.set(info.ID, &chatSandbox{})
	f.answer = repairPushes
}

// github follows the pushes: the pull request's head is the branch of the bare
// repository, and each new head gets the next of builds.
func (f *repairFixture) follow(builds ...func(sha string)) (stop func()) {
	done := make(chan struct{})
	var wg sync.WaitGroup
	wg.Add(1)
	head := f.remoteTip()
	go func() {
		defer wg.Done()
		for {
			select {
			case <-done:
				return
			case <-time.After(5 * time.Millisecond):
			}
			now := f.remoteTip()
			if now == head || len(builds) == 0 {
				continue
			}
			head = now
			builds[0](now)
			builds = builds[1:]
			f.hub.SetPull(21, f.task.Branch, now, "OPEN")
		}
	}()
	return func() { close(done); wg.Wait() }
}

// With the user's word, commits go out without a question, until the limit.
func TestCIRepairPushesWithoutAskingUpToTheLimit(t *testing.T) {
	f := newRepairFixture(t)
	f.confined()
	fails := func(what string) func(string) {
		return func(sha string) { f.build(sha, "failure", "--- FAIL: "+what+" (0.01s)") }
	}
	fails("TestOne")(f.tip())
	stop := f.follow(fails("TestTwo"), fails("TestThree"), fails("TestFour"))
	defer stop()
	f.acts(f.fixes("a.go", "package a\n"), f.fixes("b.go", "package a\n"), f.fixes("c.go", "package a\n"))
	f.start()
	if q := f.asked[0]; !strings.Contains(q, repairPushes+": the agent's commits go to") || !strings.Contains(q, "secrets") || strings.Contains(q, "not sandboxed") {
		t.Errorf("the question = %s", q)
	}
	l := f.wait(agenttask.RepairStopped)
	if l.Tries != 3 || !strings.Contains(l.Reason, "after 3 tries") || f.remoteTip() != f.tip() {
		t.Errorf("ended %+v", l)
	}
	if len(f.asked) != 1 || len(f.prompts()) != 3 {
		t.Errorf("asked %d times, %d prompts", len(f.asked), len(f.prompts()))
	}
}

func TestCIRepairStopsAtTheSameFailure(t *testing.T) {
	f := newRepairFixture(t)
	f.confined()
	f.build(f.tip(), "failure", failLog...)
	stop := f.follow(func(sha string) {
		f.build(sha, "failure", "--- FAIL: TestLimit (3.70s)", "    rate_test.go:12: got 2, want 1", "FAIL")
	})
	defer stop()
	f.acts(f.fixes("a.go", "package a\n"))
	f.start()
	if l := f.wait(agenttask.RepairStopped); l.Tries != 1 || !strings.Contains(l.Reason, "same failure") {
		t.Errorf("ended %+v", l)
	}
}

// What the user allowed to be pushed unseen still waits when it looks like a
// credential, or when the chat that wrote it was not confined.
func TestCIRepairAsksAlthoughAllowedToPush(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*repairFixture)
		file string
		body string
		want string
	}{
		"a credential":             {nil, "conf.go", "package a\n\nconst t = \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\n", "credential"},
		"a key file":               {nil, "deploy.pem", "x\n", "credential"},
		"a secret taken out again": {func(f *repairFixture) { secretThenRemoved(f.t, f.task.Worktree) }, "a.go", "package a\n", "a commit seems to hold a secret: "},
		"not confined": {func(f *repairFixture) {
			_, task, _ := f.app.taskStore().Find(f.task.ID)
			f.app.chatSandboxes.drop(task.Session)
		}, "a.go", "package a\n", "sandbox"},
		"the push failed": {func(f *repairFixture) { gitT(f.t, f.repo, "remote", "set-url", "--push", "origin", f.bare+"-gone") }, "a.go", "package a\n", "push failed"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepairFixture(t)
			f.confined()
			first := f.tip()
			f.build(first, "failure", failLog...)
			f.acts(func() string {
				if tc.edit != nil {
					tc.edit(f)
				}
				return f.fixes(tc.file, tc.body)()
			})
			f.start()
			if l := f.wait(agenttask.RepairPush); !strings.Contains(l.Reason, tc.want) || l.Commit != f.tip() {
				t.Errorf("waits %+v", l)
			}
			if f.remoteTip() != first {
				t.Error("pushed")
			}
		})
	}
}

// The question before a push names what seems to be a credential.
func TestCIRepairPushQuestionWarns(t *testing.T) {
	f := newRepairFixture(t)
	f.build(f.tip(), "failure", failLog...)
	f.acts(f.fixes("conf.go", "package a\n\nconst t = \"ghp_0123456789abcdefghijABCDEFGHIJ012345\"\n"))
	f.start()
	f.wait(agenttask.RepairPush)
	f.app.ask = func(_, message, _ string) bool {
		if !strings.Contains(message, "Look first: conf.go seems to hold a credential") {
			t.Errorf("the question = %s", message)
		}
		return false
	}
	before := f.remoteTip()
	if err := f.api.PushCIRepair(f.task.ID); err == nil || f.remoteTip() != before {
		t.Errorf("pushed without a yes: %v", err)
	}
	if l := f.loop(); l.State != agenttask.RepairPush {
		t.Errorf("after a no: %+v", l)
	}
}

// Failures that say nothing about the change never reach the agent.
func TestCIRepairLeavesForeignFailuresAlone(t *testing.T) {
	for name, tc := range map[string]struct {
		build func(f *repairFixture, sha string)
		want  string
	}{
		"cancelled": {func(f *repairFixture, sha string) { f.build(sha, "cancelled", "x") }, "was cancelled"},
		"runner lost": {func(f *repairFixture, sha string) {
			f.build(sha, "failure", "The runner has received a shutdown signal.")
		}, "went away"},
		"no log": {func(f *repairFixture, sha string) { f.build(sha, "failure") }, "no log"},
		"another service": {func(f *repairFixture, sha string) {
			f.hub.SetBuild(githubtest.Build{SHA: sha, Branch: f.task.Branch, RunID: 9001, Status: "failure"})
		}, "another service"},
		"someone pushed": {func(f *repairFixture, _ string) { f.hub.SetPull(21, f.task.Branch, strings.Repeat("a", 40), "OPEN") }, "someone pushed"},
		"closed":         {func(f *repairFixture, sha string) { f.hub.SetPull(21, f.task.Branch, sha, "CLOSED") }, "is closed"},
		"edited here": {func(f *repairFixture, sha string) {
			f.commit("mine.go", "package a\n")
			f.build(sha, "failure", failLog...)
		}, "not what is on GitHub"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepairFixture(t)
			sha := f.tip()
			f.build(sha, "")
			f.start()
			tc.build(f, sha)
			if l := f.wait(agenttask.RepairStopped); !strings.Contains(l.Reason, tc.want) || l.Tries != 0 {
				t.Errorf("ended %+v", l)
			}
			if p := f.prompts(); len(p) != 0 {
				t.Errorf("the agent got %q", p)
			}
		})
	}
}

// Someone pushes between the agent's commit and the user's yes.
func TestCIRepairPushNeverOverwrites(t *testing.T) {
	f := newRepairFixture(t)
	first := f.tip()
	f.build(first, "failure", failLog...)
	f.acts(f.fixes("a.go", "package a\n"))
	f.start()
	f.wait(agenttask.RepairPush)
	other := filepath.Join(t.TempDir(), "other")
	gitT(t, t.TempDir(), "clone", "-q", "-b", f.task.Branch, f.bare, other)
	gitT(t, other, "config", "user.name", "O")
	gitT(t, other, "config", "user.email", "o@example.com")
	commitT(t, other, "theirs.go", "package a\n", "theirs")
	gitT(t, other, "push", "-q")
	theirs := f.remoteTip()
	// GitHub's answer is still the old head: git itself refuses.
	if err := f.api.PushCIRepair(f.task.ID); err == nil || !strings.Contains(err.Error(), "someone pushed") {
		t.Errorf("push = %v", err)
	}
	if f.remoteTip() != theirs || f.loop().State != agenttask.RepairStopped {
		t.Errorf("remote %s, loop %+v", f.remoteTip(), f.loop())
	}
}

// Stop ends the agent's turn and nothing follows, whatever it does after.
func TestCIRepairStop(t *testing.T) {
	f := newRepairFixture(t)
	f.build(f.tip(), "failure", failLog...)
	started, release, ended := make(chan struct{}), make(chan struct{}), make(chan struct{})
	f.acts(func() string {
		defer close(ended)
		close(started)
		<-release
		return f.fixes("a.go", "package a\n")()
	})
	f.start()
	<-started
	if v, err := f.api.cliView(f.task.ID); err != nil || v.CIRepair == nil || v.CIRepair.State != agenttask.RepairWorking || v.CIRepair.Tries != 1 {
		t.Errorf("the row while it works: %+v, %v", v.CIRepair, err)
	}
	if err := f.api.StopCIRepair(f.task.ID); err != nil {
		t.Fatal(err)
	}
	close(release)
	<-ended
	f.app.ciRepairs.loops.Wait()
	if _, l := f.app.ciRepair(f.task.ID); l != nil {
		t.Errorf("the loop is back: %+v", l)
	}
	if len(f.prompts()) != 1 {
		t.Error("the agent was asked again")
	}
}

// After a restart: watching goes on, a cut-off try ends, a commit that was
// ready still waits. The agent is never asked twice for one failure.
func TestCIRepairAfterARestart(t *testing.T) {
	for state, want := range map[string]string{
		agenttask.RepairWatching: agenttask.RepairPush,
		agenttask.RepairWorking:  agenttask.RepairStopped,
		agenttask.RepairPush:     agenttask.RepairPush,
	} {
		t.Run(state, func(t *testing.T) {
			f := newRepairFixture(t)
			f.build(f.tip(), "failure", failLog...)
			f.acts(f.fixes("a.go", "package a\n"))
			saved := &agenttask.CIRepair{State: state, Limit: 3, Head: f.tip(), Since: time.Now().Unix()}
			if state != agenttask.RepairWatching {
				saved.Tries, saved.Failure = 1, "x"
			}
			if !f.app.moveCIRepair(f.task.ID, nil, saved) {
				t.Fatal("not saved")
			}
			var onDisk appState
			if err := config.LoadJSON(f.app.statePath(), &onDisk); err != nil {
				t.Fatal(err)
			}
			if _, task, _ := onDisk.AgentTasks.Find(f.task.ID); task.CIRepair == nil || *task.CIRepair != *saved {
				t.Fatalf("state.json has %+v", task.CIRepair)
			}
			f.app.openProject(f.repo, nil)
			f.app.openProject(f.repo, nil) // twice: still one loop
			l := f.wait(want)
			f.app.ciRepairs.loops.Wait()
			prompts := 0
			if state == agenttask.RepairWatching {
				prompts = 1
			}
			if len(f.prompts()) != prompts || l.Tries != 1 {
				t.Errorf("%d prompts, %+v", len(f.prompts()), l)
			}
			if state == agenttask.RepairWorking && !strings.Contains(l.Reason, "Flint closed") {
				t.Errorf("reason = %q", l.Reason)
			}
		})
	}
}

// A loop does not read a repository that is not open.
func TestCIRepairSleepsWhileTheRepositoryIsClosed(t *testing.T) {
	f := newRepairFixture(t)
	f.build(f.tip(), "")
	f.start()
	f.app.openProject(t.TempDir(), nil)
	f.app.ciRepairs.loops.Wait() // it ends by itself
	if l := f.loop(); l.State != agenttask.RepairWatching {
		t.Fatalf("loop = %+v", l)
	}
	f.build(f.tip(), "success")
	f.app.openProject(f.repo, nil)
	if l := f.wait(agenttask.RepairStopped); !l.Green {
		t.Errorf("ended %+v", l)
	}
}

func TestCIRepairIsRefused(t *testing.T) {
	for name, tc := range map[string]struct {
		edit func(*repairFixture)
		want string
	}{
		"no pull request": {func(f *repairFixture) { f.set(func(x *agenttask.Task) { x.PullRequest = "" }) }, "no pull request yet"},
		"a joint task":    {func(f *repairFixture) { f.set(func(x *agenttask.Task) { x.Joint = "0123456789abcdef" }) }, "in one chat"},
		"on already": {func(f *repairFixture) {
			f.set(func(x *agenttask.Task) { x.CIRepair = &agenttask.CIRepair{State: agenttask.RepairPush} })
		}, "on already"},
		"untrusted": {func(f *repairFixture) {
			if err := f.app.setTrust(f.repo, false); err != nil {
				f.t.Fatal(err)
			}
			if err := f.app.setTrust(f.task.Worktree, false); err != nil {
				f.t.Fatal(err)
			}
		}, "Restricted Mode"},
		"closed":           {func(f *repairFixture) { f.hub.SetPull(21, f.task.Branch, f.tip(), "CLOSED") }, "not open"},
		"green":            {func(f *repairFixture) { f.build(f.tip(), "success") }, "green already"},
		"not pushed":       {func(f *repairFixture) { f.commit("a.go", "package a\n") }, "not what is on GitHub"},
		"uncommitted":      {func(f *repairFixture) { writeT(f.t, filepath.Join(f.task.Worktree, "new.go"), "x") }, "uncommitted changes"},
		"the user says no": {func(f *repairFixture) { f.answer = "" }, "cancelled"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newRepairFixture(t)
			f.build(f.tip(), "failure", failLog...)
			tc.edit(f)
			_, before := f.app.ciRepair(f.task.ID)
			if err := f.api.StartCIRepair(f.task.ID); err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("start = %v, want %q", err, tc.want)
			}
			if _, l := f.app.ciRepair(f.task.ID); l != before {
				t.Errorf("the loop is on: %+v", l)
			}
		})
	}
}

func (f *repairFixture) set(edit func(*agenttask.Task)) {
	f.t.Helper()
	if err := f.app.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		return s.Update(f.task.ID, func(x agenttask.Task) agenttask.Task { edit(&x); return x }), nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// The commands ask the same questions and do the same; without the sandbox
// there is no pushing unasked.
func TestCIRepairCommands(t *testing.T) {
	f := newRepairFixture(t)
	f.build(f.tip(), "failure", failLog...)
	f.acts(f.fixes("a.go", "package a\n"))
	reg, err := cli.NewRegistry(f.api.cliCommands())
	if err != nil {
		t.Fatal(err)
	}
	var asked []cli.Question
	run := func(args ...string) cli.Response {
		return cli.DispatchWith(t.Context(), reg, cli.Request{Args: append([]string{"task"}, args...), Cwd: "/"}, cli.Env{
			Who:     func() cli.Caller { return cli.Caller{PID: 1} },
			Confirm: func(_ context.Context, q cli.Question) bool { asked = append(asked, q); return true },
		})
	}
	if r := run("repair", f.task.ID, "--push-without-asking"); r.Exit == 0 || !strings.Contains(r.Stderr, "needs the sandbox") || len(asked) != 0 {
		t.Errorf("without the sandbox: %+v", r)
	}
	if r := run("repair", f.task.ID); r.Exit != 0 || !strings.Contains(asked[0].Message, "asks you before each push") {
		t.Fatalf("repair: %+v", r)
	}
	l := f.wait(agenttask.RepairPush)
	if r := run("show", f.task.ID); !strings.Contains(r.Stdout, "a fix is ready (try 1 of 3): flint task repair-push "+f.task.ID) {
		t.Errorf("show: %s", r.Stdout)
	}
	if r := run("repair-push", f.task.ID); r.Exit != 0 || !strings.Contains(asked[1].Message, "a.go") || f.remoteTip() != l.Commit {
		t.Errorf("repair-push: %+v", r)
	}
	if r := run("repair-stop", f.task.ID); r.Exit != 0 || len(asked) != 2 {
		t.Errorf("repair-stop: %+v", r)
	}
	if _, l := f.app.ciRepair(f.task.ID); l != nil {
		t.Errorf("still on: %+v", l)
	}
}
