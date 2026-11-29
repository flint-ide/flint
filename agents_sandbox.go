package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"flint/internal/agentdefs"
	"flint/internal/agenthost/hostmode"
	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/egress"
	"flint/internal/extensions/sandbox"
	"flint/internal/git"
	"flint/internal/settings"
)

// Agent tasks' agents in the operating system's sandbox
// (agentTasks.sandbox: "on", docs/design/agent-sandbox.md): the agent
// process of every chat in an agent task's worktree starts through the
// sandbox launcher (Flint itself, sandbox.Main) with sandbox.BuildAgent's
// policy. Flint decides it from the chat's folder when the chat starts or
// resumes; the UI, a workflow file, a defined agent or an agent's tool call
// cannot ask for less. With the setting on, a chat that cannot be confined
// does not start.

// agentSandboxOff ends the error of a chat that must be confined and
// cannot be: the way out.
const agentSandboxOff = "switch off “Run agent tasks in a sandbox” in Settings ▸ Agents ▸ Agent tasks to run agents without it"

// chatSandbox is one chat's sandbox: how its process starts, and what the
// UI shows.
type chatSandbox struct {
	confiner as.Confiner
	view     *as.SandboxView
	// egress is the chat's network proxy with agentTasks.sandboxNetwork
	// "allowlist" (agents_egress.go); nil otherwise.
	egress *chatEgress
}

// close ends what the sandbox holds (the proxy): a chat that did not start.
func (sb *chatSandbox) close() {
	if sb != nil {
		sb.egress.close()
	}
}

// definition is the defined agent name is in loaded (nil for any other
// agent), for agentSandbox's hook.
func (l loadedAgents) definition(name string) *agentdefs.Definition {
	if d := l.drivers[name]; d != nil {
		def := d.def
		return &def
	}
	return nil
}

// confine returns ctx carrying the confiner of a chat of name on engine in
// cwd (agentSandbox), and its sandbox (nil: not confined).
func (a *App) confine(ctx context.Context, loaded loadedAgents, name, engine, cwd string) (context.Context, *chatSandbox, error) {
	sb, err := a.agentSandbox(ctx, cwd, engine, loaded.definition(name))
	if err != nil || sb == nil {
		return ctx, nil, err
	}
	return as.WithConfiner(ctx, sb.confiner), sb, nil
}

// confined records a confined chat that started: its view for the UI (its
// tasks were marked before it started, agentSandbox).
func (a *App) confined(info *as.SessionInfo, sb *chatSandbox) {
	if sb == nil {
		return
	}
	info.Sandbox = sb.view
	a.chatSandboxes.set(info.ID, sb)
	sb.egress.bindChat(info.ID)
}

// chatSandboxes are the running confined chats' sandboxes, by chat id.
type chatSandboxes struct{ m sync.Map }

func (c *chatSandboxes) set(id string, sb *chatSandbox) {
	if sb != nil {
		if old, ok := c.m.Swap(id, sb); ok && old != sb {
			old.(*chatSandbox).close()
		}
	}
}

func (c *chatSandboxes) get(id string) *as.SandboxView {
	if sb := c.sandbox(id); sb != nil {
		return sb.view
	}
	return nil
}

func (c *chatSandboxes) sandbox(id string) *chatSandbox {
	v, _ := c.m.Load(id)
	sb, _ := v.(*chatSandbox)
	return sb
}

// drop forgets a chat's sandbox and closes its proxy.
func (c *chatSandboxes) drop(id string) {
	if v, ok := c.m.LoadAndDelete(id); ok {
		v.(*chatSandbox).close()
	}
}

// networkRefused returns the hosts the chat's sandbox refused since the
// last call (a workflow step's log).
func (c *chatSandboxes) networkRefused(id string) []string {
	if sb := c.sandbox(id); sb != nil {
		return sb.egress.drain()
	}
	return nil
}

