package main

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"

	as "flint/internal/agentsession"
	"flint/internal/config"
	"flint/internal/extensions/sandbox"
	"flint/internal/settings"
)

// The defaults of the agent sandbox (docs/design/agent-sandbox-defaults.md):
// when agent tasks are confined without the user having said so, the build
// caches a confined agent uses, and confined chats in workspace folders.

// agentSandboxWorkspaceOff ends the error of a workspace chat that must be
// confined and cannot be: the way out.
const agentSandboxWorkspaceOff = "switch off “Confine chats in workspace folders” in Settings ▸ Agents ▸ Agent tasks to run them without it"

// sandboxMode says whether agent tasks are confined, from the setting's
// value, this installation's default (appState.AgentSandboxDefault), the
// system and what it supports; why is set when the answer is "no" only
// because this system lacks something ("auto"). It is the one place that
// reads agentTasks.sandbox.
//
//   - "on", and any value this Flint does not know (a newer one's), confine.
//   - "off" does not.
//   - "" is the installation's default: "auto" for a new installation, "off"
//     for an existing one, and a missing marker counts as "off".
//   - "auto" confines where sandboxAuto says the system can do it properly.
func sandboxMode(value, installDefault, goos string, s sandbox.Support) (on bool, why string) {
	if goos == "windows" {
		// Flint has no Windows sandbox: no value confines (stage c); an agent
		// runs unconfined only after the user's switch (internal/unconfined).
		return false, "Flint has no sandbox for Windows"
	}
	if value == settings.SandboxDefault {
		value = installDefault
	}
	switch value {
	case settings.SandboxOff, settings.SandboxDefault:
		return false, ""
	case settings.SandboxAuto:
		return sandboxAuto(goos, s)
	}
	return true, ""
}

// sandboxAuto is the one table of systems where "auto" is on: Linux with
// Landlock and the seccomp socket filter. Without seccomp, local sockets
// (the Docker socket, ssh-agent) stay open: a sandbox the user did not
// choose with its gaps in view. macOS stays off: Claude Code keeps its login
// in the Keychain, which the profile closes (docs/design/agent-sandbox.md,
// "Unverified"); the explicit "on" works there.
func sandboxAuto(goos string, s sandbox.Support) (bool, string) {
	switch goos {
	case "linux":
		switch {
		case !s.Available:
			return false, s.Reason
		case !s.SocketFilter:
			return false, "this system has no seccomp socket filter, so the sandbox cannot close local sockets (the Docker socket, ssh-agent)"
		}
		return true, ""
	case "darwin":
		return false, "off by default on macOS: Claude Code keeps its login in the Keychain, which the sandbox closes"
	}
	if s.Reason != "" {
		return false, s.Reason
	}
	return false, "Flint has no sandbox for " + goos
}

// tasksConfined says whether agents in agent tasks' worktrees are confined
// now (sandboxMode with the current settings, this installation's default and
// the system), and why not when only the system is missing something.
// Every reader goes through it, so none reads the raw setting by mistake.
func (a *App) tasksConfined() (on bool, why string) {
	value := a.currentSettings().AgentTasks.Sandbox
	a.stateMu.Lock()
	def := a.state.AgentSandboxDefault
	a.stateMu.Unlock()
	eff := value
	if eff == settings.SandboxDefault {
		eff = def
	}
	// Probing starts nothing on macOS and is cached on Linux; only "auto"
	// needs it.
	var s sandbox.Support
	if eff == settings.SandboxAuto {
		s = probeSandbox()
	}
	return sandboxMode(value, def, sandboxGOOS, s)
}

// sandboxInstallDefault is the installation's default of agentTasks.sandbox,
// from what existed before this Flint's first start: "auto" for a new
// installation (neither settings.json nor state.json), "off" with a notice
// pending for an existing one.
func sandboxInstallDefault(stateExisted, settingsExisted bool) (def, notice string) {
	if !stateExisted && !settingsExisted {
		return settings.SandboxAuto, ""
	}
	return settings.SandboxOff, noticePending
}

