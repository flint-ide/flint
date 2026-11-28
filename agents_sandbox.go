package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"

	"flint/internal/agentdefs"
	"flint/internal/agenthost/hostmode"
	as "flint/internal/agentsession"
	"flint/internal/agenttask"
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
	// common are the worktrees' common git folders, by worktree, for the
	// task's mark (git.Guard).
	common map[string]string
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

// confined records a confined chat that started: its view for the UI and
// the mark on its tasks.
func (a *App) confined(info *as.SessionInfo, sb *chatSandbox) {
	if sb == nil {
		return
	}
	info.Sandbox = sb.view
	a.chatSandboxes.set(info.ID, sb.view)
	a.markSandboxed(sb)
}

// chatSandboxes are the views of the running confined chats, by chat id.
type chatSandboxes struct{ m sync.Map }

func (c *chatSandboxes) set(id string, v *as.SandboxView) {
	if v != nil {
		c.m.Store(id, v)
	}
}

func (c *chatSandboxes) get(id string) *as.SandboxView {
	v, _ := c.m.Load(id)
	view, _ := v.(*as.SandboxView)
	return view
}

func (c *chatSandboxes) drop(id string) { c.m.Delete(id) }

// agentSandbox returns the sandbox a chat of engine in cwd starts in, with
// the additional folders of ctx (a joint group's worktrees): nil when the
// setting is off or cwd is no agent task's worktree, an error when it must
// be confined and cannot be. def is the defined agent the chat starts as
// (nil otherwise); this version ignores it: per-agent sandbox settings plug
// in here.
func (a *App) agentSandbox(ctx context.Context, cwd, engine string, def *agentdefs.Definition) (*chatSandbox, error) {
	_ = def
	cfg := a.currentSettings().AgentTasks
	if !cfg.Confined() || len(a.tasksByFolder(cwd)) == 0 {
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
	sb := &chatSandbox{common: map[string]string{}}
	var worktrees []sandbox.AgentWorktree
	for _, dir := range append([]string{cwd}, as.Folders(ctx)...) {
		w, common, err := gitGrants(ctx, dir)
		if err != nil {
			return fail(err)
		}
		worktrees = append(worktrees, w)
		sb.common[filepath.Clean(dir)] = common
	}
	root, data := a.engineState(engine, home)
	policy, what, err := sandbox.BuildAgent(sandbox.AgentRequest{
		GOOS: runtime.GOOS, Home: home, ConfigDir: realPath(a.configDir), RunDir: hostmode.RunDir(a.configDir),
		Worktrees: worktrees, TempDirs: scriptTempDirs(), State: prepareState(root, data),
		Writable:     expandAll(cfg.SandboxWritable, home),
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
	sb.confiner = func(argv, env []string) ([]string, []string, error) {
		if !filepath.IsAbs(argv[0]) {
			return nil, nil, fmt.Errorf("%s is not an absolute path", argv[0])
		}
		args, extra, err := sandbox.Command(launcher, policy, s, argv)
		if err != nil {
			return nil, nil, err
		}
		return args, append(env, extra...), nil
	}
	sb.view = sandboxView(s, policy, what, home, root)
	return sb, nil
}

// gitGrants asks git where worktree's git data is and returns what a
// confined agent may write of it: the worktree's own git folder and the
// common folder's objects, refs, logs and reftable (those that exist), not
// its hooks, config or top. A folder that is no linked worktree (its git
// folder is the common one) cannot be granted without them.
func gitGrants(ctx context.Context, worktree string) (sandbox.AgentWorktree, string, error) {
	repo, err := git.Open(ctx, worktree)
	if err != nil {
		return sandbox.AgentWorktree{}, "", fmt.Errorf("git in %s: %w", worktree, err)
	}
	gitDir, common := realPath(repo.GitDir), realPath(repo.CommonDir)
	if gitDir == common || filepath.Dir(gitDir) != filepath.Join(common, "worktrees") {
		return sandbox.AgentWorktree{}, "", fmt.Errorf("%s is not a worktree of its repository", worktree)
	}
	w := sandbox.AgentWorktree{Path: worktree, GitWrite: []string{gitDir}}
	for _, part := range []string{"objects", "refs", "logs", "reftable"} {
		p := filepath.Join(common, part)
		if isDir(p) {
			w.GitWrite = append(w.GitWrite, p)
		}
	}
	return w, common, nil
}

// engineState is the engine's data folder and what of it the agent writes
// (agentsession.StateDirs), read from the driver registered under engine;
// "" and nil for an engine that says nothing (a custom agent: the user adds
// its folder to agentTasks.sandboxWritable).
func (a *App) engineState(engine, home string) (string, []string) {
	if a.agentMgr == nil {
		return "", nil
	}
	sd, ok := a.agentMgr.Driver(engine).(as.StateDirs)
	if !ok {
		return "", nil
	}
	return sd.SandboxState(home, os.Getenv)
}

// prepareState creates the data folders of an engine that are missing
// (Landlock grants only what exists, and the agent cannot create them in
// its read-only root) and leaves out the data files that don't exist yet
// (the engine writes them the first time it runs unconfined). Nothing is
// created when the root itself is missing, and only the given names inside
// it. A data entry with an extension is a file.
func prepareState(root string, data []string) []string {
	if root == "" || !isDir(root) {
		return nil
	}
	var out []string
	for _, d := range data {
		if filepath.Dir(d) != root {
			continue
		}
		if _, err := os.Lstat(d); err == nil {
			out = append(out, d)
			continue
		}
		if filepath.Ext(d) == "" && os.Mkdir(d, 0o700) == nil {
			out = append(out, d)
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
// system's gaps and what was not granted.
func sandboxView(s sandbox.Support, p sandbox.Policy, what sandbox.AgentWhat, home, stateRoot string) *as.SandboxView {
	v := &as.SandboxView{Mechanism: s.Mechanism, LocalSockets: p.LocalSockets || runtime.GOOS == "darwin", Notes: slices.Clone(p.Notes)}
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
			add("git's objects and refs")
		case "state":
			add("the agent's data in " + tildePath(stateRoot, home))
		case "device":
		default:
			add(tildePath(w, home))
		}
	}
	return v
}

// markSandboxed remembers, on every task whose worktree a confined chat
// works in, that a confined agent could write its git links, and the
// common git folder they must lead to (git.Guard).
func (a *App) markSandboxed(sb *chatSandbox) {
	err := a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		changed := false
		for worktree, common := range sb.common {
			id := s.ByWorktree(worktree)
			if id == "" {
				continue
			}
			if _, t, ok := s.Find(id); ok && (!t.Sandboxed || t.GitCommon != common) {
				changed = true
				s = s.Update(id, func(t agenttask.Task) agenttask.Task {
					t.Sandboxed, t.GitCommon = true, common
					return t
				})
			}
		}
		if !changed {
			return nil, errUnchanged
		}
		return s, nil
	})
	if err != nil && !errors.Is(err, errUnchanged) {
		a.logf("mark sandboxed task: %v", err)
	}
}

// gitGuard is git.Guard: git does not run in the worktree of a task a
// confined agent worked in (nor name it in its arguments, as git worktree
// remove does) when the worktree's links to its repository are no longer
// what git made (sandbox.GitLinks).
func (a *App) gitGuard(dir string, args []string) error {
	for _, tasks := range a.taskStore() {
		for _, t := range tasks {
			if !t.Sandboxed || t.Worktree == "" || t.GitCommon == "" {
				continue
			}
			if !inFolder(t.Worktree, dir) && !slices.ContainsFunc(args, func(arg string) bool { return filepath.IsAbs(arg) && inFolder(t.Worktree, arg) }) {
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
}

// AgentSandboxSupport reports what Settings shows next to "Run agent tasks
// in a sandbox".
func (s *SettingsAPI) AgentSandboxSupport() AgentSandboxSupport {
	p := probeSandbox()
	gaps := slices.Clone(p.Gaps)
	if gaps == nil {
		gaps = []string{}
	}
	return AgentSandboxSupport{Available: p.Available, Mechanism: p.Mechanism, Reason: p.Reason, Gaps: gaps, LocalSocketsAlwaysOpen: runtime.GOOS == "darwin"}
}
