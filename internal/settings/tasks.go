package settings

import (
	"cmp"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"flint/internal/agentsession"
	"flint/internal/egress"
	"runtime"
)

// AgentTasks configures agent tasks (an agent on its own branch in its own
// worktree, see internal/agenttask).
type AgentTasks struct {
	// WorktreeDir is where task worktrees go: an absolute path or one starting
	// with "~/", holding "<repo>/<branch>". Empty follows the branch widget:
	// "<repo>.worktrees/<branch>" next to the main checkout.
	WorktreeDir string `json:"worktreeDir"`
	// BranchPrefix starts every task branch, e.g. "agent/" gives
	// "agent/add-rate-limiting". May be empty.
	BranchPrefix string `json:"branchPrefix"`
	// MaxParallel is how many agent tasks may work at the same time; a task
	// started beyond it waits in the queue until one settles. 0 = no limit.
	MaxParallel int `json:"maxParallel"`
	// Sandbox is "on" to start the agent of every chat in an agent task's
	// worktree inside the operating system's sandbox
	// (docs/design/agent-sandbox.md); "off" runs it with the user's rights;
	// "auto" is on where this system can do it properly (Linux with
	// Landlock and seccomp). "" (or a missing value) is this installation's
	// default, recorded in state.json: "auto" for a new installation, "off"
	// for an existing one (docs/design/agent-sandbox-defaults.md). An
	// unknown value (a newer Flint's) reads as on, the safe reading of a
	// request for confinement; saving one is refused.
	Sandbox string `json:"sandbox"`
	// SandboxCaches is where a confined agent's build tools keep their
	// caches: "separate" (the default) folders only confined agents use, or
	// "yours", the user's own cache folders from a fixed list
	// (sandbox.BuildCaches). An unknown value reads as "separate", which
	// grants less; saving one is refused.
	SandboxCaches string `json:"sandboxCaches"`
	// SandboxWorkspaceChats is "on" to confine the agent of every chat in a
	// workspace folder (not in a task's worktree) too: its folder is
	// writable and its .git is not. "off" is the default. An unknown value
	// reads as on; saving one is refused.
	SandboxWorkspaceChats string `json:"sandboxWorkspaceChats"`
	// SandboxWritable are more folders a confined agent may write (a build
	// cache, a custom agent's data folder): absolute or ~/…, at most
	// MaxSandboxWritable.
	SandboxWritable []string `json:"sandboxWritable"`
	// SandboxLocalSockets lets a confined agent open Unix sockets (Linux;
	// macOS cannot close them while the network is open).
	SandboxLocalSockets bool `json:"sandboxLocalSockets"`
	// SandboxNetwork is what a confined agent may reach
	// (docs/design/agent-network.md): "open" (the default, also for a
	// missing value) or "allowlist", only its engine's provider hosts and
	// SandboxAllowedHosts, through a proxy Flint runs. An unknown value (a
	// newer Flint's) reads as allowlist, the closed reading; saving one is
	// refused. It has no effect while Sandbox is off. A chat refuses to
	// start with "allowlist" on macOS, without the seccomp socket filter, or
	// together with SandboxLocalSockets (sandbox.AgentAllowlist); saving
	// the combination is allowed, so Settings can switch one off after the
	// other, and says it would not start.
	SandboxNetwork string `json:"sandboxNetwork"`
	// SandboxAllowedHosts are the hosts a confined agent may reach besides
	// its engine's, with "allowlist": host, *.suffix, or either with :port,
	// at most egress.MaxRules.
	SandboxAllowedHosts []string `json:"sandboxAllowedHosts"`
	// SensitivePaths adds to the paths the review of a task's changes puts
	// first (internal/risk): globs relative to the worktree, as an agent's
	// scope. One with "!" in front takes a path out, built-in ones included.
	SensitivePaths []string `json:"sensitivePaths"`
	// PullRequestEvidence adds what Flint recorded about a task (criteria,
	// results, tests, files to look at) to the description of the pull
	// request Create PR makes.
	PullRequestEvidence bool `json:"pullRequestEvidence"`
	// PrepareMinutes is how long the run configuration that prepares a task's
	// worktree may take before Flint stops it (0: the default).
	PrepareMinutes int `json:"prepareMinutes"`
}

// PrepareLimit is PrepareMinutes with the default filled in.
func (a AgentTasks) PrepareLimit() int { return cmp.Or(a.PrepareMinutes, defaultPrepareMinutes) }

// MaxSensitivePaths bounds AgentTasks.SensitivePaths.
const MaxSensitivePaths = 50

// The values of AgentTasks.SandboxNetwork.
const (
	NetworkOpen      = "open"
	NetworkAllowlist = "allowlist"
)

// Allowlist reports whether a confined agent's network is limited to a list.
func (a AgentTasks) Allowlist() bool { return a.SandboxNetwork == NetworkAllowlist }

