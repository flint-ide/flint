package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/git"
	"flint/internal/settings"
)

// confineDriver is a fake agent that starts no process: it records the
// command line it would have started (/bin/agent, through as.Confine) and
// says its engine writes ~/.agent/data (as.StateDirs).
type confineDriver struct {
	mu     sync.Mutex
	next   int
	starts [][]string // argv then env, per start or resume
}

func (d *confineDriver) open(ctx context.Context, id, cwd string) (as.SessionInfo, error) {
	argv, env, err := as.Confine(ctx, []string{"/bin/agent", "--flag"}, []string{"A=1"})
	if err != nil {
		return as.SessionInfo{}, err
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.starts = append(d.starts, append(argv, env...))
	return as.SessionInfo{ID: id, Cwd: cwd}, nil
}

func (d *confineDriver) Start(ctx context.Context, cwd string, _ as.Sink) (as.SessionInfo, error) {
	d.mu.Lock()
	d.next++
	id := fmt.Sprintf("s%d", d.next)
	d.mu.Unlock()
	return d.open(ctx, id, cwd)
}

func (d *confineDriver) Resume(ctx context.Context, cwd, id string, _ as.Sink) (as.SessionInfo, error) {
	return d.open(ctx, id, cwd)
}

func (d *confineDriver) SandboxState(home string, _ func(string) string) (string, []string) {
	root := filepath.Join(home, ".agent")
	return root, []string{filepath.Join(root, "data"), filepath.Join(root, "auth.json")}
}

func (d *confineDriver) Prompt(context.Context, string, string, []as.Attachment) (string, error) {
	return as.StopEndTurn, nil
}
func (d *confineDriver) Cancel(string) error          { return nil }
func (d *confineDriver) Respond(_, _, _ string) error { return nil }
func (d *confineDriver) Stop(string) error            { return nil }
func (d *confineDriver) Close() error                 { return nil }

func (d *confineDriver) last() []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.starts) == 0 {
		return nil
	}
	return d.starts[len(d.starts)-1]
}

func (d *confineDriver) count() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.starts)
}

type sandboxFixture struct {
	*taskFixture
	drv  *confineDriver
	home string
	task TaskView
}

// newSandboxFixture is a task fixture with agentTasks.sandbox on, a home
// with the fake engine's folder, a sandbox that is available (nothing is
// launched: the fake driver only records) and git.Guard in place.
func newSandboxFixture(t *testing.T) *sandboxFixture {
	t.Helper()
	if runtime.GOOS != "linux" && runtime.GOOS != "darwin" {
		t.Skip("no sandbox on this system")
	}
	f := queueFixture(t, 0)
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	if err := os.MkdirAll(filepath.Join(home, ".agent"), 0o755); err != nil {
		t.Fatal(err)
	}
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOn
	probe, launcher, guard := probeSandbox, sandboxLauncher, git.Guard
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
	sandboxLauncher = func() (string, error) { return "/opt/flint/flint", nil }
	git.Guard = f.app.gitGuard
	t.Cleanup(func() { probeSandbox, sandboxLauncher, git.Guard = probe, launcher, guard })
	d := &confineDriver{}
	f.app.agentMgr.Register("conf", d)
	return &sandboxFixture{taskFixture: f, drv: d, home: home, task: f.create("Rate limit")}
}

func (f *sandboxFixture) open(cwd string) (as.SessionInfo, error) {
	return f.app.openChat(context.Background(), ChatRequest{Agent: "conf", Cwd: cwd})
}

// launched checks that the last start went through the launcher and
// returns the launch specification.
func (f *sandboxFixture) launched(t *testing.T) string {
	t.Helper()
	got := f.drv.last()
	if len(got) < 4 || got[0] != "/opt/flint/flint" || got[1] != sandbox.LaunchArg || got[2] != "A=1" || !strings.HasPrefix(got[3], "FLINT_SANDBOX_LAUNCH=") {
		t.Fatalf("started %q, want the launcher", got)
	}
	return got[3]
}

func TestAgentTaskChatStartsConfined(t *testing.T) {
	f := newSandboxFixture(t)
	info, err := f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	spec := f.launched(t)
	common := filepath.Join(f.repo, ".git")
	for _, part := range []string{`"/bin/agent","--flag"`, f.task.Worktree, filepath.Join(common, "objects"), filepath.Join(common, "worktrees"), filepath.Join(f.home, ".agent", "data")} {
		if !strings.Contains(spec, part) {
			t.Errorf("the launch lacks %s:\n%s", part, spec)
		}
	}
	if info.Sandbox == nil || info.Sandbox.Mechanism != "Test sandbox" {
		t.Fatalf("info.Sandbox = %+v", info.Sandbox)
	}
	for _, w := range []string{"the worktree", "git's objects and refs", "the agent's data in ~/.agent"} {
		if !slices.Contains(info.Sandbox.Writes, w) {
			t.Errorf("Writes = %q, lacks %q", info.Sandbox.Writes, w)
		}
	}
	if !isDir(filepath.Join(f.home, ".agent", "data")) {
		t.Error("the engine's data folder was not created")
	}
	if _, err := os.Stat(filepath.Join(f.home, ".agent", "auth.json")); err == nil {
		t.Error("a data file was created")
	}
	if f.app.chatSandboxes.get(info.ID) == nil {
		t.Error("the view is not kept for the chat")
	}
	f.app.forgetChat(info.ID)
	if f.app.chatSandboxes.get(info.ID) != nil {
		t.Error("the view outlives the chat")
	}
	// The mark is saved in state.json, for git.Guard after a restart.
	var st appState
	if err := config.LoadJSON(f.app.statePath(), &st); err != nil {
		t.Fatal(err)
	}
	_, task, ok := st.AgentTasks.Find(f.task.ID)
	if !ok || !task.Sandboxed || task.GitCommon != realPath(common) {
		t.Errorf("saved task = %+v", task)
	}
}

