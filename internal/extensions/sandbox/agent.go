package sandbox

import (
	"errors"
	"fmt"
	"path"
	"slices"
)

// The third kind of policy: an agent's process (docs/design/agent-sandbox.md).
// Like a script step it runs the user's toolchain, so it may read what the
// user can except the protected places and run anything it can read; it may
// write its worktrees, the parts of git it needs to commit there, the
// temporary folders, its engine's data folders and the folders the user
// added. It has the network (it must reach its model provider) unless the
// user limited it to an allowlist, and then it reaches only a proxy of
// Flint's (docs/design/agent-network.md).

// AgentWorktree is one folder a confined agent works in, with the parts of
// git it may write to commit there.
type AgentWorktree struct {
	// Path is the worktree: read, written and run. It must exist and may
	// not be or hold a protected place.
	Path string
	// GitWrite are the worktree's own git folder, the common folder's
	// objects and the folders of its branch under refs/heads and
	// logs/refs/heads. Each must exist and be grantable: a commit that
	// fails halfway is worse than a chat that does not start.
	GitWrite []string
}

// AgentRequest is what Flint knows when it is about to start an agent
// confined.
type AgentRequest struct {
	// GOOS is "linux" or "darwin".
	GOOS string
	// Home is the user's home folder; ConfigDir Flint's own; RunDir the
	// background session host's run directory ("" when there is none).
	Home      string
	ConfigDir string
	RunDir    string
	// Worktrees are the chat's working folder first, then a joint group's
	// other worktrees. At least one.
	Worktrees []AgentWorktree
	// TempDirs are the system's temporary folders, State the engine's data
	// folders and files (agentsession.StateDirs) and Writable the folders
	// the user added (agentTasks.sandboxWritable): written when they exist
	// and are not, hold or sit inside a protected place.
	TempDirs []string
	State    []string
	Writable []string
	// EngineRoots are the agents' configuration folders ($CLAUDE_CONFIG_DIR,
	// $CODEX_HOME): with ConfigPlaces, no Writable folder may be, hold or
	// sit inside one.
	EngineRoots []string
	// LocalSockets: Unix sockets may be opened (agentTasks.sandboxLocalSockets).
	// macOS cannot close them while the network is open.
	LocalSockets bool
	// Allowlist: the network goes only through Flint's egress proxy
	// (agentTasks.sandboxNetwork "allowlist"). Forward are the computer's
	// loopback ports it may reach: the proxy's and Flint's MCP server's.
	Allowlist bool
	Forward   []int
	// Resolve and ReadDir as in ScriptRequest.
	Resolve func(path string) (string, error)
	ReadDir func(dir string) ([]string, error)
}

// AgentWhat says what each written path of an agent policy is, for the
// user: "worktree", "git", "temp", "state", "user" or "device".
type AgentWhat map[string]string

