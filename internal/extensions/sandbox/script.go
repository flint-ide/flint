package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path"
	"slices"
)

// The second kind of policy: a workflow's script step (a run configuration
// run on code an agent wrote, docs/design/workflows.md, "Sandbox"). An
// extension gets only what it declares; a script runs the user's own
// toolchain (compilers, package managers and their global caches), so it
// may read what the user can read except the places ProtectedPaths lists,
// write only its worktree, its own and the shared temporary folders and the
// folders the user added, and use a loopback, or the network, only when the
// user allows it.

// scriptReadDepth bounds how deep BuildScript looks for a protected place on
// Linux (the deepest one, ~/.local/share/fish/fish_history, is a few levels
// under the home folder, itself a few levels under /).
const scriptReadDepth = 16

// ScriptRequest is what Flint knows when it is about to run a script step
// confined.
type ScriptRequest struct {
	// GOOS is "linux" or "darwin".
	GOOS string
	// Home is the user's home folder; ConfigDir Flint's own; RunDir the
	// background session host's run directory ("" when there is none).
	Home      string
	ConfigDir string
	RunDir    string
	// Worktree is the agent task's worktree: read, written and run. It must
	// exist and may not be or hold a protected place.
	Worktree string
	// TempDirs are the system's temporary folders and Writable the folders
	// the user added (workflows.sandboxWritable): written when they exist
	// and are not, hold or sit inside a protected place.
	TempDirs []string
	Writable []string
	// PrivateTemp is the step's own temporary folder (made by Flint for
	// this step, 0700, under /tmp): written. Like the worktree it must
	// exist and may not be or hold a protected place; "" when there is
	// none.
	PrivateTemp string
	// Network: Internet and local sockets may be opened (sandboxNetwork
	// "on"). Loopback, without Network: only a loopback (sandboxNetwork
	// "loopback", where this system can enforce it: Support.Loopback).
	// LocalSockets: Unix sockets may be opened (implied by Network).
	// Terminals: pseudo-terminals may be opened.
	Network      bool
	Loopback     bool
	LocalSockets bool
	Terminals    bool
	// Resolve resolves symbolic links (filepath.EvalSymlinks); an error
	// means the path doesn't exist. ReadDir lists the names in a folder,
	// sorted; it is used on Linux only, where Landlock can only allow, to
	// grant everything around the protected places.
	Resolve func(path string) (string, error)
	ReadDir func(dir string) ([]string, error)
}

// scriptDevices may be written by a script besides its folders: the
// terminal it runs in, for programs that open it to ask or to draw.
var scriptDevices = []string{"/dev/tty"}

// BuildScript turns a script step's request into a policy. Everything may be
// run (a build runs what it builds); nothing may be written outside the
// worktree, its own temporary folder, the shared temporary folders, the
// user's folders and the terminals; the
// protected places (keys, credentials, history, Flint's own folder, the
// background host's run directory) cannot be read. On macOS the profile
// allows reading everything else and closes the protected places; on Linux
// the policy lists everything readable around them. A request whose
// worktree or private temporary folder cannot be granted is an error; a
// shared temporary or user folder that cannot be is left out with a note.
func BuildScript(r ScriptRequest) (Policy, error) {
	denied := r.protected()
	p := Policy{
		GOOS: r.GOOS, ExecAny: true, Network: r.Network, LocalSockets: r.Network || r.LocalSockets,
		Loopback: r.Loopback && !r.Network, Terminals: r.Terminals,
		Protected: denied,
	}
	check := func(real string) string { return refuseWrite(real, r.Home, denied, "a script") }
	if r.Worktree == "" || !path.IsAbs(r.Worktree) {
		return Policy{}, errors.New("sandbox: the worktree is not an absolute path")
	}
	worktree, err := r.Resolve(path.Clean(r.Worktree))
	if err != nil {
		return Policy{}, fmt.Errorf("sandbox: the worktree %s doesn't exist", r.Worktree)
	}
	if why := check(worktree); why != "" {
		return Policy{}, fmt.Errorf("sandbox: the worktree %s cannot be granted: %s", r.Worktree, why)
	}
	p.ExtensionDir = worktree
	p.Write = []string{worktree}
	if r.PrivateTemp != "" {
		private, err := grantPrivateTemp(r.PrivateTemp, r.Resolve, check)
		if err != nil {
			return Policy{}, err
		}
		if !containsPath(p.Write, private) {
			p.Write = append(p.Write, private)
		}
	}
	p.DenyWrite = worktreeDenyWrite(worktree)
	grant := func(what, dir string) {
		if !path.IsAbs(dir) {
			p.Notes = append(p.Notes, fmt.Sprintf("%s %s is not granted: it is not an absolute path", what, dir))
			return
		}
		real, err := r.Resolve(path.Clean(dir))
		switch {
		case err != nil:
			p.Notes = append(p.Notes, fmt.Sprintf("%s %s is not granted: it doesn't exist", what, dir))
		case check(real) != "":
			p.Notes = append(p.Notes, fmt.Sprintf("%s %s is not granted: %s", what, dir, check(real)))
		case !containsPath(p.Write, real):
			p.Write = append(p.Write, real)
		}
	}
	for _, dir := range r.TempDirs {
		grant("the temporary folder", dir)
	}
	for _, dir := range r.Writable {
		grant("the folder", dir)
	}
	p.Write = append(p.Write, scriptDevices...)
	if r.GOOS == "linux" {
		p.Read = readableAround("/", denied, r.Resolve, r.ReadDir, scriptReadDepth)
		p.Read = slices.DeleteFunc(p.Read, func(s string) bool { return containsPath(p.Write, s) })
	}
	return p, nil
}

