package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/egress"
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
	env     []string   // more environment the engine would get
}

// SandboxNetwork is the fake engine's provider (as.NetworkHosts).
func (d *confineDriver) SandboxNetwork() ([]string, []string) {
	return []string{"api.engine.test"}, []string{"ENGINE_QUIET=1"}
}

func (d *confineDriver) open(ctx context.Context, id, cwd string) (as.SessionInfo, error) {
	if d.onStart != nil {
		d.onStart()
	}
	argv, env, err := as.Confine(ctx, []string{"/bin/agent", "--flag"}, append([]string{"A=1"}, d.env...))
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
	caches := t.TempDir()
	probe, launcher, guard, cacheRoot := probeSandbox, sandboxLauncher, git.Guard, agentCacheRoot
	agentCacheRoot = func() (string, error) { return filepath.Join(caches, "Flint"), nil }
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
	sandboxLauncher = func() (string, error) { return "/opt/flint/flint", nil }
	git.Guard = f.app.gitGuard
	t.Cleanup(func() { probeSandbox, sandboxLauncher, git.Guard, agentCacheRoot = probe, launcher, guard, cacheRoot })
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
	if len(got) < 5 || got[0] != "/opt/flint/flint" || got[1] != sandbox.LaunchArg || got[2] != "A=1" || !strings.HasPrefix(got[3], "AGENT_HOME=") {
		t.Fatalf("started %q, want the launcher", got)
	}
	for _, kv := range got[3:] {
		if strings.HasPrefix(kv, "FLINT_SANDBOX_LAUNCH=") {
			return kv
		}
	}
	t.Fatalf("started %q, no launch specification", got)
	return ""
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
	if f.app.runTrusted(wt) || !f.app.untrustedRun(filepath.Join(wt, "pkg")) || (&WorkspaceAPI{app: f.app}).FolderTrust(wt).Trusted {
		t.Error("a worktree a confined agent will write runs its code unconfined")
	}
	if !(&WorkspaceAPI{app: f.app}).FolderTrust(wt).Sandboxed || (&WorkspaceAPI{app: f.app}).FolderTrust(f.repo).Sandboxed {
		t.Error("the window is not told why the worktree cannot be trusted (or is told so of the main checkout)")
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

// allowlistFixture is a sandbox fixture with agentTasks.sandboxNetwork
// "allowlist" and a system that can enforce it (Linux with the seccomp
// socket filter and a network namespace of its own).
func allowlistFixture(t *testing.T, hosts ...string) *sandboxFixture {
	t.Helper()
	if runtime.GOOS != "linux" {
		t.Skip("the allowlist is enforced only on Linux")
	}
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.SandboxNetwork = settings.NetworkAllowlist
	f.app.settings.AgentTasks.SandboxAllowedHosts = hosts
	probe, sandboxProbe, goos := probeLoopback, probeSandbox, sandboxGOOS
	probeLoopback = func() (bool, string) { return true, "" }
	probeSandbox = func() sandbox.Support {
		return sandbox.Support{Available: true, Mechanism: "Test sandbox", SocketFilter: true}
	}
	sandboxGOOS = "linux"
	t.Cleanup(func() { probeLoopback, probeSandbox, sandboxGOOS = probe, sandboxProbe, goos })
	f.drv.env = []string{"ALL_PROXY=socks5://elsewhere:1", "all_proxy=socks5://elsewhere:1", "HTTPS_PROXY=http://corporate:3128"}
	return f
}

// connectRefused sends a CONNECT for target to the proxy at port and returns
// the status line.
func connectStatus(t *testing.T, port, target string) string {
	t.Helper()
	c, err := net.DialTimeout("tcp", "127.0.0.1:"+port, 2*time.Second)
	if err != nil {
		return "dial: " + err.Error()
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	fmt.Fprintf(c, "CONNECT %s HTTP/1.1\r\nHost: %s\r\n\r\n", target, target)
	line, _ := bufio.NewReader(c).ReadString('\n')
	return strings.TrimSpace(line)
}

func envValue(env []string, key string) (string, bool) {
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, key+"="); ok {
			return v, true
		}
	}
	return "", false
}

func TestAgentSandboxAllowlistEnvironment(t *testing.T) {
	f := allowlistFixture(t, "Registry.NPMJS.org.")
	info, err := f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	got := f.drv.last()
	spec, _ := envValue(got, "FLINT_SANDBOX_LAUNCH")
	url, ok := envValue(got, "HTTPS_PROXY")
	if !ok || !strings.HasPrefix(url, "http://127.0.0.1:") {
		t.Fatalf("HTTPS_PROXY = %q in %q", url, got)
	}
	for _, k := range []string{"https_proxy", "HTTP_PROXY", "http_proxy"} {
		if v, _ := envValue(got, k); v != url {
			t.Errorf("%s = %q, want %q", k, v, url)
		}
	}
	for _, k := range []string{"NO_PROXY", "no_proxy"} {
		if v, _ := envValue(got, k); v != "127.0.0.1,localhost,::1" {
			t.Errorf("%s = %q", k, v)
		}
	}
	if v, _ := envValue(got, "NODE_USE_ENV_PROXY"); v != "1" {
		t.Errorf("NODE_USE_ENV_PROXY = %q", v)
	}
	if v, _ := envValue(got, "ENGINE_QUIET"); v != "1" {
		t.Errorf("the driver's variable is missing: %q", got)
	}
	for _, k := range []string{"ALL_PROXY", "all_proxy"} {
		if v, ok := envValue(got, k); ok {
			t.Errorf("%s = %q is still set", k, v)
		}
	}
	for _, kv := range got {
		if strings.HasPrefix(kv, "HTTPS_PROXY=") && kv != "HTTPS_PROXY="+url {
			t.Errorf("a second HTTPS_PROXY: %q", kv)
		}
	}
	// The view and the launch.
	v := info.Sandbox
	if v == nil || v.Network != settings.NetworkAllowlist || !slices.Equal(v.Hosts, []string{"api.engine.test", "registry.npmjs.org"}) {
		t.Fatalf("view = %+v", v)
	}
	port := strings.TrimPrefix(url, "http://127.0.0.1:")
	if runtime.GOOS == "linux" && !strings.Contains(spec, `"forward":[`+port+`]`) {
		t.Errorf("the launch does not forward the proxy's port %s:\n%s", port, spec)
	}
	// The proxy's rules: the engine's hosts and the user's.
	if s := connectStatus(t, port, "evil.test:443"); !strings.Contains(s, "403") {
		t.Errorf("an unlisted host: %q", s)
	}
	if s := connectStatus(t, port, "1.2.3.4:443"); !strings.Contains(s, "403") {
		t.Errorf("an IP: %q", s)
	}
	if got := f.app.chatSandboxes.networkRefused(info.ID); !slices.Equal(got, []string{"evil.test", "1.2.3.4:443"}) {
		t.Errorf("drain = %v", got)
	}
	if got := f.app.chatSandboxes.networkRefused(info.ID); len(got) != 0 {
		t.Errorf("a second drain = %v", got)
	}
	// The proxy ends with the chat.
	f.app.forgetChat(info.ID)
	if s := connectStatus(t, port, "evil.test:443"); !strings.HasPrefix(s, "dial:") {
		t.Errorf("the proxy outlives the chat: %q", s)
	}
}

func TestAgentSandboxOpenNetworkIsToday(t *testing.T) {
	f := newSandboxFixture(t)
	f.app.settings.AgentTasks.SandboxAllowedHosts = []string{"a.example.com"} // ignored while open
	f.drv.env = []string{"ALL_PROXY=socks5://elsewhere:1"}
	info, err := f.open(f.task.Worktree)
	if err != nil {
		t.Fatal(err)
	}
	got := f.drv.last()
	for _, k := range []string{"HTTPS_PROXY", "NO_PROXY", "NODE_USE_ENV_PROXY", "ENGINE_QUIET"} {
		if v, ok := envValue(got, k); ok {
			t.Errorf("%s = %q with the network open", k, v)
		}
	}
	if v, _ := envValue(got, "ALL_PROXY"); v != "socks5://elsewhere:1" {
		t.Errorf("ALL_PROXY = %q", v)
	}
	if info.Sandbox == nil || info.Sandbox.Network != settings.NetworkOpen || len(info.Sandbox.Hosts) != 0 {
		t.Errorf("view = %+v", info.Sandbox)
	}
	if spec, _ := envValue(got, "FLINT_SANDBOX_LAUNCH"); runtime.GOOS == "linux" && strings.Contains(spec, `"privateNetwork"`) {
		t.Error("the open network got a namespace")
	}
}

func TestAgentSandboxAllowlistFailsClosed(t *testing.T) {
	f := allowlistFixture(t)
	probeLoopback = func() (bool, string) {
		return false, "unprivileged user namespaces are not allowed on this system (user.max_user_namespaces)"
	}
	_, err := f.open(f.task.Worktree)
	if err == nil || !strings.Contains(err.Error(), "cannot limit this agent's network to Flint's proxy here (unprivileged user namespaces") ||
		!strings.Contains(err.Error(), "“Network for confined agents” (agentTasks.sandboxNetwork) to Open") {
		t.Fatalf("err = %v", err)
	}
	if n := f.drv.count(); n != 0 {
		t.Errorf("%d agents started", n)
	}
	_, err = f.app.resumeChatWith(context.Background(), f.app.loadDefinedAgents(), "conf", f.task.Worktree, "s9", "")
	if err == nil || f.drv.count() != 0 {
		t.Errorf("resume: %v, %d started", err, f.drv.count())
	}
}

// The allowlist is refused, before any agent or proxy starts, wherever the
// agent could reach the network other than through the proxy; the refusal
// names the setting.
func TestAgentSandboxAllowlistRefusals(t *testing.T) {
	tests := []struct {
		name  string
		setup func(f *sandboxFixture)
		want  string
	}{
		{"macOS", func(*sandboxFixture) { sandboxGOOS = "darwin" }, "macOS cannot keep"},
		{"local sockets on", func(f *sandboxFixture) { f.app.settings.AgentTasks.SandboxLocalSockets = true }, "cannot be combined with “Allow local sockets” (agentTasks.sandboxLocalSockets)"},
		{"no seccomp socket filter", func(*sandboxFixture) {
			probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true, Mechanism: "Test sandbox"} }
		}, "no seccomp socket filter"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := allowlistFixture(t)
			probed := false
			probeLoopback = func() (bool, string) { probed = true; return true, "" }
			tt.setup(f)
			_, err := f.open(f.task.Worktree)
			if err == nil || !strings.Contains(err.Error(), tt.want) || !strings.Contains(err.Error(), "(agentTasks.sandboxNetwork) to Open") {
				t.Fatalf("err = %v", err)
			}
			if n := f.drv.count(); n != 0 || probed {
				t.Errorf("%d agents started, loopback probed %v", n, probed)
			}
		})
	}
}

