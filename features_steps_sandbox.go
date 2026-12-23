package main

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"flint/internal/agenthost/hostmode"
	"flint/internal/extensions/sandbox"
	"flint/internal/feature"
	"flint/internal/redact"
	"flint/internal/runconfig"
)

// A workflow's script step in the sandbox (workflows.sandbox: "on"): every
// process of its run configuration starts through the sandbox launcher
// (Flint itself, sandbox.Main) with the policy of sandbox.BuildScript, the
// mechanism extensions run in. Nothing here decides what is allowed; it
// gathers the folders and wraps the commands.

// probeSandbox is what this system can enforce (tests replace it).
var probeSandbox = sandbox.Probe

// probeLoopback says whether a step can have a loopback of its own here
// (tests replace it). It runs once, the first time a step asks for one.
var probeLoopback = sandbox.ProbeLoopback

// probeTerminals says whether a step's pseudo-terminals can be its own here
// (tests replace it). It runs once, the first time a step asks for them.
var probeTerminals = sandbox.ProbeTerminals

// sandboxLauncher is the program that confines a process: Flint's own
// executable (tests replace it).
var sandboxLauncher = sandbox.Launcher

// stepTempBase is where a step's own temporary folder is made: /tmp, short
// and outside any repository, or the system's temporary folder without it
// (tests replace it).
var stepTempBase = func() string {
	if isDir("/tmp") {
		return "/tmp"
	}
	return os.TempDir()
}

// stepSandbox is the sandbox of one script step.
type stepSandbox struct {
	support  sandbox.Support
	policy   sandbox.Policy
	launcher string
	home     string
	// network is what the step asked for (feature.Network*), which the
	// policy may not give: its own loopback where none can be made.
	network string
	// private is the step's own temporary folder (TMPDIR), removed by
	// cleanup.
	private string
}

// stepSandbox builds the sandbox of a script step that runs in worktree,
// with a temporary folder of its own. It fails, so the step fails and
// nothing runs unconfined, when this system has no sandbox, or the worktree
// or the temporary folder cannot be granted. The caller calls cleanup once
// the run has ended.
func (a *App) stepSandbox(worktree string, sb feature.Sandbox) (*stepSandbox, error) {
	s := probeSandbox()
	if !s.Available {
		return nil, fmt.Errorf("the sandbox is not available here (%s): switch off “Run script steps in a sandbox” in Settings ▸ Workflows to run it without one (Flint asks you once per folder)", s.Reason)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, fmt.Errorf("the sandbox cannot run this step: %w", err)
	}
	home = realPath(home)
	network := sb.Network
	if network != feature.NetworkLoopback && network != feature.NetworkOn {
		network = feature.NetworkOff
	}
	if network == feature.NetworkLoopback {
		s.Loopback, s.LoopbackReason = probeLoopback()
	}
	if sb.Terminals {
		s.PrivateTerminals, s.PrivateTerminalsReason = probeTerminals()
	}
	private, err := os.MkdirTemp(stepTempBase(), "flint-step-")
	if err != nil {
		return nil, fmt.Errorf("the sandbox cannot run this step: its temporary folder: %w", err)
	}
	private = realPath(private)
	step := &stepSandbox{support: s, home: home, network: network, private: private}
	// The background host's run directory is derived from the
	// configuration folder as the host sees it, links not resolved.
	runDir := hostmode.RunDir(a.configDir)
	step.policy, err = sandbox.BuildScript(sandbox.ScriptRequest{
		GOOS: runtime.GOOS, Home: home, ConfigDir: realPath(a.configDir), RunDir: runDir,
		Worktree: worktree, PrivateTemp: private, TempDirs: scriptTempDirs(), Writable: sb.Writable,
		Network: network == feature.NetworkOn, Loopback: network == feature.NetworkLoopback && s.Loopback,
		LocalSockets: sb.LocalSockets, Terminals: sb.Terminals,
		Resolve: filepath.EvalSymlinks, ReadDir: sandbox.DirNames,
	})
	if err != nil {
		step.cleanup()
		return nil, fmt.Errorf("the sandbox cannot run this step: %w", err)
	}
	if network == feature.NetworkLoopback && !s.Loopback {
		step.policy.Notes = append(step.policy.Notes, fmt.Sprintf("network: its own loopback is not available here (%s): the step has no network", s.LoopbackReason))
	}
	if sb.Terminals && !s.PrivateTerminals {
		step.policy.Notes = append(step.policy.Notes, fmt.Sprintf("terminals: the step can open your other terminals too, read what you type there and print into them (no pseudo-terminals of its own here: %s)", s.PrivateTerminalsReason))
	}
	if step.launcher, err = sandboxLauncher(); err != nil {
		step.cleanup()
		return nil, fmt.Errorf("the sandbox cannot run this step: %w", err)
	}
	return step, nil
}