// agentSandbox returns the sandbox a chat of engine in cwd starts in, with
// the additional folders of ctx (a joint group's worktrees): nil when the
// setting is off or cwd is in no agent task's worktree, an error when it must
// be confined and cannot be. Before it returns a sandbox, the tasks are
// marked (persisted) as worked in by a confined agent: from then on Flint
// guards its git there and runs none of the worktree's code unconfined
// (sandboxedWorktree). def is the defined agent the chat starts as (nil
// otherwise); this version ignores it: per-agent sandbox settings plug in
// here.
func (a *App) agentSandbox(ctx context.Context, cwd, engine string, def *agentdefs.Definition) (sb *chatSandbox, retErr error) {
	_ = def
	cfg := a.currentSettings().AgentTasks
	if !cfg.Confined() {
		return nil, nil
	}
	store := a.taskStore()
	if _, ok := taskContaining(store, cleanFolder(cwd)); !ok {
		return nil, nil
	}
	s := probeSandbox()
	if !s.Available {
		return nil, fmt.Errorf("the sandbox is not available here (%s): %s", s.Reason, agentSandboxOff)
	}
	fail := func(err error) (*chatSandbox, error) {
		return nil, fmt.Errorf("the sandbox cannot start this agent: %w (or %s)", err, agentSandboxOff)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fail(err)
	}
	home = realPath(home)
	common := map[string]string{} // worktree → its common git folder
	var worktrees []sandbox.AgentWorktree
	var refs []string
	for _, dir := range append([]string{cwd}, as.Folders(ctx)...) {
		task, ok := taskContaining(store, cleanFolder(dir))
		if !ok {
			return fail(fmt.Errorf("%s is not in an agent task's worktree", dir))
		}
		key := task.Worktree
		w, c, err := gitGrants(ctx, key, task.Branch)
		if err != nil {
			return fail(err)
		}
		worktrees = append(worktrees, w)
		common[key] = c
		if r := branchFolder(task.Branch) + "/…"; !slices.Contains(refs, r) {
			refs = append(refs, r)
		}
	}
	// The engine's private folder, in the worktree's own git folder (which
	// the agent writes, and git removes with the worktree).
	var envKey, envValue, userRoot string
	var login []string
	if h, ok := a.engineHome(engine, home); ok {
		private := filepath.Join(worktrees[0].GitWrite[0], "flint-agent", h.Name)
		if login, err = as.PrivateHome(h, private); err != nil {
			return fail(err)
		}
		envKey, envValue, userRoot = h.Env, private, h.Root
	}
	var proxy *chatEgress
	var netEnv, hosts, forwarded, netNotes []string
	var forward []int
	if cfg.Allowlist() {
		if ok, why := allowlistSupport(s, cfg.SandboxLocalSockets); !ok {
			return nil, fmt.Errorf("the sandbox cannot limit this agent's network to Flint's proxy here (%s): set “Network for confined agents” (agentTasks.sandboxNetwork) to Open in Settings ▸ Agents ▸ Agent tasks (or %s)", why, agentSandboxOff)
		}
		s.Loopback, s.LoopbackReason = true, ""
		var rules egress.Rules
		if rules, hosts, netEnv, err = a.networkHosts(engine, cfg.SandboxAllowedHosts); err != nil {
			return fail(err)
		}
		if proxy, err = newChatEgress(rules, a.say); err != nil {
			return fail(err)
		}
		defer func() {
			if retErr != nil {
				proxy.close() // the chat does not start: nothing else would
			}
		}()
		forward = []int{proxy.port}
		if a.mcp != nil && a.allowMCP(cwd) {
			if port, err := a.mcp.Port(); err == nil && port != proxy.port {
				forward = append(forward, port)
				forwarded = append(forwarded, "Flint's MCP server")
			} else if err != nil {
				a.logf("agent sandbox: Flint's MCP server is not reachable from the confined agent: %v", err)
				netNotes = append(netNotes, "Flint's MCP server is not reachable")
			} else {
				a.logf("agent sandbox: Flint's MCP server shares the proxy's port, so it is not forwarded")
			}
		}
	}
	policy, what, err := sandbox.BuildAgent(sandbox.AgentRequest{
		Allowlist: cfg.Allowlist(), Forward: forward,
		GOOS: runtime.GOOS, Home: home, ConfigDir: realPath(a.configDir), RunDir: hostmode.RunDir(a.configDir),
		Worktrees: worktrees, TempDirs: scriptTempDirs(), State: login,
		Writable:     expandAll(cfg.SandboxWritable, home),
		EngineRoots:  a.engineRoots(home),
		LocalSockets: cfg.SandboxLocalSockets,
		Resolve:      filepath.EvalSymlinks, ReadDir: sandbox.DirNames,
	})
	if err != nil {
		return fail(err)
	}
	launcher, err := sandboxLauncher()
	if err != nil {
		return fail(err)
	}
	if err := a.markSandboxed(common); err != nil {
		return fail(fmt.Errorf("cannot remember the task as sandboxed: %w", err))
	}
	sb = &chatSandbox{}
	sb.egress = proxy
	sb.confiner = func(argv, env []string) ([]string, []string, error) {
		if !filepath.IsAbs(argv[0]) {
			return nil, nil, fmt.Errorf("%s is not an absolute path", argv[0])
		}
		if envKey != "" {
			env = as.SetEnv(env, envKey, envValue)
		}
		if proxy != nil {
			env = proxyEnvironment(env, proxy.port, netEnv)
		}
		args, extra, err := sandbox.Command(launcher, policy, s, argv)
		if err != nil {
			return nil, nil, err
		}
		return args, append(env, extra...), nil
	}
	sb.view = sandboxView(s, policy, what, home, userRoot, refs)
	sb.view.Network = settings.NetworkOpen
	if proxy != nil {
		sb.view.Network, sb.view.Hosts, sb.view.Forwarded = settings.NetworkAllowlist, hosts, forwarded
		sb.view.Notes = append(sb.view.Notes, netNotes...)
	}
	return sb, nil
}

