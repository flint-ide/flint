// Package git drives the git CLI. Using the real binary (instead of a Go reimplementation)
// keeps behaviour identical to the terminal: worktrees, hooks, credential helpers, config.
package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"flint/internal/pathcmp"
	"flint/internal/proctree"
	"flint/internal/shellenv"
)

// ErrNotRepository is returned when the folder isn't inside a git work tree.
var ErrNotRepository = errors.New("not a git repository")

// Repo is one git work tree (the main checkout or a linked worktree).
type Repo struct {
	// Root is the top-level directory of the work tree.
	Root string
	// GitDir is this work tree's private git dir (HEAD, index); for linked worktrees it
	// lives under the main repository's .git/worktrees.
	GitDir string
	// CommonDir holds refs and objects shared by all worktrees.
	CommonDir string
	// Restricted runs every git command as in a folder in Restricted Mode
	// (Untrusted), whatever Untrusted says: the remote daemon's reads, which
	// run nothing of the repository's even in a trusted folder.
	Restricted bool
}

var (
	binOnce sync.Once
	binPath string
)

func gitBinary() string {
	binOnce.Do(func() {
		shellenv.Wait()
		if p, err := exec.LookPath("git"); err == nil {
			binPath = p
			return
		}
		for _, c := range []string{"/opt/homebrew/bin/git", "/usr/local/bin/git", "/usr/bin/git"} {
			if !filepath.IsAbs(c) {
				break // on Windows these are folders of the current drive, where anyone may put a program
			}
			if _, err := os.Stat(c); err == nil {
				binPath = c
				return
			}
		}
		binPath = "git"
	})
	return binPath
}

// Open discovers the repository containing dir.
func Open(ctx context.Context, dir string) (*Repo, error) {
	out, err := run(ctx, dir, nil, "rev-parse", "--show-toplevel", "--absolute-git-dir", "--git-common-dir")
	if err != nil {
		if strings.Contains(err.Error(), "not a git repository") {
			return nil, ErrNotRepository
		}
		return nil, err
	}
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if len(lines) < 3 {
		return nil, fmt.Errorf("unexpected rev-parse output: %q", out)
	}
	common := lines[2]
	if !filepath.IsAbs(common) {
		common = filepath.Join(dir, common)
	}
	// Git for Windows writes C:/src/app; everything else here is C:\src\app.
	return &Repo{Root: filepath.FromSlash(lines[0]), GitDir: filepath.FromSlash(lines[1]), CommonDir: filepath.Clean(common)}, nil
}

// git runs a git command in the work tree.
func (r *Repo) git(ctx context.Context, args ...string) ([]byte, error) {
	out, _, err := runIn(ctx, r.Root, nil, r.untrusted(), 0, args...)
	return out, err
}

// gitInput runs a git command feeding stdin.
func (r *Repo) gitInput(ctx context.Context, stdin []byte, args ...string) ([]byte, error) {
	out, _, err := runIn(ctx, r.Root, stdin, r.untrusted(), 0, args...)
	return out, err
}

// gitLimited runs a git command keeping at most limit bytes of its output;
// over reports that there was more.
func (r *Repo) gitLimited(ctx context.Context, limit int, args ...string) (out []byte, over bool, err error) {
	return runIn(ctx, r.Root, nil, r.untrusted(), limit, args...)
}

// untrusted reports whether r's git runs as in Restricted Mode.
func (r *Repo) untrusted() bool {
	return r.Restricted || untrustedDir(r.Root)
}

func untrustedDir(dir string) bool {
	return Untrusted != nil && Untrusted(dir)
}

// safeConfig is set on every git Flint runs: a repository's own .git/config
// (e.g. from a downloaded archive) must not get commands run just by opening the
// folder. core.fsmonitor names a program git starts on status/diff. A
// submodule's change is shown by its commits only (diff.submodule=short):
// "log" or "diff" would run git in the submodule, under its own config.
var safeConfig = []string{
	"-c", "core.fsmonitor=false",
	"-c", "diff.submodule=short",
	"-c", "status.submoduleSummary=false",
}

// untrustedConfig is added in a folder in Restricted Mode: hooks don't run,
// and no command recurses into a submodule, whose own config (in
// .git/modules/<name>/config, out of repoDriverOverrides' reach) can define
// filters its .gitattributes select.
var untrustedConfig = []string{
	"-c", "core.hooksPath=" + noHooks,
	"-c", "submodule.recurse=false",
	"-c", "diff.ignoreSubmodules=all",
}

// submoduleCommands are the commands that would look into a submodule's work
// tree (and so run git there, under the submodule's own config: its filters
// clean files while its index is refreshed) or show its log. In Restricted
// Mode every one gets --ignore-submodules=all; the flag, unlike the config,
// also wins over a submodule's "ignore" in .gitmodules, which the repository
// chooses. A trusted folder may run its own filters, so it is left as git
// shows it (submodules with local edits included).
var submoduleCommands = map[string]bool{
	"status": true, "diff": true, "diff-files": true, "diff-index": true,
	"log": true, "show": true,
}

// withSubmodulesIgnored puts --ignore-submodules=all right after the
// command name of args, in an untrusted folder, when it is one of
// submoduleCommands.
func withSubmodulesIgnored(args []string, untrusted bool) []string {
	if !untrusted || len(args) == 0 || !submoduleCommands[args[0]] {
		return args
	}
	return append([]string{args[0], "--ignore-submodules=all"}, args[1:]...)
}

// driverKeys are config entries naming programs git runs on its own for
// paths whose attributes select them: clean/smudge filters and textconv.
// (External diff drivers are off: Flint passes --no-ext-diff. Merge drivers
// only run when the user merges.)
const driverKeys = `^(filter|diff)\..+\.(clean|smudge|process|textconv)$`