// cleanup removes the step's temporary folder (RemoveAll removes links, it
// does not follow them). A failure is logged and changes nothing else.
func (sb *stepSandbox) cleanup() {
	if err := os.RemoveAll(sb.private); err != nil {
		slog.Warn("workflows: remove a script step's temporary folder", "error", redact.Secrets(err.Error()))
	}
}

// causes are what a failed step most likely ran into, read from its output
// (sandbox.Explain), paths shown with ~, and why a socket was refused where
// its own loopback was asked for but cannot be made.
func (sb *stepSandbox) causes(output string) []feature.SandboxCause {
	var out []feature.SandboxCause
	for _, c := range sandbox.Explain(sb.policy, output) {
		fc := feature.SandboxCause{Kind: c.Kind, Path: tildePath(c.Path, sb.home)}
		if c.Kind == sandbox.CauseSocket && sb.network == feature.NetworkLoopback && !sb.policy.Loopback {
			fc.Note = sb.support.LoopbackReason
		}
		out = append(out, fc)
	}
	return out
}

// grantedNetwork is the network the step actually has (feature.Network*):
// what it asked for, except no network where its own loopback cannot be
// made.
func (sb *stepSandbox) grantedNetwork() string {
	switch {
	case sb.policy.Network:
		return feature.NetworkOn
	case sb.policy.Loopback:
		return feature.NetworkLoopback
	}
	return feature.NetworkOff
}

func realPath(p string) string {
	if real, err := filepath.EvalSymlinks(p); err == nil {
		return real
	}
	return p
}

// scriptTempDirs are the system's temporary folders that exist: $TMPDIR (or
// its default), /tmp, and on Linux /dev/shm (shared memory, which test
// runners and browsers use like a temporary folder).
func scriptTempDirs() []string {
	dirs := []string{os.TempDir(), "/tmp"}
	if runtime.GOOS == "linux" {
		dirs = append(dirs, "/dev/shm")
	}
	out := dirs[:0]
	for _, d := range dirs {
		if isDir(d) {
			out = append(out, d)
		}
	}
	return out
}

// confine rewrites each command of the launch to start through the sandbox
// launcher, keeping its label, with TMPDIR, TMP and TEMP the step's own
// temporary folder (after the configuration's own, so they win), and
// returns the line the run panel shows first.
func (sb *stepSandbox) confine(l runconfig.Launch) (runconfig.Launch, string, error) {
	steps := make([]runconfig.Command, len(l.Steps))
	for i, c := range l.Steps {
		program, err := programPath(c.Program, l.Cwd)
		if err != nil {
			return runconfig.Launch{}, "", err
		}
		args, env, err := sandbox.Command(sb.launcher, sb.policy, sb.support, append([]string{program}, c.Args...))
		if err != nil {
			return runconfig.Launch{}, "", fmt.Errorf("the sandbox cannot run %s: %w", c.Label, err)
		}
		env = append(env, "TMPDIR="+sb.private, "TMP="+sb.private, "TEMP="+sb.private)
		env = append(env, sb.goCache(append(append([]string{}, l.Env...), c.Env...))...)
		steps[i] = runconfig.Command{Label: c.Label, Program: args[0], Args: args[1:], Env: append(append([]string{}, c.Env...), env...)}
	}
	out := l
	out.Steps = steps
	return out, sb.banner(), nil
}

