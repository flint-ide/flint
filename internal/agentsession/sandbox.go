package agentsession

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// A confined chat: its agent process starts inside the operating system's
// sandbox (docs/design/agent-sandbox.md). Flint decides it from the chat's
// folder and the user's setting, never the UI or the agent: like
// WithFolders, the confiner travels in the context of Start and Resume, so
// the Driver interface is unchanged. A driver passes its agent's command
// line through Confine just before it starts the process; a driver that
// cannot do that refuses a context that carries a confiner
// (RefuseConfiner), so a chat asked to be confined never runs without it.

// Confiner rewrites how an agent process starts: argv (an absolute program
// path and its arguments) and the environment it would get become the
// command line and environment of the sandbox launcher that runs it.
type Confiner func(argv, env []string) ([]string, []string, error)

type confinerKey struct{}

// WithConfiner returns ctx carrying c (nil: ctx as is).
func WithConfiner(ctx context.Context, c Confiner) context.Context {
	if c == nil {
		return ctx
	}
	return context.WithValue(ctx, confinerKey{}, c)
}

// Confined reports whether a chat started with ctx must be confined.
func Confined(ctx context.Context) bool {
	c, _ := ctx.Value(confinerKey{}).(Confiner)
	return c != nil
}

// Confine returns how to start argv with env under ctx's confiner, or both
// unchanged when ctx carries none.
func Confine(ctx context.Context, argv, env []string) ([]string, []string, error) {
	c, _ := ctx.Value(confinerKey{}).(Confiner)
	if c == nil {
		return argv, env, nil
	}
	if len(argv) == 0 {
		return nil, nil, errors.New("sandbox: nothing to run")
	}
	args, extra, err := c(slices.Clone(argv), slices.Clone(env))
	if err != nil {
		return nil, nil, fmt.Errorf("sandbox: %w", err)
	}
	if len(args) == 0 {
		return nil, nil, errors.New("sandbox: the confiner returned nothing to run")
	}
	return args, extra, nil
}

// ErrNoSandbox is wrapped by RefuseConfiner.
var ErrNoSandbox = errors.New("cannot be started in the sandbox")

// RefuseConfiner is the check of a driver that cannot wrap its agent's
// process: an error when ctx asks for confinement.
func RefuseConfiner(ctx context.Context, agent string) error {
	if Confined(ctx) {
		return fmt.Errorf("%s %w", agent, ErrNoSandbox)
	}
	return nil
}

// StateDirs is implemented by a driver whose engine keeps its configuration
// and data in one folder (~/.claude, ~/.codex). A confined chat never writes
// the user's folder: unconfined chats and terminals run what is there
// (hooks, MCP servers, shell snapshots) and load its transcripts on resume.
// It gets a private folder of its own instead (PrivateHome), named to the
// engine by Home.Env.
type StateDirs interface {
	// SandboxHome describes the engine's folder; env looks up the
	// environment the agent gets.
	SandboxHome(home string, env func(string) string) EngineHome
}

// EngineHome is an engine's configuration folder, as a confined chat's
// private copy is made from it.
type EngineHome struct {
	// Name is the private folder's name ("claude").
	Name string
	// Env is the variable that tells the engine where its folder is
	// (CLAUDE_CONFIG_DIR).
	Env string
	// Root is the user's folder, absolute and clean.
	Root string
	// Data are names in Root that the engine writes as it runs
	// (transcripts, shell snapshots, history): the private folder gets its
	// own, empty, instead of a link.
	Data []string
	// Login are names of the login files the engine refreshes: linked, and
	// the user's file is written in place (PrivateHome returns it).
	Login []string
	// Seed are files copied into the private folder once, when missing:
	// name there → the user's file (Claude Code's ~/.claude.json, which it
	// rewrites as it runs).
	Seed map[string]string
}

// NetworkHosts is implemented by a driver that knows where its engine
// connects, for agentTasks.sandboxNetwork "allowlist"
// (docs/design/agent-network.md). A driver without it (a custom ACP agent)
// has no default hosts: the user adds its provider.
type NetworkHosts interface {
	// SandboxNetwork returns the hosts the engine needs (rules as in
	// agentTasks.sandboxAllowedHosts) and the variables to add to its
	// environment when its network is limited ("KEY=value").
	SandboxNetwork() (hosts []string, env []string)
}

// maxSeed bounds a seed file copied into a private folder.
const maxSeed = 32 << 20

