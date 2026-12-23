package git

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// ErrTooManyChanged is ChangedPaths' error when more paths changed than it
// may return.
var ErrTooManyChanged = errors.New("too many changed files")

// objectName is a full commit hash.
var objectName = regexp.MustCompile(`^[0-9a-f]{40}([0-9a-f]{24})?$`)

// ChangedPaths lists the files the work tree changed since its merge base
// with base (a ref such as "refs/heads/main"): what its commits changed,
// uncommitted edits, and untracked files that are not ignored. A deleted
// file is listed, and both names of a rename. More than max paths is
// ErrTooManyChanged. The paths are slash-separated, relative to the top,
// sorted, each once.
func (r *Repo) ChangedPaths(ctx context.Context, base string, max int) ([]string, error) {
	if base == "" || strings.HasPrefix(base, "-") {
		return nil, fmt.Errorf("invalid base %q", base)
	}
	mb, ok := r.MergeBase(ctx, "HEAD", base)
	if !ok || !objectName.MatchString(mb) {
		return nil, fmt.Errorf("no merge base with %s", base)
	}
	return r.changedFrom(ctx, mb, max)
}

// changedFrom lists what of the work tree differs from commit, as
// ChangedPaths does.
func (r *Repo) changedFrom(ctx context.Context, commit string, max int) ([]string, error) {
	diff, err := r.git(ctx, "diff", "--name-only", "-z", "--no-renames", "--no-ext-diff", "--no-textconv", commit, "--")
	if err != nil {
		return nil, err
	}
	untracked, err := r.git(ctx, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var out []string
	for _, raw := range [][]byte{diff, untracked} {
		for p := range strings.SplitSeq(string(raw), "\x00") {
			if p == "" {
				continue
			}
			out = append(out, p)
			if len(out) > 2*max { // both lists may name a path: dedupe below
				return nil, ErrTooManyChanged
			}
		}
	}
	slices.Sort(out)
	out = slices.Compact(out)
	if len(out) > max {
		return nil, ErrTooManyChanged
	}
	return out, nil
}