// taskContaining is the task whose worktree is dir or holds it (dir from
// cleanFolder).
func taskContaining(s agenttask.Store, dir string) (agenttask.Task, bool) {
	for _, tasks := range s {
		for _, t := range tasks {
			if t.Worktree != "" && inFolder(t.Worktree, dir) {
				return t, true
			}
		}
	}
	return agenttask.Task{}, false
}

// branchFolder is the folder of refs/heads a task's branch is in ("flint"
// for flint/fix-login): what a confined agent may write of the branches.
func branchFolder(branch string) string {
	return path.Dir(branch)
}

// gitGrants asks git where worktree's git data is and returns what a
// confined agent may write of it, and the common git folder: the
// worktree's own git folder (first), the common folder's objects, and the
// folder of its branch under refs/heads and logs/refs/heads. Not the other
// branches' folders, tags, hooks, config, packed-refs or the top. A folder
// that is no linked worktree (its git folder is the common one), a branch
// at the top of refs/heads (its folder holds every branch) and a
// repository with the reftable format (one folder for every ref) cannot be
// granted.
func gitGrants(ctx context.Context, worktree, branch string) (sandbox.AgentWorktree, string, error) {
	repo, err := git.Open(ctx, worktree)
	if err != nil {
		return sandbox.AgentWorktree{}, "", fmt.Errorf("git in %s: %w", worktree, err)
	}
	gitDir, common := realPath(repo.GitDir), realPath(repo.CommonDir)
	if gitDir == common || filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
		return sandbox.AgentWorktree{}, "", fmt.Errorf("%s is not a worktree of its repository", worktree)
	}
	if isDir(filepath.Join(common, "reftable")) {
		return sandbox.AgentWorktree{}, "", errors.New("the repository keeps its branches in the reftable format, whose one folder holds every branch: the sandbox cannot give the agent its branch alone")
	}
	folder := branchFolder(branch)
	if branch == "" || folder == "." || path.Clean(branch) != branch || path.IsAbs(branch) || strings.Contains(branch, "..") {
		return sandbox.AgentWorktree{}, "", fmt.Errorf("the task's branch %q is at the top of refs/heads, next to every other branch: set a branch prefix ending in / (Settings ▸ Agents ▸ Agent tasks) for sandboxed tasks", branch)
	}
	w := sandbox.AgentWorktree{Path: worktree, GitWrite: []string{gitDir, filepath.Join(common, "objects")}}
	for _, top := range []string{"refs/heads", "logs/refs/heads"} {
		dir := filepath.Join(common, filepath.FromSlash(top), filepath.FromSlash(folder))
		// Git writes a branch's lock file next to it and creates the
		// folder only when it is missing: the sandbox grants what exists.
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return sandbox.AgentWorktree{}, "", fmt.Errorf("git's folder for the task's branch: %w", err)
		}
		w.GitWrite = append(w.GitWrite, dir)
	}
	return w, common, nil
}