// PrivateHome makes or refreshes a confined chat's private copy of h at dir
// (created 0700): every entry of h.Root but its data and seeds is a symbolic
// link to the user's entry (read-only for the agent: the sandbox grants
// none of their targets), seeds are copied once, and entries the chat made
// are left as they are. It returns the user's login files that exist, to
// grant (a refreshed login is written in place). A missing Root gives an
// empty folder. dir must be given without symbolic links.
func PrivateHome(h EngineHome, dir string) ([]string, error) {
	if !filepath.IsAbs(h.Root) || !filepath.IsAbs(dir) {
		return nil, errors.New("sandbox: the agent's folder is not an absolute path")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("sandbox: the agent's private folder: %w", err)
	}
	// dir is a real path (no links): the chat's earlier agent wrote its
	// parent and could have made a part of it a link elsewhere.
	if real, err := filepath.EvalSymlinks(dir); err != nil || real != filepath.Clean(dir) {
		return nil, fmt.Errorf("sandbox: the agent's private folder %s is not a folder of its own", dir)
	}
	exists := func(name string) bool {
		_, err := os.Lstat(filepath.Join(dir, name))
		return err == nil
	}
	for name, from := range h.Seed {
		if exists(name) || !validName(name) {
			continue
		}
		if err := copySeed(from, filepath.Join(dir, name)); err != nil {
			return nil, err
		}
	}
	entries, err := os.ReadDir(h.Root)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("sandbox: read %s: %w", h.Root, err)
	}
	var login []string
	for _, e := range entries {
		name := e.Name()
		if slices.Contains(h.Data, name) || h.Seed[name] != "" || exists(name) {
			if slices.Contains(h.Login, name) && isLink(filepath.Join(dir, name)) {
				login = append(login, filepath.Join(h.Root, name))
			}
			continue
		}
		if err := os.Symlink(filepath.Join(h.Root, name), filepath.Join(dir, name)); err != nil {
			return nil, fmt.Errorf("sandbox: link %s: %w", name, err)
		}
		if slices.Contains(h.Login, name) {
			login = append(login, filepath.Join(h.Root, name))
		}
	}
	return login, nil
}

func validName(name string) bool {
	return name != "" && name != "." && name != ".." && filepath.Base(name) == name
}

func isLink(p string) bool {
	info, err := os.Lstat(p)
	return err == nil && info.Mode()&os.ModeSymlink != 0
}

// copySeed copies the regular file from to to (0600); a missing from is no
// error (the engine starts without it).
func copySeed(from, to string) error {
	info, err := os.Stat(from)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxSeed {
		return fmt.Errorf("sandbox: cannot copy %s into the agent's private folder", from)
	}
	data, err := os.ReadFile(from)
	if err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	if err := os.WriteFile(to, data, 0o600); err != nil {
		return fmt.Errorf("sandbox: %w", err)
	}
	return nil
}

// SetEnv returns env with key set to value (an earlier value removed).
func SetEnv(env []string, key, value string) []string {
	out := slices.DeleteFunc(slices.Clone(env), func(kv string) bool { return strings.HasPrefix(kv, key+"=") })
	return append(out, key+"="+value)
}

// SandboxView is what the UI shows of a confined chat (SessionInfo.Sandbox).
// Flint sets it, never a driver.
type SandboxView struct {
	// Mechanism names what enforces it ("Landlock (ABI 6) and seccomp").
	Mechanism string `json:"mechanism"`
	// Writes are where the agent may write, as the user reads them.
	Writes []string `json:"writes"`
	// LocalSockets: Unix sockets can be opened (always on macOS).
	LocalSockets bool `json:"localSockets"`
	// Gaps are what this system cannot close; Notes what was asked for and
	// not granted.
	Gaps  []string `json:"gaps,omitempty"`
	Notes []string `json:"notes,omitempty"`
	// Network is "open" or "allowlist" (agentTasks.sandboxNetwork). With
	// the allowlist, Hosts is the effective list, the engine's first, and
	// Forwarded what stays reachable on this computer ("Flint's MCP server").
	Network   string   `json:"network"`
	Hosts     []string `json:"hosts,omitempty"`
	Forwarded []string `json:"forwarded,omitempty"`
	// GitReadOnly: the chat is in a workspace folder, whose .git the agent
	// may read but not write: it edits files and the user commits.
	GitReadOnly bool `json:"gitReadOnly,omitempty"`
	// Caches is where the agent's build tools keep their caches
	// ("separate" or "yours", agentTasks.sandboxCaches).
	Caches string `json:"caches,omitempty"`
	// UnsignedCommits: commits the agent makes are not signed (a task's
	// branch: signing needs keys the sandbox closes).
	UnsignedCommits bool `json:"unsignedCommits,omitempty"`
}