// goCache points the go command at a build cache in the step's temporary
// folder when the step may not write the user's: go test fails without one.
// The cache starts empty each time, so nothing an agent or an earlier script
// wrote to a cache decides whether the step passes. A cache the run
// configuration names (GOCACHE in env), or one the user lets scripts write
// (workflows.sandboxWritable), stays.
func (sb *stepSandbox) goCache(env []string) []string {
	if slices.ContainsFunc(env, func(e string) bool { return strings.HasPrefix(e, "GOCACHE=") }) {
		return nil
	}
	for _, c := range sandbox.BuildCaches(runtime.GOOS, sb.home, os.Getenv) {
		if c.Var != "GOCACHE" {
			continue
		}
		dir := realPath(c.Path)
		if slices.ContainsFunc(sb.policy.Write, func(w string) bool { return dir == w || strings.HasPrefix(dir, w+"/") }) {
			return nil
		}
	}
	return []string{"GOCACHE=" + filepath.Join(sb.private, "go-build")}
}

// programPath is the absolute path of a command's program, found as the
// runner would find it (exec.Command: PATH for a bare name, the working
// folder for a relative path): the launcher execs it by path.
func programPath(program, cwd string) (string, error) {
	switch {
	case filepath.IsAbs(program):
		return program, nil
	case strings.ContainsRune(program, '/'):
		return filepath.Join(cwd, program), nil
	}
	found, err := exec.LookPath(program)
	if err != nil && !errors.Is(err, exec.ErrDot) {
		return "", fmt.Errorf("cannot start %s: %w", program, err)
	}
	if err != nil || !filepath.IsAbs(found) {
		return "", fmt.Errorf("cannot start %s: it is only found in the current folder", program)
	}
	return found, nil
}

// banner says that the step runs sandboxed, where it may write, what
// network, sockets and terminals it has, and what was asked for but not
// granted.
func (sb *stepSandbox) banner() string {
	p := sb.policy
	var where []string
	for _, w := range p.Write {
		switch {
		case w == p.ExtensionDir:
			where = append(where, "the worktree")
		case w == sb.private:
			where = append(where, "its temporary folder "+w)
		case strings.HasPrefix(w, "/dev/"):
		default:
			where = append(where, tildePath(w, sb.home))
		}
	}
	var has []string
	switch {
	case p.Network:
		has = append(has, "network allowed")
	case p.Loopback && runtime.GOOS == "darwin":
		has = append(has, "this computer's localhost only")
	case p.Loopback:
		has = append(has, "its own loopback only")
	default:
		has = append(has, "no network")
	}
	if p.LocalSockets && !p.Network {
		has = append(has, "Unix sockets allowed")
	}
	switch {
	case p.Terminals && sb.support.PrivateTerminals:
		has = append(has, "pseudo-terminals of its own")
	case p.Terminals:
		has = append(has, "pseudo-terminals allowed")
	}
	lines := []string{fmt.Sprintf("Sandboxed (%s, workflows.sandbox): writes only to %s; %s. Keys, credentials, shell history and Flint's folder cannot be read.",
		sb.support.Mechanism, strings.Join(where, ", "), strings.Join(has, ", "))}
	if runtime.GOOS == "linux" {
		for _, gap := range sb.support.Gaps {
			lines = append(lines, "sandbox: "+gap)
		}
	}
	for _, note := range p.Notes {
		lines = append(lines, "sandbox: "+note)
	}
	return strings.Join(lines, "\n")
}

func tildePath(p, home string) string {
	if home != "" && strings.HasPrefix(p, home+"/") {
		return "~" + strings.TrimPrefix(p, home)
	}
	return p
}