func TestAgentSandboxOnlyForTaskWorktrees(t *testing.T) {
	f := newSandboxFixture(t)
	info, err := f.open(f.repo) // a workspace folder
	if err != nil {
		t.Fatal(err)
	}
	if got := f.drv.last(); !slices.Equal(got, []string{"/bin/agent", "--flag", "A=1"}) || info.Sandbox != nil {
		t.Errorf("a workspace chat: started %q, sandbox %+v", got, info.Sandbox)
	}
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOff
	info, err = f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	if got := f.drv.last(); !slices.Equal(got, []string{"/bin/agent", "--flag", "A=1"}) || info.Sandbox != nil {
		t.Errorf("setting off: started %q, sandbox %+v", got, info.Sandbox)
	}
}

func TestAgentSandboxFailsClosed(t *testing.T) {
	f := newSandboxFixture(t)
	probeSandbox = func() sandbox.Support { return sandbox.Support{Reason: "this kernel has no Landlock"} }
	_, err := f.open(f.task.Worktree)
	want := "the sandbox is not available here (this kernel has no Landlock): switch off “Run agent tasks in a sandbox” in Settings ▸ Agents ▸ Agent tasks to run agents without it"
	if err == nil || err.Error() != want {
		t.Fatalf("err = %v", err)
	}
	_, err = f.app.resumeChatWith(context.Background(), f.app.loadDefinedAgents(), "conf", f.task.Worktree, "s9", "")
	if err == nil || err.Error() != want {
		t.Fatalf("resume err = %v", err)
	}
	if n := f.drv.count(); n != 0 {
		t.Errorf("%d agents started", n)
	}
}

func TestAgentSandboxResumeAndSteps(t *testing.T) {
	f := newSandboxFixture(t)
	info, err := f.app.resumeChatWith(context.Background(), f.app.loadDefinedAgents(), "conf", f.task.Worktree, "s7", "")
	if err != nil {
		t.Fatal(err)
	}
	f.launched(t)
	if info.Sandbox == nil {
		t.Error("a resumed chat has no sandbox view")
	}
	// A workflow's agent and review steps open their chats in the task's
	// worktree: confined alike.
	h := featureHost{f.app}
	for _, review := range []bool{false, true} {
		before := f.drv.count()
		if _, err := h.StartStepChat(context.Background(), f.task.ID, "conf", "Do it", feature.StepChatOptions{Reviewer: review}); err != nil {
			t.Fatal(err)
		}
		if f.drv.count() != before+1 {
			t.Fatalf("review %v: no start", review)
		}
		f.launched(t)
	}
}

func TestGitGuard(t *testing.T) {
	f := newSandboxFixture(t)
	other := f.create("Other task") // never confined: not checked
	if _, err := f.open(f.task.Worktree); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := git.Open(ctx, f.task.Worktree); err != nil {
		t.Fatalf("an untouched worktree: %v", err)
	}
	// The agent repoints the worktree at a repository of its own.
	evil := filepath.Join(f.task.Worktree, "evil")
	gitT(t, f.task.Worktree, "init", "-q", evil)
	if err := os.WriteFile(filepath.Join(f.task.Worktree, ".git"), []byte("gitdir: "+filepath.Join(evil, ".git")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := git.Open(ctx, filepath.Join(f.task.Worktree, "sub"))
	if err == nil || !strings.Contains(err.Error(), "the agent changed how git finds this worktree's repository") {
		t.Fatalf("err = %v", err)
	}
	if _, err := git.Open(ctx, other.Worktree); err != nil {
		t.Errorf("another task's worktree: %v", err)
	}
	if _, err := git.Open(ctx, f.repo); err != nil {
		t.Errorf("the main checkout: %v", err)
	}
	if err := f.app.gitGuard(f.repo, []string{"worktree", "remove", f.task.Worktree}); err == nil {
		t.Error("git worktree remove of the repointed worktree runs")
	}
	// The mark survives a restart: a new store read from state.json.
	f.app.state = appState{}
	if err := config.LoadJSON(f.app.statePath(), &f.app.state); err != nil {
		t.Fatal(err)
	}
	if err := f.app.gitGuard(f.task.Worktree, nil); err == nil {
		t.Error("after a reload git runs in the repointed worktree")
	}
}