// Settings shows the allowlist as unavailable where a chat would refuse it.
func TestAgentSandboxSupportAllowlist(t *testing.T) {
	f := allowlistFixture(t)
	api := &SettingsAPI{app: f.app}
	if s := api.AgentSandboxSupport(); !s.Allowlist || s.AllowlistReason != "" {
		t.Errorf("Linux: %+v", s)
	}
	f.app.settings.AgentTasks.SandboxLocalSockets = true // said apart in Settings
	if s := api.AgentSandboxSupport(); !s.Allowlist {
		t.Errorf("with local sockets: %+v", s)
	}
	sandboxGOOS = "darwin"
	if s := api.AgentSandboxSupport(); s.Allowlist || s.AllowlistReason != sandbox.AllowlistDarwinReason {
		t.Errorf("macOS: %+v", s)
	}
	sandboxGOOS = "linux"
	probeSandbox = func() sandbox.Support { return sandbox.Support{Available: true} }
	if s := api.AgentSandboxSupport(); s.Allowlist || s.AllowlistReason != sandbox.AllowlistSocketFilterReason {
		t.Errorf("no socket filter: %+v", s)
	}
}

// A chat that does not start leaves no proxy behind.
func TestAgentSandboxAllowlistClosesProxyOnFailedStart(t *testing.T) {
	f := allowlistFixture(t)
	var port string
	f.drv.onStart = func() {
		// The confiner ran before this: no way to see its port from here, so
		// the failure is made by the driver after Confine.
	}
	fail := &failingStart{confineDriver: f.drv}
	f.app.agentMgr.Register("conf", fail)
	_, err := f.open(f.task.Worktree)
	if err == nil {
		t.Fatal("the start did not fail")
	}
	port, _ = envValue(fail.seen, "HTTPS_PROXY")
	port = strings.TrimPrefix(port, "http://127.0.0.1:")
	if port == "" {
		t.Fatal("the confiner never ran")
	}
	if s := connectStatus(t, port, "evil.test:443"); !strings.HasPrefix(s, "dial:") {
		t.Errorf("the proxy outlives a failed start: %q", s)
	}
}