// The values of appState.AgentSandboxNotice.
const (
	noticePending = "pending"
	noticeDone    = "done"
)

// recordSandboxDefault writes the installation's default into state.json
// once, at the first start of a Flint that has it; it never changes it.
func (a *App) recordSandboxDefault(stateExisted, settingsExisted bool) error {
	a.stateMu.Lock()
	defer a.stateMu.Unlock()
	if a.state.AgentSandboxDefault != "" {
		return nil
	}
	next := a.state
	next.AgentSandboxDefault, next.AgentSandboxNotice = sandboxInstallDefault(stateExisted, settingsExisted)
	if err := config.SaveJSON(a.statePath(), next); err != nil {
		return err
	}
	a.state = next
	return nil
}

// agentCacheRoot is Flint's cache folder, where confined agents' caches and
// the private folders of workspace chats go (tests replace it).
var agentCacheRoot = func() (string, error) {
	dir, err := os.UserCacheDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "Flint"), nil
}

// chatCaches are the build caches of one confined chat.
type chatCaches struct {
	mode    string   // settings.CachesSeparate or CachesYours
	folders []string // granted
	vars    []string // KEY=value for the agent's environment (separate only)
}

// buildCaches is the build caches a confined agent gets (agentTasks.
// sandboxCaches): folders of its own, made here and granted one by one, and
// the variables that point the tools at them, or the user's own list.
func (a *App) buildCaches(cfg settings.AgentTasks, home string) (chatCaches, error) {
	if cfg.YourCaches() {
		c := chatCaches{mode: settings.CachesYours}
		for _, f := range sandbox.BuildCaches(runtime.GOOS, home, os.Getenv) {
			if isDir(f.Path) {
				c.folders = append(c.folders, f.Path)
			}
		}
		return c, nil
	}
	root, err := agentCacheRoot()
	if err != nil {
		return chatCaches{}, fmt.Errorf("Flint's cache folder: %w", err)
	}
	dir := filepath.Join(root, "agent-caches")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return chatCaches{}, fmt.Errorf("the agents' cache folder: %w", err)
	}
	c := chatCaches{mode: settings.CachesSeparate, vars: sandbox.CacheVars(dir)}
	for _, f := range sandbox.SeparateCaches(dir) {
		if err := os.MkdirAll(f.Path, 0o700); err != nil {
			return chatCaches{}, fmt.Errorf("the agents' cache folder: %w", err)
		}
		c.folders = append(c.folders, f.Path)
	}
	return c, nil
}

// withoutGitSigning adds commit.gpgSign=false and tag.gpgSign=false to env
// through GIT_CONFIG_COUNT, after any entries it already has: signing needs
// ~/.gnupg, ~/.ssh or an agent's socket, which the sandbox closes, so a
// signed commit would fail and the task could not finish. The user signs
// when they merge.
func withoutGitSigning(env []string) []string {
	n := 0
	for _, kv := range env {
		if v, ok := strings.CutPrefix(kv, "GIT_CONFIG_COUNT="); ok {
			if c, err := strconv.Atoi(v); err == nil && c > 0 {
				n = c
			} else {
				n = 0
			}
		}
	}
	for i, key := range []string{"commit.gpgSign", "tag.gpgSign"} {
		env = as.SetEnv(env, "GIT_CONFIG_KEY_"+strconv.Itoa(n+i), key)
		env = as.SetEnv(env, "GIT_CONFIG_VALUE_"+strconv.Itoa(n+i), "false")
	}
	return as.SetEnv(env, "GIT_CONFIG_COUNT", strconv.Itoa(n+2))
}

// probeReadOnly says whether this system can make a path read-only inside a
// writable folder (tests replace it).
var probeReadOnly = sandbox.ProbeReadOnly