// driverTTL: how long a repository's drivers are trusted to be unchanged.
const driverTTL = 2 * time.Second

type driverEntry struct {
	at        time.Time
	overrides []string
}

var (
	driverMu    sync.Mutex
	driverCache = map[string]driverEntry{}
)

// repoDriverOverrides switches off the drivers a repository defines in its own
// config (and files it includes): "-c filter.x.clean=" makes git skip them. A
// folder from an archive or an untrusted clone must not run programs when
// Flint only reads its status, blame or diff. Drivers from the user's global
// config (git-lfs…) are the user's own and stay.
func repoDriverOverrides(ctx context.Context, dir string) []string {
	driverMu.Lock()
	e, ok := driverCache[dir]
	driverMu.Unlock()
	if ok && time.Since(e.at) < driverTTL {
		return e.overrides
	}
	cmd := exec.CommandContext(ctx, gitBinary(), append(slices.Clone(safeConfig), "config", "--local", "--includes", "--name-only", "--get-regexp", driverKeys)...)
	proctree.NoWindow(cmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_OPTIONAL_LOCKS=0", "LC_ALL=C")
	out, _ := cmd.Output() // exit 1: none defined; outside a repository: nothing to switch off
	var overrides []string
	for _, key := range strings.Fields(string(out)) {
		value := "" // an empty filter is no filter
		if strings.HasSuffix(key, ".textconv") {
			value = "cat" // an empty textconv is an error; cat converts nothing
		}
		overrides = append(overrides, "-c", key+"="+value)
	}
	driverMu.Lock()
	if len(driverCache) > 256 {
		clear(driverCache)
	}
	driverCache[dir] = driverEntry{at: time.Now(), overrides: overrides}
	driverMu.Unlock()
	return overrides
}

// Untrusted reports a folder in Restricted Mode (set by the app; nil trusts
// everything). There, hooks don't run even on commit or push: a folder from
// an archive can ship .git/hooks or point core.hooksPath at its own scripts.
var Untrusted func(dir string) bool

// Guard, when set (by the app), may refuse to run git in dir with args:
// git there would follow links a confined agent could have rewritten to a
// repository of its own (sandbox.GitLinks). Checked before anything runs.
var Guard func(dir string, args []string) error

func run(ctx context.Context, dir string, stdin []byte, args ...string) ([]byte, error) {
	out, _, err := runIn(ctx, dir, stdin, untrustedDir(dir), 0, args...)
	return out, err
}

// maxStderr bounds the git message kept for an Error.
const maxStderr = 64 << 10

// runIn runs git in dir; untrusted runs it as in Restricted Mode. A limit
// above 0 keeps at most that many bytes of the output (the rest is read and
// dropped), and over reports that there was more.
func runIn(ctx context.Context, dir string, stdin []byte, untrusted bool, limit int, args ...string) ([]byte, bool, error) {
	if Guard != nil {
		if err := Guard(dir, args); err != nil {
			return nil, false, &Error{Args: args, Msg: err.Error(), Err: err}
		}
	}
	full := append(slices.Clone(safeConfig), repoDriverOverrides(ctx, dir)...)
	if untrusted {
		full = append(full, untrustedConfig...)
	}
	cmd := exec.CommandContext(ctx, gitBinary(), append(full, withSubmodulesIgnored(args, untrusted)...)...)
	proctree.NoWindow(cmd)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(),
		"GIT_OPTIONAL_LOCKS=0",  // never fight an agent's git for index.lock on read-only commands
		"GIT_TERMINAL_PROMPT=0", // no hidden password prompts: fail fast instead
		"GIT_EDITOR=true",       // never open an editor (e.g. merge commit messages)
		"LC_ALL=C",              // stable, parseable messages
	)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	var stdout bytes.Buffer
	var limited *capped
	if limit > 0 {
		limited = &capped{max: limit}
		cmd.Stdout = limited
	} else {
		cmd.Stdout = &stdout
	}
	stderr := &capped{max: maxStderr}
	cmd.Stderr = stderr
	err := cmd.Run()
	out, over := stdout.Bytes(), false
	if limited != nil {
		out, over = limited.buf.Bytes(), limited.over
	}
	if err != nil {
		msg := strings.TrimSpace(stderr.buf.String())
		if msg == "" {
			msg = err.Error()
		}
		return out, over, &Error{Args: args, Msg: msg, Err: err}
	}
	return out, over, nil
}

// Error carries git's own stderr, which is what the user needs to see.
type Error struct {
	Args []string
	Msg  string
	Err  error
}

func (e *Error) Error() string { return e.Msg }

func (e *Error) Unwrap() error { return e.Err }

// Rel converts an absolute path inside the work tree to a slash-separated relative path.
// Root comes from git with symlinks resolved (/private/var on macOS), so a path
// given in unresolved form is retried after resolving its directory.
func (r *Repo) Rel(path string) (string, error) {
	if rel, ok := relInside(r.Root, path); ok {
		return rel, nil
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(path)); err == nil {
		if rel, ok := relInside(r.Root, filepath.Join(dir, filepath.Base(path))); ok {
			return rel, nil
		}
	}
	return "", fmt.Errorf("%s is outside the repository %s", path, r.Root)
}

func relInside(root, path string) (string, bool) { return relInsideFor(runtime.GOOS, root, path) }

// relInsideFor is relInside for the system goos.
func relInsideFor(goos, root, path string) (string, bool) { return pathcmp.RelFor(goos, root, path) }

// splitNUL splits -z output, dropping the trailing empty element.
func splitNUL(b []byte) []string {
	s := strings.TrimSuffix(string(b), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}