// grantPrivateTemp resolves a step's own temporary folder and checks it
// like the worktree: it must exist, and may not be, hold or sit inside a
// protected place. That happens only when Flint's folder is the system's
// temporary folder or holds it.
func grantPrivateTemp(dir string, resolve func(string) (string, error), check func(string) string) (string, error) {
	if !path.IsAbs(dir) {
		return "", fmt.Errorf("sandbox: the step's temporary folder %s is not an absolute path", dir)
	}
	real, err := resolve(path.Clean(dir))
	if err != nil {
		return "", fmt.Errorf("sandbox: the step's temporary folder %s doesn't exist", dir)
	}
	if why := check(real); why != "" {
		return "", fmt.Errorf("sandbox: the step's temporary folder %s cannot be granted: %s (move Flint's folder out of the temporary folder with FLINT_CONFIG_DIR)", dir, why)
	}
	return real, nil
}

// protected are the places a script may not read: ProtectedPaths (with the
// system's keychains on macOS) and the background host's run directory,
// each as given and where its links lead.
func (r ScriptRequest) protected() []string {
	return protectedList(r.GOOS, r.Home, r.ConfigDir, r.RunDir, r.Resolve)
}

// protectedList is ScriptRequest.protected for any confined process that
// may read the rest of what the user can (a script step, an agent).
func protectedList(goos, home, configDir, runDir string, resolve func(string) (string, error)) []string {
	list := ProtectedPaths(goos, home, configDir)
	if goos == "darwin" {
		list = append(list, "/Library/Keychains")
	}
	if runDir != "" {
		list = append(list, path.Clean(runDir))
	}
	out := make([]string, 0, len(list))
	for _, p := range list {
		if !slices.Contains(out, p) {
			out = append(out, p)
		}
		if real, err := resolve(p); err == nil && !slices.Contains(out, real) {
			out = append(out, real)
		}
	}
	return out
}

// refuseWrite says why who ("a script", "an agent") may not write real; ""
// when it may. Every protected place is denied, so a folder that is one,
// sits inside one or holds one is refused (Landlock has no "except", and
// the macOS profile would open what it holds again).
func refuseWrite(real, home string, denied []string, who string) string {
	if real == "/" || real == home {
		return "it is too wide; name the folders " + who + " needs"
	}
	for _, d := range denied {
		switch {
		case within(d, real):
			return fmt.Sprintf("it is inside %s, which %s may not read", tilde(d, home), who)
		case within(real, d):
			return fmt.Sprintf("it contains %s; name the folders %s needs", tilde(d, home), who)
		}
	}
	return ""
}

// readableAround lists what may be read so that everything under dir is
// readable except the denied places: each entry of dir that holds none of
// them, and the entries of those that do, to depth. A link is judged by
// where it leads and never followed into a folder that holds a denied place.
// The system folders LinuxRules always grants are left out.
func readableAround(dir string, denied []string, resolve func(string) (string, error), readDir func(string) ([]string, error), depth int) []string {
	var out []string
	var walk func(dir string, depth int)
	walk = func(dir string, depth int) {
		names, err := readDir(dir)
		if err != nil {
			return
		}
		for _, name := range names {
			entry := path.Join(dir, name)
			real, err := resolve(entry)
			switch {
			case err != nil:
			case slices.ContainsFunc(denied, func(d string) bool { return within(d, real) }):
				// a protected place, or inside one
			case slices.ContainsFunc(denied, func(d string) bool { return within(real, d) }):
				if real == entry && depth > 0 {
					walk(entry, depth-1)
				}
			case linuxSystem(real), containsPath(out, real):
			default:
				out = append(out, real)
			}
		}
	}
	walk(dir, depth)
	return out
}

// DirNames lists the names in dir, sorted: ScriptRequest.ReadDir on a real
// file system.
func DirNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name()
	}
	return names, err
}