// workspaceSandbox is the sandbox of a chat in a workspace folder
// (agentTasks.sandboxWorkspaceChats "on"): the folder is writable and its
// .git is not (a read-only bind mount on Linux, a profile deny on macOS), so
// the agent edits files and the user commits. It starts only at the top of a
// git working tree: the mount needs something to mount over, and an agent
// that could create <folder>/.git would control the repository every later
// git in the folder uses. A chat that cannot be confined does not start.
func (a *App) workspaceSandbox(cfg settings.AgentTasks, cwd, engine string) (*chatSandbox, error) {
	fail := func(err error) (*chatSandbox, error) {
		return nil, fmt.Errorf("the sandbox cannot start this agent: %w (or %s)", err, agentSandboxWorkspaceOff)
	}
	s := probeSandbox()
	if !s.Available {
		return nil, fmt.Errorf("the sandbox is not available here (%s): %s", s.Reason, agentSandboxWorkspaceOff)
	}
	if sandboxGOOS == "darwin" {
		return fail(errors.New(workspaceDarwinReason))
	}
	s.ReadOnly, s.ReadOnlyReason = probeReadOnly()
	if runtime.GOOS == "linux" && !s.ReadOnly {
		return fail(fmt.Errorf("it cannot keep .git read-only here (%s)", s.ReadOnlyReason))
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return fail(err)
	}
	home = realPath(home)
	folder := cleanFolder(cwd)
	info, err := os.Lstat(filepath.Join(folder, ".git"))
	switch {
	case err != nil:
		return fail(fmt.Errorf("%s is not the top of a git working tree (it has no .git): a confined chat in a workspace folder needs one", folder))
	case info.Mode()&os.ModeSymlink != 0:
		return fail(fmt.Errorf("%s/.git is a symbolic link", folder))
	case !info.IsDir() && !info.Mode().IsRegular():
		return fail(fmt.Errorf("%s/.git is neither a folder nor a file", folder))
	}
	if info.Mode().IsRegular() {
		if dir, err := gitDirInside(folder); err != nil {
			return fail(err)
		} else if dir != "" {
			return fail(fmt.Errorf("the git folder %s of this working tree lies inside %s, where the agent could write its hooks and config", dir, folder))
		}
	}
	root, err := agentCacheRoot()
	if err != nil {
		return fail(fmt.Errorf("Flint's cache folder: %w", err))
	}
	sum := sha256.Sum256([]byte(folder))
	return a.startSandbox(sandboxSpec{
		cfg: cfg, s: s, cwd: cwd, engine: engine, home: home, workspace: true, folder: folder, off: agentSandboxWorkspaceOff,
		worktrees:   []sandbox.AgentWorktree{{Path: folder, Workspace: true}},
		readOnly:    []string{filepath.Join(folder, ".git")},
		privateBase: filepath.Join(root, "agent-homes", hex.EncodeToString(sum[:8])),
	})
}

// gitDirInside reads folder's .git file ("gitdir: <path>", relative to the
// folder) and the git folder's commondir, and returns the one that lies
// inside folder ("" when neither does). The agent can write everything
// inside the folder except <folder>/.git, so a git folder there (git init
// --separate-git-dir) would let it plant hooks and config. A .git file that
// cannot be read or understood is an error: the chat fails closed.
func gitDirInside(folder string) (string, error) {
	data, err := os.ReadFile(filepath.Join(folder, ".git"))
	if err != nil {
		return "", fmt.Errorf("%s/.git cannot be read: %w", folder, err)
	}
	line, _, _ := strings.Cut(string(data), "\n")
	target, ok := strings.CutPrefix(strings.TrimSpace(line), "gitdir:")
	target = strings.TrimSpace(target)
	if !ok || target == "" {
		return "", fmt.Errorf("%s/.git is a file without a gitdir line", folder)
	}
	if !filepath.IsAbs(target) {
		target = filepath.Join(folder, target)
	}
	dirs := []string{realPath(target)}
	if c, err := os.ReadFile(filepath.Join(target, "commondir")); err == nil {
		common := strings.TrimSpace(string(c))
		if !filepath.IsAbs(common) {
			common = filepath.Join(target, common)
		}
		dirs = append(dirs, realPath(common))
	}
	top := filepath.Join(realPath(folder), ".git")
	for _, d := range dirs {
		if inFolder(realPath(folder), d) && d != top {
			return d, nil
		}
	}
	return "", nil
}