// engineHome describes the engine's configuration folder, from the driver
// registered under engine (agentsession.StateDirs); false for an engine
// that says nothing (a custom agent: the user adds its folder to
// agentTasks.sandboxWritable).
func (a *App) engineHome(engine, home string) (as.EngineHome, bool) {
	if a.agentMgr == nil {
		return as.EngineHome{}, false
	}
	sd, ok := a.agentMgr.Driver(engine).(as.StateDirs)
	if !ok {
		return as.EngineHome{}, false
	}
	return sd.SandboxHome(home, os.Getenv), true
}

// engineRoots are the configuration folders of every registered engine
// that has one: no folder the user adds may be, hold or sit inside one.
func (a *App) engineRoots(home string) []string {
	if a.agentMgr == nil {
		return nil
	}
	var out []string
	for _, name := range a.agentMgr.Agents() {
		if h, ok := a.engineHome(name, home); ok && !slices.Contains(out, h.Root) {
			out = append(out, h.Root)
		}
	}
	return out
}

// expandAll replaces a leading ~/ in each folder with home.
func expandAll(dirs []string, home string) []string {
	out := make([]string, len(dirs))
	for i, d := range dirs {
		out[i] = settings.ExpandHome(d, home)
	}
	return out
}

// sandboxView is what the chat header and the step card say of a confined
// chat: where its agent writes (as the user reads it), local sockets, this
// system's gaps and what was not granted. userRoot is the engine's
// configuration folder the chat has a private copy of, refs the branch
// folders it may write.
func sandboxView(s sandbox.Support, p sandbox.Policy, what sandbox.AgentWhat, home, userRoot string, refs []string) *as.SandboxView {
	v := &as.SandboxView{Mechanism: s.Mechanism, LocalSockets: p.LocalSockets || runtime.GOOS == "darwin" && p.Network, Notes: slices.Clone(p.Notes)}
	if runtime.GOOS == "linux" {
		v.Gaps = slices.Clone(s.Gaps)
	}
	seen := map[string]bool{}
	add := func(w string) {
		if !seen[w] {
			seen[w] = true
			v.Writes = append(v.Writes, w)
		}
	}
	first := true
	for _, w := range p.Write {
		switch what[w] {
		case "worktree":
			if first {
				add("the worktree")
				first = false
			} else {
				add("the worktree " + tildePath(w, home))
			}
		case "git":
			add("git's objects and the branches " + strings.Join(refs, ", "))
		case "state":
			add("its login " + tildePath(w, home))
		case "device":
		default:
			add(tildePath(w, home))
		}
	}
	if userRoot != "" {
		add("its own data, in a private copy of " + tildePath(userRoot, home) + " for this task")
	}
	return v
}

// markSandboxed remembers, on every task whose worktree a confined chat
// is about to work in, that a confined agent could write it, and the
// common git folder its links must lead to (git.Guard), keyed by worktree.
// It is saved before the agent starts: a chat whose mark cannot be saved
// does not start.
func (a *App) markSandboxed(common map[string]string) error {
	err := a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		changed := false
		for worktree, c := range common {
			id := s.ByWorktree(worktree)
			if id == "" {
				continue
			}
			if _, t, ok := s.Find(id); ok && (!t.Sandboxed || t.GitCommon != c) {
				changed = true
				s = s.Update(id, func(t agenttask.Task) agenttask.Task {
					t.Sandboxed, t.GitCommon = true, c
					return t
				})
			}
		}
		if !changed {
			return nil, errUnchanged
		}
		return s, nil
	})
	if errors.Is(err, errUnchanged) {
		return nil
	}
	return err
}

// sandboxedWorktree: dir is in the worktree of an agent task that a
// confined agent worked in, or will (the setting is on). Flint runs none of
// such a folder's code outside the sandbox (runTrusted): the agent wrote
// it, and its project settings, hooks and build files would run with the
// user's rights.
func (a *App) sandboxedWorktree(dir string) bool {
	if dir == "" {
		return false
	}
	dir = cleanFolder(dir)
	on := a.currentSettings().AgentTasks.Confined()
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if t.Worktree != "" && (t.Sandboxed || on) && inFolder(t.Worktree, dir) {
				return true
			}
		}
	}
	return false
}