// The values of AgentTasks.Sandbox.
const (
	// SandboxDefault ("") is this installation's default.
	SandboxDefault = ""
	SandboxAuto    = "auto"
	SandboxOff     = "off"
	SandboxOn      = "on"
)

// The values of AgentTasks.SandboxCaches.
const (
	CachesSeparate = "separate"
	CachesYours    = "yours"
)

// WorkspaceConfined reports whether chats in workspace folders are confined.
// The task setting has no such method on purpose: whether tasks are confined
// depends on the installation and the system, and the App decides it
// (sandboxMode), so no caller can read the raw value by mistake.
func (a AgentTasks) WorkspaceConfined() bool { return a.SandboxWorkspaceChats == SandboxOn }

// YourCaches reports whether a confined agent gets the user's own caches.
func (a AgentTasks) YourCaches() bool { return a.SandboxCaches == CachesYours }

const (
	maxWorktreeDirLen   = 1024
	maxBranchPrefixLen  = 40
	defaultBranchPrefix = "agent/"
	defaultMaxParallel  = 3
	// maxMaxParallel bounds the setting: every working task is an agent
	// process (and usually a language toolchain) on this machine.
	maxMaxParallel = 32
	// maxPrepareMinutes: the task's agent does not start before the command
	// ended.
	defaultPrepareMinutes, maxPrepareMinutes = 10, 120
)

func defaultAgentTasks() AgentTasks {
	return AgentTasks{BranchPrefix: defaultBranchPrefix, MaxParallel: defaultMaxParallel, Sandbox: SandboxDefault, SandboxCaches: CachesSeparate, SandboxWorkspaceChats: SandboxOff, SandboxWritable: []string{}, SandboxNetwork: NetworkOpen, SandboxAllowedHosts: []string{}, SensitivePaths: []string{}, PullRequestEvidence: true, PrepareMinutes: defaultPrepareMinutes}
}

// prefixChars are the characters a prefix may use; git allows more, but these
// keep branch names easy to type and safe in a shell.
var prefixChars = regexp.MustCompile(`^[A-Za-z0-9._/-]*$`)

// CheckAgentTasks reports the first invalid value.
func CheckAgentTasks(a AgentTasks) error {
	if err := checkWorktreeDir(a.WorktreeDir); err != nil {
		return err
	}
	if err := checkBranchPrefix(a.BranchPrefix); err != nil {
		return err
	}
	if err := checkMaxParallel(a.MaxParallel); err != nil {
		return err
	}
	if err := checkPrepareMinutes(a.PrepareMinutes); err != nil {
		return err
	}
	switch a.Sandbox {
	case SandboxDefault, SandboxAuto, SandboxOff, SandboxOn:
	default:
		return fmt.Errorf("agentTasks.sandbox must be %q, %q or %q", SandboxAuto, SandboxOn, SandboxOff)
	}
	switch a.SandboxCaches {
	case "", CachesSeparate, CachesYours:
	default:
		return fmt.Errorf("agentTasks.sandboxCaches must be %q or %q", CachesSeparate, CachesYours)
	}
	switch a.SandboxWorkspaceChats {
	case "", SandboxOff, SandboxOn:
	default:
		return fmt.Errorf("agentTasks.sandboxWorkspaceChats must be %q or %q", SandboxOff, SandboxOn)
	}
	switch a.SandboxNetwork {
	case "", NetworkOpen, NetworkAllowlist:
	default:
		return fmt.Errorf("agentTasks.sandboxNetwork must be %q or %q", NetworkOpen, NetworkAllowlist)
	}
	if err := checkAllowedHosts(a.SandboxAllowedHosts); err != nil {
		return err
	}
	if len(a.SensitivePaths) > MaxSensitivePaths {
		return fmt.Errorf("agentTasks.sensitivePaths has more than %d entries", MaxSensitivePaths)
	}
	for _, g := range a.SensitivePaths {
		if err := checkSensitivePath(g); err != nil {
			return fmt.Errorf("agentTasks.sensitivePaths: %w", err)
		}
	}
	return CheckSandboxWritable("agentTasks.sandboxWritable", a.SandboxWritable, userHome())
}

// checkAllowedHosts reports the first bad entry of sandboxAllowedHosts.
func checkAllowedHosts(hosts []string) error {
	if len(hosts) > egress.MaxRules {
		return fmt.Errorf("agentTasks.sandboxAllowedHosts has more than %d entries", egress.MaxRules)
	}
	for _, h := range hosts {
		if _, err := egress.ParseRule(h); err != nil {
			return fmt.Errorf("agentTasks.sandboxAllowedHosts: %q %w", h, err)
		}
	}
	return nil
}

