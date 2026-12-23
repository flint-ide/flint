package git

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"flint/internal/osfile"
)

// The operations behind agent tasks (a branch in its own worktree): how far the
// branch got, whether it merges cleanly, and merging it.

// HeadRef is the full ref of a local branch. Task code always names branches
// this way: a short name can resolve to a tag of the same name, and revision
// syntax (main@{1}, main^) is not a branch.
func HeadRef(branch string) string { return "refs/heads/" + branch }

// BranchExists reports whether name is a valid branch name and that local
// branch exists (no revision syntax, no tags).
func (r *Repo) BranchExists(ctx context.Context, name string) bool {
	if name == "" || strings.HasPrefix(name, "-") || r.validBranchName(ctx, name) != nil {
		return false
	}
	_, err := r.git(ctx, "show-ref", "--verify", "--quiet", HeadRef(name))
	return err == nil
}

// CommitExists reports whether rev names a commit (a branch, tag or hash).
func (r *Repo) CommitExists(ctx context.Context, rev string) bool {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return false
	}
	_, err := r.git(ctx, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	return err == nil
}

// Resolve returns the full hash of the commit rev names.
func (r *Repo) Resolve(ctx context.Context, rev string) (string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return "", errors.New("invalid revision " + rev)
	}
	out, err := r.git(ctx, "rev-parse", "--verify", "--quiet", rev+"^{commit}")
	return strings.TrimSpace(string(out)), err
}