// failingStart runs the confiner, then fails to start.
type failingStart struct {
	*confineDriver
	seen []string
}

func (d *failingStart) Start(ctx context.Context, cwd string, s as.Sink) (as.SessionInfo, error) {
	if _, err := d.confineDriver.Start(ctx, cwd, s); err != nil {
		return as.SessionInfo{}, err
	}
	d.seen = d.confineDriver.last()
	return as.SessionInfo{}, errors.New("the agent did not start")
}

func TestChatEgressRefusals(t *testing.T) {
	var mu sync.Mutex
	var said []string
	say := func(chat, text string) { mu.Lock(); said = append(said, chat+": "+text); mu.Unlock() }
	count := func() int { mu.Lock(); defer mu.Unlock(); return len(said) }
	rules, _ := egress.ParseRules([]string{"ok.test"})
	e, err := newChatEgress(rules, say)
	if err != nil {
		t.Fatal(err)
	}
	defer e.close()
	port := strconv.Itoa(e.port)
	// Before the chat has an id: kept, then announced once bound.
	connectStatus(t, port, "early.test:443")
	connectStatus(t, port, "early.test:443")
	if count() != 0 {
		t.Fatalf("announced before the chat had an id: %q", said)
	}
	e.bindChat("chat1")
	if count() != 1 || !strings.Contains(said[0], "chat1: The sandbox refused a connection to `early.test:443` (not on the list)") ||
		!strings.Contains(said[0], "add `early.test` under") || !strings.Contains(said[0], "agentTasks.sandboxAllowedHosts") {
		t.Fatalf("said = %q", said)
	}
	// Once per host; a port is part of what is added; plain HTTP is its own.
	connectStatus(t, port, "early.test:443")
	connectStatus(t, port, "git.test:8443")
	c, _ := net.Dial("tcp", "127.0.0.1:"+port)
	fmt.Fprint(c, "GET http://plain.test/x HTTP/1.1\r\nHost: plain.test\r\n\r\n")
	_, _ = bufio.NewReader(c).ReadString('\n')
	c.Close()
	if count() != 3 || !strings.Contains(said[1], "add `git.test:8443`") || !strings.Contains(said[2], "plain-HTTP request to `plain.test`") {
		t.Fatalf("said = %q", said)
	}
	if got := e.drain(); !slices.Equal(got, []string{"early.test", "git.test:8443", "http://plain.test"}) {
		t.Errorf("drain = %v", got)
	}
	// At most maxAnnouncedHosts hosts, then one note.
	for i := 0; i < maxAnnouncedHosts+5; i++ {
		connectStatus(t, port, fmt.Sprintf("h%d.test:443", i))
	}
	if n := count(); n != maxAnnouncedHosts+1 {
		t.Errorf("announced %d notices", n)
	}
	if last := said[len(said)-1]; !strings.Contains(last, "refused more connections") {
		t.Errorf("last notice = %q", last)
	}
	e.close()
	if s := connectStatus(t, port, "ok.test:443"); !strings.HasPrefix(s, "dial:") {
		t.Errorf("a closed proxy answered: %q", s)
	}
}

func TestProxyEnvironment(t *testing.T) {
	env := proxyEnvironment([]string{"A=1", "HTTPS_PROXY=http://old:1", "ALL_PROXY=x", "all_proxy=y", "NO_PROXY=corp"}, 4242, []string{"K=v", "bad"})
	for k, want := range map[string]string{
		"A": "1", "HTTPS_PROXY": "http://127.0.0.1:4242", "https_proxy": "http://127.0.0.1:4242", "HTTP_PROXY": "http://127.0.0.1:4242",
		"http_proxy": "http://127.0.0.1:4242", "NO_PROXY": "127.0.0.1,localhost,::1", "no_proxy": "127.0.0.1,localhost,::1",
		"NODE_USE_ENV_PROXY": "1", "K": "v",
	} {
		if v, ok := envValue(env, k); !ok || v != want {
			t.Errorf("%s = %q (%v), want %q", k, v, ok, want)
		}
	}
	for _, k := range []string{"ALL_PROXY", "all_proxy"} {
		if _, ok := envValue(env, k); ok {
			t.Errorf("%s survived", k)
		}
	}
}