// confinedFolders are the workspace folders with a confined chat running,
// for Flint's own runs there (git, headless agents).
type confinedFolders struct {
	mu sync.Mutex
	m  map[string]*confinedFolder
}

type confinedFolder struct {
	chats int
}

func (c *confinedFolders) add(folder string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.m == nil {
		c.m = map[string]*confinedFolder{}
	}
	f := c.m[folder]
	if f == nil {
		f = &confinedFolder{}
		c.m[folder] = f
	}
	f.chats++
}

func (c *confinedFolders) remove(folder string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if f := c.m[folder]; f != nil {
		if f.chats--; f.chats <= 0 {
			delete(c.m, folder)
		}
	}
}

// containing is the confined folder that is dir or holds it.
func (c *confinedFolders) containing(dir string) (string, *confinedFolder, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	for folder, f := range c.m {
		if inFolder(folder, dir) {
			return folder, &confinedFolder{chats: f.chats}, true
		}
	}
	return "", nil, false
}

// inConfinedWorkspace: dir is in a workspace folder where a confined chat
// runs, or where one would start (the setting is on and no agent task's
// worktree holds it).
func (a *App) inConfinedWorkspace(dir string) bool {
	if dir == "" {
		return false
	}
	dir = cleanFolder(dir)
	if _, _, ok := a.chatSandboxes.folders.containing(dir); ok {
		return true
	}
	if !a.workspaceChatsConfined() {
		return false
	}
	_, inTask := taskContaining(a.taskStore(), dir)
	return !inTask
}

// untrustedAgentRun reports a folder in which Flint's own headless agents
// (commit messages, inline edits) load no project agent settings: its code
// is not trusted to run (runTrusted), or a confined chat may have written
// its .claude/settings.json hooks.
func (a *App) untrustedAgentRun(dir string) bool {
	return a.untrustedRun(dir) || a.inConfinedWorkspace(dir)
}

// gitUntrusted is git.Untrusted: no hooks in a folder whose code is not
// trusted, nor in a confined workspace folder while a confined chat runs
// there: a hook in .git/hooks may run a script, a pre-commit configuration
// or a lefthook file that the agent can edit.
func (a *App) gitUntrusted(dir string) bool {
	if !a.runTrusted(dir) {
		return true
	}
	if dir == "" {
		return false
	}
	_, _, ok := a.chatSandboxes.folders.containing(cleanFolder(dir))
	return ok
}

// plantedRepository is the first folder from dir up to (not including) the
// top of a workspace folder that could have been confined that has a .git of
// its own: the agent may have made a repository there, with a configuration
// that runs commands (core.fsmonitor, core.sshCommand). It holds whenever a
// chat runs there, and, while sandboxWorkspaceChats is on, also after the chat
// ended or Flint restarted, for every folder outside a task's worktree (as
// inConfinedWorkspace). The top is the outermost folder from dir up that has a
// .git: a confined chat starts only at the top of a working tree, but Flint no
// longer knows which one, so a repository nested in another is refused too.
// With the setting off and no chat running nothing is refused.
func (a *App) plantedRepository(dir string) string {
	dir = cleanFolder(dir)
	top, _, running := a.chatSandboxes.folders.containing(dir)
	if !running {
		if !a.workspaceChatsConfined() {
			return ""
		}
		if _, inTask := taskContaining(a.taskStore(), dir); inTask {
			return ""
		}
	}
	outer := ""
	for d := dir; ; d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			outer = d
		}
		if filepath.Dir(d) == d {
			break
		}
	}
	if outer != "" {
		top = outer
	} else if !running {
		return ""
	}
	for d := dir; d != top && inFolder(top, d); d = filepath.Dir(d) {
		if _, err := os.Lstat(filepath.Join(d, ".git")); err == nil {
			return d
		}
	}
	return ""
}