// markedSandboxed: dir is in the worktree of a task marked Sandboxed.
func (a *App) markedSandboxed(dir string) bool {
	dir = cleanFolder(dir)
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if t.Sandboxed && t.Worktree != "" && inFolder(t.Worktree, dir) {
				return true
			}
		}
	}
	return false
}

// runTrusted: Flint may run dir's own code outside the sandbox (language
// servers, headless agents, terminals, run configurations, git hooks): dir
// is trusted and no confined agent wrote it.
func (a *App) runTrusted(dir string) bool {
	return a.isTrusted(dir) && !a.sandboxedWorktree(dir)
}

// gitGuard is git.Guard: git does not run in the worktree of a task a
// confined agent worked in (nor name it in its arguments, as git worktree
// remove does) when the worktree's links to its repository are no longer
// what git made (sandbox.GitLinks).
func (a *App) gitGuard(dir string, args []string) error {
	dir = cleanFolder(dir)
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if !t.Sandboxed || t.Worktree == "" || t.GitCommon == "" {
				continue
			}
			if !inFolder(t.Worktree, dir) && !slices.ContainsFunc(args, func(arg string) bool { return filepath.IsAbs(arg) && inFolder(t.Worktree, cleanFolder(arg)) }) {
				continue
			}
			if _, err := os.Lstat(t.Worktree); errors.Is(err, os.ErrNotExist) {
				continue // nothing left to redirect git through
			}
			if err := sandbox.GitLinks(realPath(t.Worktree), t.GitCommon); err != nil {
				return fmt.Errorf("the agent changed how git finds this worktree's repository (%v): Flint will not run git in it. Look at the worktree before you remove it or run git there yourself", err)
			}
		}
	}
	return nil
}

// inFolder: p is root or inside it (both cleaned).
func inFolder(root, p string) bool {
	root, p = filepath.Clean(root), filepath.Clean(p)
	return p == root || strings.HasPrefix(p, root+string(filepath.Separator))
}

// AgentSandboxSupport says whether this system can run agents in the
// sandbox, and with what, for Settings ▸ Agents ▸ Agent tasks.
type AgentSandboxSupport struct {
	Available bool     `json:"available"`
	Mechanism string   `json:"mechanism"`
	Reason    string   `json:"reason"`
	Gaps      []string `json:"gaps"`
	// LocalSocketsAlwaysOpen: this system cannot close local sockets while
	// the network is open (macOS).
	LocalSocketsAlwaysOpen bool `json:"localSocketsAlwaysOpen"`
	// Allowlist: "Only listed hosts" can be enforced here; AllowlistReason
	// says why not (agentTasks.sandboxNetwork).
	Allowlist       bool   `json:"allowlist"`
	AllowlistReason string `json:"allowlistReason"`
}

// AgentSandboxSupport reports what Settings shows next to "Run agent tasks
// in a sandbox".
func (s *SettingsAPI) AgentSandboxSupport() AgentSandboxSupport {
	p := probeSandbox()
	gaps := slices.Clone(p.Gaps)
	if gaps == nil {
		gaps = []string{}
	}
	out := AgentSandboxSupport{Available: p.Available, Mechanism: p.Mechanism, Reason: p.Reason, Gaps: gaps, LocalSocketsAlwaysOpen: runtime.GOOS == "darwin"}
	if p.Available {
		// Without local sockets: Settings says apart that the two settings
		// cannot be combined (agentTasks.sandboxLocalSockets).
		out.Allowlist, out.AllowlistReason = allowlistSupport(p, false)
	}
	return out
}

// allowlistSupport says whether agentTasks.sandboxNetwork "allowlist" can be
// enforced by s here with agentTasks.sandboxLocalSockets localSockets, and
// why not (sandbox.AgentAllowlist): never on macOS, never with local
// sockets, never without the seccomp socket filter. Tests replace
// sandboxGOOS.
func allowlistSupport(s sandbox.Support, localSockets bool) (bool, string) {
	return sandbox.AgentAllowlist(sandboxGOOS, s, localSockets, probeLoopback)
}

// sandboxGOOS is the system allowlistSupport decides for.
var sandboxGOOS = runtime.GOOS
