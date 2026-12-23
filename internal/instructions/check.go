// Package instructions checks whether the files that instruct coding agents
// (CLAUDE.md, AGENTS.md …) still fit the repository: the paths, links and
// script runner commands they name that are not there any more. It only looks
// things up; it runs nothing and asks no model. A finding is meant to be a
// fact, so whatever is not clearly a path or a command of this repository is
// left alone (docs/design/instruction-check.md).
package instructions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"unicode"

	"flint/internal/git"
	"flint/internal/workspace"
)

// Kind is what a finding is about.
type Kind string

const (
	Path    Kind = "path"
	Command Kind = "command"
	Link    Kind = "link"
)

// Finding is something a file names that the repository doesn't have.
type Finding struct {
	Line int `json:"line"` // 1-based
	// From and To are UTF-16 columns in the line, as in the editor.
	From    int    `json:"from"`
	To      int    `json:"to"`
	Kind    Kind   `json:"kind"`
	Text    string `json:"text"`
	Message string `json:"message"`
}

const (
	// MaxFileSize is the longest file that is read, MaxFindings the most
	// findings of one.
	MaxFileSize = 512 << 10
	MaxFindings = 200
	// maxRunnerFiles and maxRunnerSize bound the Makefiles, Taskfiles and
	// package.json files that are read.
	maxRunnerFiles = 200
	maxRunnerSize  = 1 << 20
)

var names = []string{"CLAUDE.md", "CLAUDE.local.md", "AGENTS.md", "AGENTS.override.md"}

// folders hold instruction files under any name, below themselves.
var folders = []string{".claude/rules/", ".flint/agents/"}

// Is reports whether the file at rel (a slash path) instructs agents: one of
// the files the agents read by themselves, in any folder, a rule of Claude
// Code or an agent defined for Flint. The window has the same list (features/instructions/files.ts).
func Is(rel string) bool {
	if slices.Contains(names, path.Base(rel)) {
		return true
	}
	return path.Ext(rel) == ".md" && slices.ContainsFunc(folders, func(dir string) bool { return strings.Contains("/"+rel, "/"+dir) })
}

// Repo is a repository, or a folder without one, that files are checked
// against. It reads each thing it needs once, when it first needs it.
type Repo struct {
	dir  string
	git  *git.Repo // nil without a repository
	root *os.Root

	listed  bool
	listErr error
	all     []string
	// index holds the files as "/a/b.go\n/c.go\n", to look for a path in all.
	index string
	runs  map[string]runner
}

// Open opens the repository dir is in, or dir itself. Close it after use.
func Open(ctx context.Context, dir string) (*Repo, error) {
	r := &Repo{dir: dir, runs: map[string]runner{}}
	if g, err := git.Open(ctx, dir); err == nil {
		r.git, r.dir = g, g.Root
	}
	root, err := os.OpenRoot(r.dir)
	if err != nil {
		return nil, err
	}
	r.root = root
	return r, nil
}

// Close lets go of the folder.
func (r *Repo) Close() { _ = r.root.Close() }

// Dir is the folder paths are relative to.
func (r *Repo) Dir() string { return r.dir }

// errTooLarge is a repository that can't be listed whole: something that
// seems to be missing may be in the rest.
var errTooLarge = fmt.Errorf("this folder has more than %d files", workspace.MaxListedFiles)

func (r *Repo) list(ctx context.Context) error {
	if r.listed {
		return r.listErr
	}
	files, err := workspace.ListFiles(ctx, r.dir)
	if err == nil {
		err = ctx.Err()
	}
	if err != nil {
		return err
	}
	r.listed = true
	if len(files) >= workspace.MaxListedFiles {
		r.listErr = errTooLarge
		return r.listErr
	}
	r.all = files
	r.index = "/" + strings.Join(files, "\n/") + "\n"
	return nil
}