// NormalizeAllowedHosts keeps the valid entries, saved as rules print them
// (lowercase, no trailing dot, without :443), without repeats and within
// the limit.
func NormalizeAllowedHosts(hosts []string) []string {
	out := []string{}
	for _, h := range hosts {
		r, err := egress.ParseRule(h)
		if err != nil || len(out) >= egress.MaxRules || slices.Contains(out, r.String()) {
			continue
		}
		out = append(out, r.String())
	}
	return out
}

func checkSensitivePath(g string) error {
	return agentsession.CheckScopeGlob(strings.TrimPrefix(g, "!"))
}

// normalizeSensitivePaths keeps the valid globs, without repeats and within
// the limit.
func normalizeSensitivePaths(globs []string) []string {
	out := []string{}
	for _, g := range globs {
		if checkSensitivePath(g) == nil && len(out) < MaxSensitivePaths && !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out
}

func checkMaxParallel(n int) error {
	if n < 0 || n > maxMaxParallel {
		return fmt.Errorf("agentTasks.maxParallel must be between 0 (no limit) and %d", maxMaxParallel)
	}
	return nil
}

func checkPrepareMinutes(n int) error {
	if n < 0 || n > maxPrepareMinutes {
		return fmt.Errorf("agentTasks.prepareMinutes must be between 1 and %d (0: the default)", maxPrepareMinutes)
	}
	return nil
}

func checkWorktreeDir(dir string) error {
	switch {
	case dir == "":
		return nil
	case len(dir) > maxWorktreeDirLen:
		return fmt.Errorf("worktree folder longer than %d characters", maxWorktreeDirLen)
	case strings.ContainsFunc(dir, unicode.IsControl):
		return errors.New("worktree folder contains control characters")
	case !filepath.IsAbs(dir) && dir != "~" && !strings.HasPrefix(dir, "~/") && !(runtime.GOOS == "windows" && strings.HasPrefix(dir, `~\`)):
		return fmt.Errorf("worktree folder %q must be an absolute path or start with ~/", dir)
	}
	return nil
}

// checkBranchPrefix applies git's ref-name rules that a prefix alone can
// break (the slug after it is always valid).
func checkBranchPrefix(p string) error {
	switch {
	case len(p) > maxBranchPrefixLen:
		return fmt.Errorf("branch prefix longer than %d characters", maxBranchPrefixLen)
	case !prefixChars.MatchString(p):
		return fmt.Errorf("branch prefix %q may only use letters, digits, '.', '_', '-' and '/'", p)
	case strings.HasPrefix(p, "-") || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "."):
		return fmt.Errorf("branch prefix %q may not start with '-', '/' or '.'", p)
	case strings.Contains(p, "..") || strings.Contains(p, "//") || strings.Contains(p, "/."):
		return fmt.Errorf("branch prefix %q may not contain '..', '//' or '/.'", p)
	case strings.Contains(p, ".lock/") || strings.HasSuffix(p, "."):
		return fmt.Errorf("branch prefix %q has a part git does not allow", p)
	}
	return nil
}

// normalizeAgentTasks keeps the valid values and defaults the rest.
func normalizeAgentTasks(a AgentTasks) AgentTasks {
	def := defaultAgentTasks()
	if checkWorktreeDir(a.WorktreeDir) != nil {
		a.WorktreeDir = def.WorktreeDir
	}
	if checkBranchPrefix(a.BranchPrefix) != nil {
		a.BranchPrefix = def.BranchPrefix
	}
	if checkMaxParallel(a.MaxParallel) != nil {
		a.MaxParallel = def.MaxParallel
	}
	if checkPrepareMinutes(a.PrepareMinutes) != nil {
		a.PrepareMinutes = def.PrepareMinutes
	}
	a.PrepareMinutes = a.PrepareLimit()
	switch a.Sandbox {
	case SandboxDefault, SandboxAuto, SandboxOff, SandboxOn:
	default:
		a.Sandbox = SandboxOn // a newer Flint's value asked for confinement
	}
	switch a.SandboxCaches {
	case "", CachesSeparate:
		a.SandboxCaches = CachesSeparate
	case CachesYours:
	default:
		a.SandboxCaches = CachesSeparate // a newer Flint's value: the one that grants less
	}
	switch a.SandboxWorkspaceChats {
	case "", SandboxOff:
		a.SandboxWorkspaceChats = SandboxOff
	default:
		a.SandboxWorkspaceChats = SandboxOn // a newer Flint's value asked for confinement
	}
	switch a.SandboxNetwork {
	case "", NetworkOpen:
		a.SandboxNetwork = NetworkOpen
	default:
		a.SandboxNetwork = NetworkAllowlist // a newer Flint's value: the closed reading
	}
	a.SandboxAllowedHosts = NormalizeAllowedHosts(a.SandboxAllowedHosts)
	a.SandboxWritable = NormalizeSandboxWritable(a.SandboxWritable)
	a.SensitivePaths = normalizeSensitivePaths(a.SensitivePaths)
	return a
}
