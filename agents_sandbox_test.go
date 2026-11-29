package main

import (
	"context"
	"encoding/json"
	"errors"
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
	"flint/internal/mcpserver"
	"flint/internal/settings"
)

// confineDriver is a fake agent that starts no process: it records the
// command line it would have started (/bin/agent, through as.Confine) and
// says its engine's folder is ~/.agent, named by AGENT_HOME, with its data
// in data and its login in auth.json (as.StateDirs).
type confineDriver struct {
	mu      sync.Mutex
	next    int
	starts  [][]string // argv then env, per start or resume
	onStart func()     // called before the process would start
}

func (d *confineDriver) open(ctx context.Context, id, cwd string) (as.SessionInfo, error) {
	if d.onStart != nil {
		d.onStart()
	}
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

func (d *confineDriver) SandboxHome(home string, _ func(string) string) as.EngineHome {
	return as.EngineHome{Name: "agent", Env: "AGENT_HOME", Root: filepath.Join(home, ".agent"), Data: []string{"data"}, Login: []string{"auth.json"}}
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
	if err := os.MkdirAll(filepath.Join(home, ".agent", "data"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"settings.json", "auth.json"} {
		if err := os.WriteFile(filepath.Join(home, ".agent", name), []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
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
	if len(got) < 5 || got[0] != "/opt/flint/flint" || got[1] != sandbox.LaunchArg || got[2] != "A=1" ||
		!strings.HasPrefix(got[3], "AGENT_HOME=") || !strings.HasPrefix(got[4], "FLINT_SANDBOX_LAUNCH=") {
		t.Fatalf("started %q, want the launcher", got)
	}
	return got[4]
}

// linuxWrites are the paths a Linux launch specification lets the agent
// write (more than read and run).
func linuxWrites(t *testing.T, spec string) []string {
	t.Helper()
	var launch struct {
		Linux struct {
			Paths []struct {
				Path   string `json:"path"`
				Access uint64 `json:"access"`
			} `json:"paths"`
		} `json:"linux"`
	}
	if err := json.Unmarshal([]byte(strings.TrimPrefix(spec, "FLINT_SANDBOX_LAUNCH=")), &launch); err != nil {
		t.Fatal(err)
	}
	var read uint64
	for _, p := range launch.Linux.Paths {
		if p.Path == "/usr" {
			read = p.Access
		}
	}
	var out []string
	for _, p := range launch.Linux.Paths {
		if p.Access&^read != 0 {
			out = append(out, p.Path)
		}
	}
	return out
}

// privateHome is the agent's private folder of the task's chats.
func (f *sandboxFixture) privateHome(t *testing.T) string {
	t.Helper()
	for _, kv := range f.drv.last() {
		if v, ok := strings.CutPrefix(kv, "AGENT_HOME="); ok {
			return v
		}
	}
	t.Fatal("no AGENT_HOME")
	return ""
}

func TestAgentTaskChatStartsConfined(t *testing.T) {
	f := newSandboxFixture(t)
	info, err := f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	spec := f.launched(t)
	common := realPath(filepath.Join(f.repo, ".git"))
	for _, part := range []string{`"/bin/agent","--flag"`, f.task.Worktree, filepath.Join(common, "objects"), filepath.Join(common, "worktrees"),
		filepath.Join(common, "refs", "heads", "agent") + `"`, filepath.Join(common, "logs", "refs", "heads", "agent") + `"`, filepath.Join(f.home, ".agent", "auth.json")} {
		// On macOS the profile sits in a JSON string, where a closing quote is \".
		if !strings.Contains(spec, part) && !strings.Contains(spec, strings.TrimSuffix(part, `"`)+`\"`) {
			t.Errorf("the launch lacks %s:\n%s", part, spec)
		}
	}
	// Not the other branches, the user's agent folder or its data.
	if runtime.GOOS == "linux" {
		written := linuxWrites(t, spec)
		for _, p := range []string{filepath.Join(common, "refs"), filepath.Join(common, "refs", "heads"), filepath.Join(common, "logs"), filepath.Join(f.home, ".agent"), filepath.Join(f.home, ".agent", "data")} {
			if slices.Contains(written, p) {
				t.Errorf("the launch grants writing %s: %q", p, written)
			}
		}
	}
	if info.Sandbox == nil || info.Sandbox.Mechanism != "Test sandbox" {
		t.Fatalf("info.Sandbox = %+v", info.Sandbox)
	}
	for _, w := range []string{"the worktree", "git's objects and the branches agent/…", "its login ~/.agent/auth.json", "its own data, in a private copy of ~/.agent for this task"} {
		if !slices.Contains(info.Sandbox.Writes, w) {
			t.Errorf("Writes = %q, lacks %q", info.Sandbox.Writes, w)
		}
	}
	// The private folder: in the worktree's own git folder, the user's
	// configuration linked, the data its own.
	private := f.privateHome(t)
	if filepath.Dir(filepath.Dir(private)) != filepath.Join(common, "worktrees", filepath.Base(f.task.Worktree)) {
		t.Errorf("private folder %s", private)
	}
	if target, err := os.Readlink(filepath.Join(private, "settings.json")); err != nil || target != filepath.Join(f.home, ".agent", "settings.json") {
		t.Errorf("settings: %q %v", target, err)
	}
	if _, err := os.Lstat(filepath.Join(private, "data")); err == nil {
		t.Error("the user's data folder is shared with the confined chat")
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
	// A folder inside a task's worktree is confined like the worktree.
	sub := filepath.Join(f.task.Worktree, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if info, err := f.open(sub); err != nil || info.Sandbox == nil {
		t.Fatalf("a chat in a worktree's folder: %+v %v", info.Sandbox, err)
	}
	f.launched(t)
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
	// Named through a link, as the task's path is stored with links resolved.
	link := filepath.Join(t.TempDir(), "wt")
	if err := os.Symlink(f.task.Worktree, link); err != nil {
		t.Fatal(err)
	}
	if err := f.app.gitGuard(link, nil); err == nil {
		t.Error("git runs in the repointed worktree named through a link")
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

// The task is marked before its agent starts, and a chat whose mark cannot
// be saved does not start.
func TestAgentSandboxMarksBeforeStart(t *testing.T) {
	f := newSandboxFixture(t)
	f.drv.onStart = func() {
		if _, task, _ := f.app.taskStore().Find(f.task.ID); !task.Sandboxed {
			t.Error("the agent starts before its task is marked")
		}
	}
	if _, err := f.open(f.task.Worktree); err != nil {
		t.Fatal(err)
	}
	f.drv.onStart = nil
	other := f.create("Other task")
	before := f.drv.count()
	state := f.app.statePath()
	if err := os.Remove(state); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(state, 0o700); err != nil { // state.json cannot be written
		t.Fatal(err)
	}
	_, err := f.open(other.Worktree)
	if err == nil || !strings.Contains(err.Error(), "cannot remember the task as sandboxed") {
		t.Fatalf("err = %v", err)
	}
	if f.drv.count() != before {
		t.Error("an agent started without its mark")
	}
}

// A branch at the top of refs/heads would need every branch writable.
func TestAgentSandboxBranchAtTop(t *testing.T) {
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.BranchPrefix = ""
	top := f.create("Top branch")
	_, err := f.open(top.Worktree)
	if err == nil || !strings.Contains(err.Error(), "is at the top of refs/heads") {
		t.Fatalf("err = %v", err)
	}
	if f.drv.count() != 0 {
		t.Error("an agent started")
	}
}

// Flint runs none of a sandboxed worktree's code outside the sandbox: no
// language server, headless agent, terminal or run configuration, no git
// hooks and no acting MCP tool; its chats load the project's settings
// only confined.
func TestSandboxedWorktreeRunsNothingUnconfined(t *testing.T) {
	f := newSandboxFixture(t)
	wt := f.task.Worktree
	if !f.app.isTrusted(wt) {
		t.Fatal("the task's worktree is not trusted")
	}
	// With the setting on, before any chat started.
	if f.app.runTrusted(wt) || !f.app.untrustedRun(filepath.Join(wt, "pkg")) || (&WorkspaceAPI{app: f.app}).IsTrusted(wt) {
		t.Error("a worktree a confined agent will write runs its code unconfined")
	}
	if f.app.untrusted(wt) {
		t.Error("a confined chat ignores the project's settings")
	}
	if err := f.app.approveAction(context.Background(), mcpserver.Approval{Root: wt, Tool: "run_tests"}); !errors.Is(err, errSandboxedAction) {
		t.Errorf("acting tool: %v", err)
	}
	if _, err := (&TerminalAPI{app: f.app}).ClaudeCommand(wt); err == nil || !strings.Contains(err.Error(), "sandboxed") {
		t.Error("an agent with hooks starts in a terminal there")
	}
	if err := (&WorkspaceAPI{app: f.app}).TrustFolder(wt); !errors.Is(err, errSandboxedTrust) {
		t.Errorf("trust: %v", err)
	}
	if !f.app.runTrusted(f.repo) {
		t.Error("the main checkout lost its trust")
	}
	if _, err := f.open(wt); err != nil {
		t.Fatal(err)
	}
	// The setting off: the mark stays, and an unconfined chat there loads
	// nothing of the project.
	f.app.settings.AgentTasks.Sandbox = settings.SandboxOff
	if f.app.runTrusted(wt) || !f.app.untrusted(wt) {
		t.Error("after the setting went off the worktree's code runs unconfined")
	}
	other := f.create("Other task")
	if !f.app.runTrusted(other.Worktree) || f.app.untrusted(other.Worktree) {
		t.Error("a task never confined is restricted")
	}
}