// BuildAgent turns an agent's request into a policy and says what each
// written path is. Unlike BuildScript it denies no writes inside the
// worktree: the agent is the worktree's author (the approval policy asks
// before it edits .claude or .git, as in any chat). A worktree or git path
// that cannot be granted is an error; a temporary, state or user folder
// that cannot be is left out with a note.
func BuildAgent(r AgentRequest) (Policy, AgentWhat, error) {
	if len(r.Worktrees) == 0 {
		return Policy{}, nil, errors.New("sandbox: no worktree")
	}
	denied := protectedList(r.GOOS, r.Home, r.ConfigDir, r.RunDir, r.Resolve)
	p := Policy{
		GOOS: r.GOOS, ExecAny: true, Network: true, LocalSockets: r.LocalSockets,
		Protected: denied,
	}
	if r.Allowlist {
		if len(r.Forward) == 0 {
			return Policy{}, nil, errors.New("sandbox: an allowlist needs the proxy's port")
		}
		for i, port := range r.Forward {
			if port < 1 || port > 65535 || slices.Contains(r.Forward[:i], port) {
				return Policy{}, nil, fmt.Errorf("sandbox: bad or repeated forwarded port %d", port)
			}
		}
		p.Network, p.Loopback, p.Forward = false, true, slices.Clone(r.Forward)
	} else if len(r.Forward) > 0 {
		return Policy{}, nil, errors.New("sandbox: forwarded ports without an allowlist")
	}
	what := AgentWhat{}
	check := func(real string) string { return refuseWrite(real, r.Home, denied, "an agent") }
	add := func(real, kind string) {
		if !containsPath(p.Write, real) {
			p.Write = append(p.Write, real)
			what[real] = kind
		}
	}
	must := func(shown, dir, kind string) (string, error) {
		if dir == "" || !path.IsAbs(dir) {
			return "", fmt.Errorf("sandbox: %s %s is not an absolute path", shown, dir)
		}
		real, err := r.Resolve(path.Clean(dir))
		if err != nil {
			return "", fmt.Errorf("sandbox: %s %s doesn't exist", shown, dir)
		}
		if why := check(real); why != "" {
			return "", fmt.Errorf("sandbox: %s %s cannot be granted: %s", shown, dir, why)
		}
		add(real, kind)
		return real, nil
	}
	for i, w := range r.Worktrees {
		real, err := must("the worktree", w.Path, "worktree")
		if err != nil {
			return Policy{}, nil, err
		}
		if i == 0 {
			p.ExtensionDir = real
		}
		for _, g := range w.GitWrite {
			if _, err := must("git's folder", g, "git"); err != nil {
				return Policy{}, nil, err
			}
		}
	}
	config := append(ConfigPlaces(r.GOOS, r.Home), r.EngineRoots...)
	grant := func(shown, dir, kind string) {
		if !path.IsAbs(dir) {
			p.Notes = append(p.Notes, fmt.Sprintf("%s %s is not granted: it is not an absolute path", shown, dir))
			return
		}
		real, err := r.Resolve(path.Clean(dir))
		var why string
		switch {
		case err != nil:
			why = "it doesn't exist"
		case check(real) != "":
			why = check(real)
		case kind == "user":
			why = configPlace(dir, config, r.Resolve, r.Home)
		}
		if why != "" {
			p.Notes = append(p.Notes, fmt.Sprintf("%s %s is not granted: %s", shown, tilde(dir, r.Home), why))
			return
		}
		add(real, kind)
	}
	for _, dir := range r.TempDirs {
		grant("the temporary folder", dir, "temp")
	}
	for _, dir := range r.State {
		grant("the agent's data", dir, "state")
	}
	for _, dir := range r.Writable {
		grant("the folder", dir, "user")
	}
	for _, dev := range scriptDevices {
		add(dev, "device")
	}
	if r.GOOS == "linux" {
		p.Read = readableAround("/", denied, r.Resolve, r.ReadDir, scriptReadDepth)
		p.Read = slices.DeleteFunc(p.Read, func(s string) bool { return containsPath(p.Write, s) })
	}
	return p, what, nil
}

// ConfigPlaces are where the user's agents and tools keep configuration
// that runs commands outside the sandbox (hooks, MCP servers, shell
// snapshots, login items, programs on PATH): a confined agent's
// configuration stays read-only, so a folder the user adds may not be, hold
// or sit inside one.
func ConfigPlaces(goos, home string) []string {
	rel := []string{".claude", ".claude.json", ".codex", ".config", ".local/bin", ".local/share/applications", ".gitconfig", ".bashrc", ".zshrc", ".profile"}
	if goos == "darwin" {
		rel = append(rel, "Library/LaunchAgents", "Library/Application Support/Claude")
	}
	out := make([]string, len(rel))
	for i, r := range rel {
		out[i] = path.Join(home, r)
	}
	return out
}

// configPlace says why dir may not be granted for being, holding or sitting
// inside one of places ("" when it may), comparing both as given and with
// links resolved.
func configPlace(dir string, places []string, resolve func(string) (string, error), home string) string {
	if !path.IsAbs(dir) {
		return ""
	}
	cands := []string{path.Clean(dir)}
	if real, err := resolve(path.Clean(dir)); err == nil {
		cands = append(cands, real)
	}
	for _, place := range places {
		if place == "" || !path.IsAbs(place) {
			continue
		}
		ps := []string{path.Clean(place)}
		if real, err := resolve(path.Clean(place)); err == nil {
			ps = append(ps, real)
		}
		for _, c := range cands {
			for _, p := range ps {
				if within(p, c) || within(c, p) {
					return fmt.Sprintf("it is, holds or is inside %s, configuration that runs outside the sandbox", tilde(path.Clean(place), home))
				}
			}
		}
	}
	return ""
}
