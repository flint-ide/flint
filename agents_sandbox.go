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
	"flint/internal/config"
	"flint/internal/egress"
	"flint/internal/extensions/sandbox"
	"flint/internal/git"
	"flint/internal/pathcmp"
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
	// folder is the workspace folder of a workspace chat (real path), ""
	// for a task chat.
	folder string
}

// close ends what the sandbox holds (the proxy): a chat that did not start.
func (sb *chatSandbox) close() {
	if sb != nil {
		sb.egress.close()
	}
}

// release ends the sandbox of a chat that has ended or was replaced: its
// proxy, and its place among the confined workspace folders.
func (sb *chatSandbox) release(folders *confinedFolders) {
	if sb.folder != "" {
		folders.remove(sb.folder)
	}
	sb.close()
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
		info.Unconfined, info.UnconfinedNotes = a.unconfinedAgentChat()
		return
	}
	info.Sandbox = sb.view
	a.chatSandboxes.set(info.ID, sb)
	sb.egress.bindChat(info.ID)
}

// chatSandboxes are the running confined chats' sandboxes, by chat id.
type chatSandboxes struct {
	m sync.Map
	// folders are the workspace folders confined chats run in.
	folders confinedFolders
}

func (c *chatSandboxes) set(id string, sb *chatSandbox) {
	if sb != nil {
		old, had := c.m.Swap(id, sb)
		if had && old == sb {
			return
		}
		if had {
			old.(*chatSandbox).release(&c.folders)
		}
		if sb.folder != "" {
			c.folders.add(sb.folder)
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
		v.(*chatSandbox).release(&c.folders)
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
// chat is not to be confined, an error when it must be and cannot be.
//
// A chat in an agent task's worktree is confined when the task setting is on
// (tasksConfined: an explicit "on", or "auto"/the installation's default on
// a system that has what it needs). A chat in any other folder is confined
// only with agentTasks.sandboxWorkspaceChats "on" (agents_sandbox_workspace.go).
// Before a task's sandbox is returned, the tasks are marked (persisted) as
// worked in by a confined agent: from then on Flint guards its git there and
// runs none of the worktree's code unconfined (sandboxedWorktree). def is
// the defined agent the chat starts as (nil otherwise); this version
// ignores it: per-agent sandbox settings plug in here.
func (a *App) agentSandbox(ctx context.Context, cwd, engine string, def *agentdefs.Definition) (*chatSandbox, error) {
	_ = def
	cfg := a.currentSettings().AgentTasks
	store := a.taskStore()
	if _, ok := taskContaining(store, cleanFolder(cwd)); !ok {
		if !a.workspaceChatsConfined() {
			return nil, nil
		}
		return a.workspaceSandbox(cfg, cwd, engine)
	}
	if on, _ := a.tasksConfined(); !on {
		return nil, nil
	}
	return a.taskSandbox(ctx, cfg, store, cwd, engine)
}

// sandboxSpec is what taskSandbox and workspaceSandbox decide and
// startSandbox builds a chat's sandbox from.
type sandboxSpec struct {
	cfg         settings.AgentTasks
	s           sandbox.Support
	cwd, engine string
	home        string
	worktrees   []sandbox.AgentWorktree
	// readOnly are paths inside a worktree the agent may not change (a
	// workspace chat's .git).
	readOnly []string
	// privateBase holds the engine's private folder ("<base>/<engine>").
	privateBase string
	// privateIsGranted: privateBase lies in a folder the policy grants
	// anyway (a task's git folder); otherwise it is granted by itself.
	privateIsGranted bool
	// refs are the branch folders a task chat may write.
	refs []string
	// workspace: the chat is in a workspace folder, not in a task's worktree.
	workspace bool
	folder    string
	// off ends the errors: the setting that turns this confinement off.
	off string
	// before runs once the policy is built, before the chat may start (a
	// task chat's tasks are marked).
	before func() error
}

// taskSandbox is the sandbox of a chat in an agent task's worktree.
func (a *App) taskSandbox(ctx context.Context, cfg settings.AgentTasks, store agenttask.Store, cwd, engine string) (*chatSandbox, error) {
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
	return a.startSandbox(sandboxSpec{
		cfg: cfg, s: s, cwd: cwd, engine: engine, home: home, worktrees: worktrees, refs: refs, off: agentSandboxOff,
		privateBase: filepath.Join(worktrees[0].GitWrite[0], "flint-agent"), privateIsGranted: true,
		before: func() error {
			if err := a.markSandboxed(common); err != nil {
				return fmt.Errorf("cannot remember the task as sandboxed: %w", err)
			}
			return nil
		},
	})
}

// startSandbox builds the sandbox of spec: the engine's private folder, the
// network allowlist and its proxy, the build caches, the policy and the
// confiner that wraps the agent's command.
func (a *App) startSandbox(spec sandboxSpec) (sb *chatSandbox, retErr error) {
	cfg, s, home, engine := spec.cfg, spec.s, spec.home, spec.engine
	fail := func(err error) (*chatSandbox, error) {
		return nil, fmt.Errorf("the sandbox cannot start this agent: %w (or %s)", err, spec.off)
	}
	var envKey, envValue, userRoot string
	var login []string
	var err error
	if h, ok := a.engineHome(engine, home); ok {
		private := filepath.Join(spec.privateBase, h.Name)
		if login, err = as.PrivateHome(h, private); err != nil {
			return fail(err)
		}
		if !spec.privateIsGranted {
			login = append(login, private)
		}
		envKey, envValue, userRoot = h.Env, private, h.Root
	}
	var proxy *chatEgress
	var netEnv, hosts, forwarded, netNotes []string
	var forward []int
	if cfg.Allowlist() {
		if ok, why := allowlistSupport(s, cfg.SandboxLocalSockets); !ok {
			return nil, fmt.Errorf("the sandbox cannot limit this agent's network to Flint's proxy here (%s): set “Network for confined agents” (agentTasks.sandboxNetwork) to Open in Settings ▸ Agents ▸ Agent tasks (or %s)", why, spec.off)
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
		if a.mcp != nil && a.allowMCP(spec.cwd) {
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
	caches, err := a.buildCaches(cfg, home)
	if err != nil {
		return fail(err)
	}
	policy, what, err := sandbox.BuildAgent(sandbox.AgentRequest{
		Allowlist: cfg.Allowlist(), Forward: forward,
		GOOS: runtime.GOOS, Home: home, ConfigDir: realPath(a.configDir), RunDir: hostmode.RunDir(a.configDir),
		Worktrees: spec.worktrees, ReadOnly: spec.readOnly, TempDirs: scriptTempDirs(), State: login,
		Caches:       caches.folders,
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
	if spec.before != nil {
		if err := spec.before(); err != nil {
			return fail(err)
		}
	}
	sb = &chatSandbox{folder: spec.folder}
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
		for _, kv := range caches.vars {
			k, v, _ := strings.Cut(kv, "=")
			env = as.SetEnv(env, k, v)
		}
		if !spec.workspace {
			env = withoutGitSigning(env)
		}
		args, extra, err := sandbox.Command(launcher, policy, s, argv)
		if err != nil {
			return nil, nil, err
		}
		return args, append(env, extra...), nil
	}
	sb.view = sandboxView(s, policy, what, home, userRoot, spec.refs, envValue)
	sb.view.Network = settings.NetworkOpen
	sb.view.GitReadOnly = spec.workspace
	sb.view.Caches = caches.mode
	sb.view.UnsignedCommits = !spec.workspace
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
		if h, ok := a.engineHome(name, home); ok && !slices.ContainsFunc(out, func(r string) bool { return pathcmp.Same(r, h.Root) }) {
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
func sandboxView(s sandbox.Support, p sandbox.Policy, what sandbox.AgentWhat, home, userRoot string, refs []string, private string) *as.SandboxView {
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
			if w != private {
				add("its login " + tildePath(w, home))
			}
		case "cache":
			add("build cache " + tildePath(w, home))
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
	on, _ := a.tasksConfined()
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
	if sub := a.plantedRepository(dir); sub != "" {
		return fmt.Errorf("the agent made a repository in %s: Flint will not run git there", sub)
	}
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
	return pathcmp.Within(root, p)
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
	// TasksOn is whether agent tasks are confined now (the setting, this
	// installation's default and the system together). DefaultOn: what the
	// unset setting means here; DefaultReason says why it is off on this
	// system when the setting is "auto" or the default is "auto".
	TasksOn   bool `json:"tasksOn"`
	DefaultOn bool `json:"defaultOn"`
	// AutoOn is what "auto" gives here; AutoReason says why it is off.
	AutoOn        bool   `json:"autoOn"`
	AutoReason    string `json:"autoReason"`
	DefaultReason string `json:"defaultReason"`
	// Workspace: chats in workspace folders can be confined here (the
	// sandbox with a read-only .git); WorkspaceReason says why not.
	Workspace       bool   `json:"workspace"`
	WorkspaceReason string `json:"workspaceReason"`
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
	out.TasksOn, _ = s.app.tasksConfined()
	s.app.stateMu.Lock()
	def := s.app.state.AgentSandboxDefault
	s.app.stateMu.Unlock()
	out.DefaultOn, _ = sandboxMode(settings.SandboxDefault, def, sandboxGOOS, p)
	out.AutoOn, out.AutoReason = sandboxAuto(sandboxGOOS, p)
	if def == settings.SandboxAuto && !out.DefaultOn {
		// A new installation whose system cannot do it: why it stays off.
		_, out.DefaultReason = sandboxAuto(sandboxGOOS, p)
	}
	switch {
	case !p.Available:
		out.WorkspaceReason = p.Reason
	default:
		out.Workspace = true
		if sandboxGOOS == "darwin" {
			out.Workspace, out.WorkspaceReason = false, workspaceDarwinReason
		} else if sandboxGOOS == "linux" {
			out.Workspace, out.WorkspaceReason = probeReadOnly()
		}
	}
	if p.Available {
		// Without local sockets: Settings says apart that the two settings
		// cannot be combined (agentTasks.sandboxLocalSockets).
		out.Allowlist, out.AllowlistReason = allowlistSupport(p, false)
	}
	return out
}

// workspaceDarwinReason is why confined workspace chats are refused on macOS.
const workspaceDarwinReason = "on macOS .git is only a rule of the sandbox profile, and a hard link to a file in it has not been checked to be refused there"

// CacheView is one folder of the "your own caches" list, for Settings.
type CacheView struct {
	Tool string `json:"tool"`
	Path string `json:"path"`
	// State is "granted", "missing" (not installed or never used) or
	// "refused", with Reason.
	State  string `json:"state"`
	Reason string `json:"reason"`
}

// AgentSandboxCaches lists the build caches "Your own caches" would grant a
// confined agent on this system, each with whether it would be granted
// (sandbox.BuildCaches, checked as sandbox.BuildAgent checks them): only
// cache folders, never configuration or credentials.
func (s *SettingsAPI) AgentSandboxCaches() []CacheView {
	home, err := os.UserHomeDir()
	if err != nil {
		return []CacheView{}
	}
	home = realPath(home)
	req := sandbox.AgentRequest{GOOS: runtime.GOOS, Home: home, ConfigDir: realPath(s.app.configDir), RunDir: hostmode.RunDir(s.app.configDir),
		EngineRoots: s.app.engineRoots(home), Resolve: filepath.EvalSymlinks}
	out := []CacheView{}
	for _, f := range sandbox.BuildCaches(runtime.GOOS, home, os.Getenv) {
		v := CacheView{Tool: f.Tool, Path: tildePath(f.Path, home), State: "granted"}
		switch why := sandbox.CacheProblem(req, f.Path); {
		case why == "it doesn't exist":
			v.State, v.Reason = "missing", why
		case why != "":
			v.State, v.Reason = "refused", why
		}
		out = append(out, v)
	}
	return out
}

// AgentSandboxNotice reports whether to offer, once, to turn the sandbox on:
// this is an existing installation (the sandbox stays off for it), the offer
// was not answered yet, the sandbox is off and this system can do it
// properly.
func (s *SettingsAPI) AgentSandboxNotice() bool {
	s.app.stateMu.Lock()
	pending := s.app.state.AgentSandboxNotice == noticePending
	s.app.stateMu.Unlock()
	if !pending {
		return false
	}
	if on, _ := s.app.tasksConfined(); on {
		return false
	}
	ok, _ := sandboxAuto(sandboxGOOS, probeSandbox())
	return ok
}

// AnswerAgentSandboxNotice records the answer to the offer: turnOn saves
// agentTasks.sandbox "on". Either way it is not asked again.
func (s *SettingsAPI) AnswerAgentSandboxNotice(turnOn bool) error {
	if turnOn {
		if _, err := s.app.updateSettings(func(cur settings.Settings) settings.Settings {
			cur.AgentTasks.Sandbox = settings.SandboxOn
			return cur
		}); err != nil {
			return err
		}
	}
	s.app.stateMu.Lock()
	defer s.app.stateMu.Unlock()
	next := s.app.state
	next.AgentSandboxNotice = noticeDone
	if err := config.SaveJSON(s.app.statePath(), next); err != nil {
		return err
	}
	s.app.state = next
	return nil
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