// Ahead counts the commits of local branch that local branch base doesn't have.
func (r *Repo) Ahead(ctx context.Context, base, branch string) (int, error) {
	if base == "" || branch == "" || strings.HasPrefix(base, "-") || strings.HasPrefix(branch, "-") {
		return 0, errors.New("invalid branch name")
	}
	out, err := r.git(ctx, "rev-list", "--count", HeadRef(base)+".."+HeadRef(branch), "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// CountBetween counts the commits reachable from commit b and not from a (full
// hashes).
func (r *Repo) CountBetween(ctx context.Context, a, b string) (int, error) {
	if !objectName.MatchString(a) || !objectName.MatchString(b) {
		return 0, fmt.Errorf("invalid commits %q and %q", a, b)
	}
	out, err := r.git(ctx, "rev-list", "--count", a+".."+b, "--")
	if err != nil {
		return 0, err
	}
	return strconv.Atoi(strings.TrimSpace(string(out)))
}

// IsAncestor reports whether commit a is reachable from b (a is merged into b).
func (r *Repo) IsAncestor(ctx context.Context, a, b string) bool {
	_, err := r.git(ctx, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Dirty reports uncommitted changes to tracked files or a merge, rebase or
// cherry-pick in progress. Untracked files don't count: a merge refuses on
// its own when it would overwrite one.
func (r *Repo) Dirty(ctx context.Context) (bool, error) {
	st, err := r.Status(ctx)
	if err != nil {
		return false, err
	}
	if st.Operation != "" {
		return true, nil
	}
	return slices.ContainsFunc(st.Files, func(f FileChange) bool { return f.Kind != Untracked }), nil
}

// FileStat is one file's line counts in a DiffStat.
type FileStat struct {
	Path     string `json:"path"`     // relative to the work tree
	OrigPath string `json:"origPath"` // source of a rename
	Added    int    `json:"added"`
	Deleted  int    `json:"deleted"`
	Binary   bool   `json:"binary"`
	// Untracked: a new file git doesn't track yet.
	Untracked bool `json:"untracked"`
}

// DiffStat summarises what the work tree changed since it forked from base.
type DiffStat struct {
	// MergeBase is where the branch left base; diffs are taken against it.
	MergeBase string     `json:"mergeBase"`
	Files     []FileStat `json:"files"`
	// Count covers every file. Added and Deleted cover every tracked file but
	// only the new files that are listed (their lines are counted by reading
	// them, so the rest are left out).
	Count     int  `json:"count"`
	Added     int  `json:"added"`
	Deleted   int  `json:"deleted"`
	Truncated bool `json:"truncated"`
}

const (
	// untrackedReadLimit bounds how much of one new file is read to count its lines.
	untrackedReadLimit = 1 << 20
	// untrackedReadBudget bounds the bytes read for all new files of one DiffStat.
	untrackedReadBudget = 16 << 20
)

// DiffStat compares the work tree (commits, uncommitted edits and untracked
// files) with its merge base with base branch. At most max files are listed.
func (r *Repo) DiffStat(ctx context.Context, base string, max int) (DiffStat, error) {
	mb, ok := r.MergeBase(ctx, HeadRef(base), "HEAD")
	if !ok {
		return DiffStat{}, fmt.Errorf("%s and HEAD have no common commit", base)
	}
	out, err := r.git(ctx, "diff", "--numstat", "-z", "-M", "--no-ext-diff", mb, "--")
	if err != nil {
		return DiffStat{}, err
	}
	files := parseNumstat(out)
	out, err = r.git(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return DiffStat{}, err
	}
	untracked := splitNUL(out)
	st := DiffStat{MergeBase: mb, Files: []FileStat{}, Count: len(files) + len(untracked)}
	for _, f := range files {
		st.Added += f.Added
		st.Deleted += f.Deleted
	}
	budget := untrackedReadBudget
	for _, p := range untracked {
		if len(files) >= max {
			break
		}
		if err := ctx.Err(); err != nil {
			return DiffStat{}, err
		}
		f := FileStat{Path: p, Untracked: true}
		var read int
		f.Added, f.Binary, read = countLines(filepath.Join(r.Root, filepath.FromSlash(p)), min(budget, untrackedReadLimit))
		budget -= read
		st.Added += f.Added
		files = append(files, f)
	}
	if len(files) > max {
		files = files[:max]
	}
	st.Truncated = len(files) < st.Count
	st.Files = append(st.Files, files...)
	return st, nil
}

// CommitStat is DiffStat for a commit instead of the work tree: what commit
// changed since it left base branch.
func (r *Repo) CommitStat(ctx context.Context, base, commit string, max int) (DiffStat, error) {
	if !objectName.MatchString(commit) {
		return DiffStat{}, fmt.Errorf("invalid commit %q", commit)
	}
	mb, ok := r.MergeBase(ctx, HeadRef(base), commit)
	if !ok {
		return DiffStat{}, fmt.Errorf("%s and %s have no common commit", base, commit)
	}
	out, err := r.git(ctx, "diff", "--numstat", "-z", "-M", "--no-ext-diff", mb, commit, "--")
	if err != nil {
		return DiffStat{}, err
	}
	files := parseNumstat(out)
	st := DiffStat{MergeBase: mb, Files: []FileStat{}, Count: len(files)}
	for _, f := range files {
		st.Added += f.Added
		st.Deleted += f.Deleted
	}
	st.Files = append(st.Files, files[:min(len(files), max)]...)
	st.Truncated = len(st.Files) < st.Count
	return st, nil
}

// parseNumstat reads `git diff --numstat -z`: "added\tdeleted\tpath\0", or
// "added\tdeleted\t\0old\0new\0" for a rename; binary files show "-".
func parseNumstat(out []byte) []FileStat {
	var files []FileStat
	fields := splitNUL(out)
	for i := 0; i < len(fields); i++ {
		parts := strings.SplitN(fields[i], "\t", 3)
		if len(parts) != 3 {
			continue
		}
		f := FileStat{Path: parts[2]}
		if parts[0] == "-" {
			f.Binary = true
		} else {
			f.Added, _ = strconv.Atoi(parts[0])
			f.Deleted, _ = strconv.Atoi(parts[1])
		}
		if f.Path == "" && i+2 < len(fields) {
			f.OrigPath, f.Path = fields[i+1], fields[i+2]
			i += 2
		}
		files = append(files, f)
	}
	return files
}

// countLines counts the lines in the first limit bytes of a new regular file;
// a file with a NUL byte is binary. Symlinks, FIFOs, devices and sockets are
// never opened (a FIFO would block the reader forever). read is the number
// of bytes read.
func countLines(path string, limit int) (lines int, binary bool, read int) {
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || limit <= 0 {
		return 0, false, 0
	}
	// Should the file be swapped for a link or a FIFO after Lstat,
	// OpenRegular refuses it without blocking.
	f, err := osfile.OpenRegular(path)
	if err != nil {
		return 0, false, 0
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)))
	if err != nil || len(b) == 0 {
		return 0, false, len(b)
	}
	if bytes.IndexByte(b, 0) >= 0 {
		return 0, true, len(b)
	}
	n := bytes.Count(b, []byte{'\n'})
	if b[len(b)-1] != '\n' {
		n++
	}
	return n, false, len(b)
}

// MergeConflictError: merging would conflict (or did, and was backed out).
type MergeConflictError struct {
	Files []string
}

func (e *MergeConflictError) Error() string {
	return fmt.Sprintf("the merge conflicts in %d file(s): %s", len(e.Files), strings.Join(e.Files, ", "))
}

// MergeConflicts lists the files that would conflict if local branch were merged
// into local branch into, without touching any work tree (git merge-tree). An old git
// without --write-tree reports none; Merge still backs out of a conflict.
func (r *Repo) MergeConflicts(ctx context.Context, into, branch string) ([]string, error) {
	out, err := r.git(ctx, "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", HeadRef(into), HeadRef(branch))
	if err == nil {
		return nil, nil
	}
	switch exitCode(err) {
	case 1: // conflicts
	case 129: // usage: this git predates --write-tree
		return nil, nil
	default:
		return nil, err
	}
	fields := splitNUL(out)
	var files []string
	for _, f := range fields[min(1, len(fields)):] { // the first field is the tree
		if f == "" {
			break
		}
		if !slices.Contains(files, f) {
			files = append(files, f)
		}
	}
	return files, nil
}

func exitCode(err error) int {
	var ee interface{ ExitCode() int }
	if errors.As(err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// Merge merges local branch into the checked-out branch. A conflicting merge is
// aborted, leaving the work tree as it was, and reported as a
// *MergeConflictError.
func (r *Repo) Merge(ctx context.Context, branch string) error {
	_, err := r.git(ctx, "merge", "--no-edit", HeadRef(branch))
	if err == nil {
		return nil
	}
	if r.operation() != "merging" {
		return err
	}
	files := r.conflicted(ctx)
	if _, abortErr := r.git(ctx, "merge", "--abort"); abortErr != nil {
		return fmt.Errorf("%w; aborting the merge failed too: %v", err, abortErr)
	}
	return &MergeConflictError{Files: files}
}

// MergeInto merges local branch base into the checked-out branch, always with
// a merge commit (a fast-forward would make a task without work of its own
// look merged), and on conflicts leaves
// the merge in progress for someone (an agent) to resolve; it returns the
// conflicted files.
func (r *Repo) MergeInto(ctx context.Context, base string) ([]string, error) {
	_, err := r.git(ctx, "merge", "--no-ff", "--no-edit", HeadRef(base))
	if err == nil {
		return nil, nil
	}
	if r.operation() != "merging" {
		return nil, err
	}
	return r.conflicted(ctx), nil
}

func (r *Repo) conflicted(ctx context.Context) []string {
	st, err := r.Status(ctx)
	if err != nil {
		return nil
	}
	var files []string
	for _, f := range st.Files {
		if f.Kind == Conflicted {
			files = append(files, f.Path)
		}
	}
	return files
}

// RemoveWorktreeEntry forgets the one linked worktree whose folder was path
// (already deleted) by removing its admin dir in $GIT_COMMON_DIR/worktrees,
// found by the gitdir file that points back at path/.git. Unlike
// `git worktree prune` it leaves other missing worktrees alone (moved, or
// on a volume that isn't mounted).
func (r *Repo) RemoveWorktreeEntry(ctx context.Context, path string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	admin := filepath.Join(r.CommonDir, "worktrees")
	entries, err := os.ReadDir(admin)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	want := filepath.Join(filepath.Clean(path), ".git")
	for _, e := range entries {
		b, err := os.ReadFile(filepath.Join(admin, e.Name(), "gitdir"))
		if err != nil || !e.IsDir() {
			continue
		}
		if got := filepath.Clean(strings.TrimSpace(string(b))); got == want || resolved(got) == resolved(want) {
			return os.RemoveAll(filepath.Join(admin, e.Name()))
		}
	}
	return fmt.Errorf("%w: %s", ErrNoWorktree, path)
}

// ErrNoWorktree: the repository records no worktree for that folder.
var ErrNoWorktree = errors.New("not a worktree of this repository")

// resolved resolves the symlinks of the longest existing prefix of p
// (/var → /private/var on macOS) so recorded and given paths compare.
func resolved(p string) string {
	dir, rest := p, ""
	for {
		if real, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(real, rest)
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return p
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}

// PushBranch pushes local branch to the default remote under the same name
// and makes it the branch's upstream, whatever the work tree has checked out.
func (r *Repo) PushBranch(ctx context.Context, branch string) error {
	if !r.BranchExists(ctx, branch) {
		return errors.New("no local branch " + branch)
	}
	remote, err := r.defaultRemote(ctx)
	if err != nil {
		return err
	}
	_, err = r.git(ctx, "push", "--set-upstream", remote, HeadRef(branch)+":"+HeadRef(branch))
	return err
}

// PushCommit pushes commit, and nothing newer, to branch on the default
// remote, never with force: ErrNotFastForward when the branch there has
// commits that commit lacks.
func (r *Repo) PushCommit(ctx context.Context, commit, branch string) error {
	if !objectName.MatchString(commit) {
		return fmt.Errorf("invalid commit %q", commit)
	}
	if !r.BranchExists(ctx, branch) {
		return errors.New("no local branch " + branch)
	}
	remote, err := r.defaultRemote(ctx)
	if err != nil {
		return err
	}
	_, err = r.git(ctx, "push", "--no-force", remote, commit+":"+HeadRef(branch))
	if err != nil && (strings.Contains(err.Error(), "(fetch first)") || strings.Contains(err.Error(), "(non-fast-forward)")) {
		return ErrNotFastForward
	}
	return err
}

// ErrNotFastForward: the remote branch has commits the pushed one lacks.
var ErrNotFastForward = errors.New("the branch on the remote has commits this one lacks")

// StatBetween lists what commit to changed since its ancestor from, with
// line counts. A renamed file is listed under both its names.
func (r *Repo) StatBetween(ctx context.Context, from, to string) ([]FileStat, error) {
	for _, c := range []string{from, to} {
		if !objectName.MatchString(c) {
			return nil, fmt.Errorf("invalid commit %q", c)
		}
	}
	out, err := r.git(ctx, "diff", "--numstat", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", from, to, "--")
	if err != nil {
		return nil, err
	}
	return parseNumstat(out), nil
}

// IgnoredFiles counts the ignored files and folders in the work tree (.env,
// build output): git leaves them out of status, but deleting the worktree
// deletes them too.
func (r *Repo) IgnoredFiles(ctx context.Context) (int, error) {
	out, err := r.git(ctx, "ls-files", "--others", "--ignored", "--exclude-standard", "--directory", "-z")
	if err != nil {
		return 0, err
	}
	return len(splitNUL(out)), nil
}

// CommittedPaths returns those of paths whose content in HEAD differs from
// their content at rev (renames not followed: each path on its own), that is
// the paths a branch changed in its commits since rev, as opposed to only in
// the index or the work tree.
func (r *Repo) CommittedPaths(ctx context.Context, rev string, paths []string) ([]string, error) {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return nil, errors.New("invalid revision " + rev)
	}
	if len(paths) == 0 {
		return nil, nil
	}
	args := append([]string{"diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", rev, "HEAD", "--"}, literals(paths)...)
	out, err := r.git(ctx, args...)
	if err != nil {
		return nil, err
	}
	return splitNUL(out), nil
}

// RestoreFrom brings paths back to their content at rev in both the index and
// the work tree: a path rev has is checked out from it; a path rev lacks is
// removed from the index and deleted from disk. The deletion goes through
// os.Root, so a path whose folder an agent swapped for a link never deletes
// anything outside the work tree. Nothing is committed.
func (r *Repo) RestoreFrom(ctx context.Context, rev string, paths []string) error {
	if rev == "" || strings.HasPrefix(rev, "-") {
		return errors.New("invalid revision " + rev)
	}
	for _, p := range paths {
		if !filepath.IsLocal(filepath.FromSlash(p)) {
			return fmt.Errorf("restore: %q is not a path inside the repository", p)
		}
	}
	at, err := r.pathsAt(ctx, rev, paths)
	if err != nil {
		return err
	}
	var restore, remove []string
	for _, p := range paths {
		if at[p] {
			restore = append(restore, p)
		} else {
			remove = append(remove, p)
		}
	}
	if len(restore) > 0 {
		args := append([]string{"restore", "--source=" + rev, "--staged", "--worktree", "--"}, literals(restore)...)
		if _, err := r.git(ctx, args...); err != nil {
			return err
		}
	}
	if len(remove) == 0 {
		return nil
	}
	args := append([]string{"rm", "--cached", "--ignore-unmatch", "-q", "--"}, literals(remove)...)
	if _, err := r.git(ctx, args...); err != nil {
		return err
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, p := range remove {
		if err := root.Remove(filepath.FromSlash(p)); err != nil && !errors.Is(err, os.ErrNotExist) {
			return fmt.Errorf("delete %s: %w", p, err)
		}
	}
	return nil
}

// pathsAt reports which of paths are files at rev.
func (r *Repo) pathsAt(ctx context.Context, rev string, paths []string) (map[string]bool, error) {
	found := map[string]bool{}
	out, err := r.git(ctx, append([]string{"ls-tree", "-r", "-z", "--name-only", rev, "--"}, literals(paths)...)...)
	if err != nil {
		return nil, err
	}
	for _, p := range splitNUL(out) {
		found[p] = true
	}
	return found, nil
}

// Content identities (ContentIDs): what a "reviewed" mark records of a file.
const (
	// DeletedID is the identity of a file that is not in the work tree.
	DeletedID = "deleted"
	// maxLinkTarget bounds the link target kept in a link's identity.
	maxLinkTarget = 4096
)

// ContentIDs returns an identity of each path's current content in the work
// tree, one that changes when the content does: "blob:<hash>" (git's object
// id of the bytes, hashed with --no-filters so no driver runs) for a regular
// file, "link:<target>" for a symbolic link (never followed), DeletedID for a
// path that does not exist. Every regular file is hashed by one git process.
// A path that is something else (a folder, a FIFO), leads through a link out
// of the work tree, or that git's --stdin-paths cannot carry (a newline in
// it) gets "", which no mark matches.
func (r *Repo) ContentIDs(ctx context.Context, paths []string) (map[string]string, error) {
	out := make(map[string]string, len(paths))
	if len(paths) == 0 {
		return out, nil
	}
	root, err := os.OpenRoot(r.Root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	var regular []string
	for _, p := range paths {
		out[p] = ""
		rel := filepath.FromSlash(p)
		if !filepath.IsLocal(rel) {
			continue
		}
		info, err := root.Lstat(rel)
		switch {
		case errors.Is(err, os.ErrNotExist):
			out[p] = DeletedID
		case err != nil:
		case info.Mode()&os.ModeSymlink != 0:
			if target, err := root.Readlink(rel); err == nil && len(target) <= maxLinkTarget {
				out[p] = "link:" + target
			}
		case info.Mode().IsRegular() && !strings.ContainsAny(p, "\n\r") && !strings.HasPrefix(p, `"`):
			regular = append(regular, p)
		}
	}
	if len(regular) == 0 {
		return out, nil
	}
	// The paths were checked above, through os.Root, to be regular files of
	// the work tree; git opens them by name, relative to the work tree.
	hashes, err := r.gitInput(ctx, []byte(strings.Join(regular, "\n")+"\n"), "hash-object", "--no-filters", "--stdin-paths")
	if err != nil {
		return nil, err
	}
	lines := strings.Fields(string(hashes))
	if len(lines) != len(regular) {
		return nil, fmt.Errorf("git hash-object returned %d hashes for %d files", len(lines), len(regular))
	}
	for i, p := range regular {
		out[p] = "blob:" + lines[i]
	}
	return out, nil
}