// Files are the instruction files in the repository, sorted: those git
// doesn't ignore, and the ones at its top even then (CLAUDE.local.md is meant
// to be ignored).
func (r *Repo) Files(ctx context.Context) ([]string, error) {
	if err := r.list(ctx); err != nil {
		return nil, err
	}
	var out []string
	for _, f := range r.all {
		if Is(f) {
			out = append(out, f)
		}
	}
	if r.git != nil { // without ripgrep, the listing holds ignored files too
		ignored, err := r.git.Ignored(ctx, out)
		if err != nil {
			return nil, err
		}
		out = slices.DeleteFunc(out, func(f string) bool { return ignored[f] })
	}
	for _, n := range names {
		if info, err := r.root.Stat(n); err == nil && info.Mode().IsRegular() {
			out = append(out, n)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// Read returns the text of the file at rel.
func (r *Repo) Read(rel string) (string, error) {
	data, err := r.read(rel, MaxFileSize)
	return string(data), err
}

func (r *Repo) read(rel string, limit int64) ([]byte, error) {
	info, err := r.root.Stat(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > limit {
		return nil, fmt.Errorf("%s is not a file of at most %d KB", rel, limit>>10)
	}
	f, err := r.root.Open(filepath.FromSlash(rel))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, limit))
}

// Check returns what the file at rel (a slash path in the repository) with
// this text names that isn't there, in the order of the text.
func (r *Repo) Check(ctx context.Context, rel, text string) ([]Finding, error) {
	if len(text) > MaxFileSize {
		return nil, fmt.Errorf("%s is longer than %d KB", rel, MaxFileSize>>10)
	}
	var missing []mention
	seen := map[string]bool{} // what is there needs one look
	for _, m := range mentions(rel, text) {
		key := m.runner + "\x00" + m.name + "\x00" + strings.Join(m.dirs, "\x00")
		there, known := seen[key]
		if !known {
			var err error
			if there, err = r.has(ctx, m); err != nil {
				return nil, err
			}
			seen[key] = there
		}
		if !there {
			missing = append(missing, m)
		}
	}
	missing, err := r.dropIgnored(ctx, missing)
	if err != nil {
		return nil, err
	}
	out := []Finding{}
	for _, m := range missing[:min(len(missing), MaxFindings)] {
		out = append(out, Finding{Line: m.line, From: m.from, To: m.to, Kind: m.kind, Text: m.text, Message: m.message()})
	}
	return out, nil
}

func (m mention) message() string {
	switch {
	case m.runner == "make":
		return "No Makefile in this repository has the target " + m.name + "."
	case m.runner == "npm":
		return "No package.json in this repository has the script " + m.name + "."
	case m.runner == "task":
		return "No Taskfile in this repository has the task " + m.name + "."
	}
	return m.name + " is not in this repository."
}

// has reports whether what m names is there, or whether nothing certain can
// be said.
func (r *Repo) has(ctx context.Context, m mention) (bool, error) {
	if m.runner != "" {
		if err := r.list(ctx); err != nil {
			return false, err
		}
		return r.runner(m.runner).has(m.name), nil
	}
	first, _, _ := strings.Cut(m.name, "/")
	ours := m.kind == Link // a link is always about a file
	for _, dir := range m.dirs {
		p := path.Join(dir, m.name)
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return true, nil // outside the repository
		}
		if r.exists(p) || r.emptyAbove(p) {
			return true, nil
		}
		ours = ours || r.exists(path.Join(dir, first))
	}
	if !ours {
		return true, nil // "origin/main", "application/json", a path of another repository
	}
	if m.kind == Link {
		return false, nil
	}
	// "internal/redact.Leak" and "internal/redact/Leak" are a name in
	// internal/redact.
	stem, _, dotted := strings.Cut(path.Base(m.name), ".")
	if dotted && r.isDir(path.Join(path.Dir(m.name), stem)) || !dotted && unicode.IsUpper(rune(stem[0])) {
		return true, nil
	}
	if err := r.list(ctx); err != nil {
		return false, err
	}
	return r.indexed(m.name), nil
}

// indexed reports whether a file or folder somewhere in the repository ends
// with name (a path relative to a package), with or without its extension.
func (r *Repo) indexed(name string) bool {
	for rest := r.index; ; {
		i := strings.Index(rest, "/"+name)
		if i < 0 {
			return false
		}
		rest = rest[i+1+len(name):]
		if strings.IndexByte("\n/.", rest[0]) >= 0 {
			return true
		}
	}
}

// exists reports whether p is there. A link out of the repository, or a
// folder that can't be read, counts as there: nothing certain can be said.
func (r *Repo) exists(p string) bool {
	_, err := r.root.Stat(filepath.FromSlash(p))
	return err == nil || !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
}

func (r *Repo) isDir(p string) bool {
	info, err := r.root.Stat(filepath.FromSlash(p))
	return err == nil && info.IsDir()
}

// emptyAbove reports whether p would be in a folder that is there and empty:
// a submodule that isn't checked out.
func (r *Repo) emptyAbove(p string) bool {
	for p = path.Dir(p); p != "."; p = path.Dir(p) {
		if !r.isDir(p) {
			continue
		}
		f, err := r.root.Open(filepath.FromSlash(p))
		if err != nil {
			return true
		}
		_, err = f.Readdirnames(1)
		_ = f.Close()
		return err != nil
	}
	return false
}

// dropIgnored leaves out the paths git would ignore: a build makes them.
func (r *Repo) dropIgnored(ctx context.Context, missing []mention) ([]mention, error) {
	if r.git == nil {
		return missing, nil
	}
	var ask []string
	places := func(m mention) (out []string) {
		if m.runner != "" {
			return nil
		}
		for _, dir := range m.dirs {
			// "dist/" ignores a folder only: ask about a file in it as well.
			p := path.Join(dir, m.name)
			out = append(out, p, p+"/x")
		}
		return out
	}
	for _, m := range missing {
		ask = append(ask, places(m)...)
	}
	slices.Sort(ask)
	ignored, err := r.git.Ignored(ctx, slices.Compact(ask))
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(missing, func(m mention) bool {
		return slices.ContainsFunc(places(m), func(p string) bool { return ignored[p] })
	}), nil
}

// ---------- script runners ----------

// runner is what the Makefiles, package.json files or Taskfiles of the whole
// repository hold together: which one a command means depends on the folder it
// runs in, and the text doesn't always say.
type runner struct {
	files [][]byte
	// scripts are the names of all package.json scripts.
	scripts map[string]bool
	// open says that names may come from somewhere that isn't read.
	open bool
}

var runnerFiles = map[string]*regexp.Regexp{
	"make": regexp.MustCompile(`(?:^|/)(?:GNUmakefile|[Mm]akefile)$`),
	"npm":  regexp.MustCompile(`(?:^|/)package\.json$`),
	"task": regexp.MustCompile(`(?:^|/)[Tt]askfile(?:\.dist)?\.ya?ml$`),
}

// openRunner is a file whose names can't all be read from its text: another
// one is included, or a name is a pattern.
var openRunner = map[string]*regexp.Regexp{
	"make": regexp.MustCompile(`(?m)^[ ]*[-s]?include\b|^[^\t#\n=:]*[%$][^\n=:]*:|\$\(eval`),
	"task": regexp.MustCompile(`(?m)^\s*["']?flatten["']?:|^\s+["']?[\w:-]*\*[\w:*-]*["']?:`),
}

func (r *Repo) runner(kind string) runner {
	if known, ok := r.runs[kind]; ok {
		return known
	}
	run := runner{scripts: map[string]bool{}}
	for _, f := range r.all {
		if !runnerFiles[kind].MatchString(f) {
			continue
		}
		data, err := r.read(f, maxRunnerSize)
		if err != nil || len(run.files) == maxRunnerFiles {
			run.open = true
			break
		}
		run.files = append(run.files, data)
		if kind != "npm" {
			run.open = run.open || openRunner[kind].Match(data)
			continue
		}
		var pkg struct {
			Scripts map[string]any `json:"scripts"`
		}
		if json.Unmarshal(data, &pkg) != nil {
			run.open = true
		}
		for name := range pkg.Scripts {
			run.scripts[name] = true
		}
	}
	r.runs[kind] = run
	return run
}

// has reports whether one of the files has name, or whether nothing certain
// can be said: there is no such file, or one can't be read whole.
func (r runner) has(name string) bool {
	if r.open || len(r.files) == 0 || r.scripts[name] {
		return true
	}
	if len(r.scripts) > 0 {
		return false
	}
	n := regexp.QuoteMeta(name)
	defined := regexp.MustCompile(`(?m)^(?:[^\t#\n:=]*[ \t])?` + n + `(?:[ \t][^\n:=]*)?:(?:[^=]|$)` + // a: b, and "a c: b"
		`|^[ ]+(?:- )?["']?` + n + `["']?[ ]*(?::|$)` + // a task or an alias in a list
		`|\baliases:.*\b` + n + `\b`)
	return slices.ContainsFunc(r.files, defined.Match)
}
