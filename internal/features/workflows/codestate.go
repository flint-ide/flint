package workflows

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"slices"
	"strings"

	"flint/internal/cli"
	"flint/internal/git"
	"flint/internal/textsafe"
)

// The state of the code a script step ran on (docs/design/evidence.md, "Is
// it still the same code?"). A script that passed proves something about the
// code it saw; at the gate Flint compares that code with what is there now.
// When Flint cannot tell, it says so and never counts it as the same.

// maxCodeNote bounds CodeState.Note, in characters.
const maxCodeNote = 300

// CodeState is the code a script step's latest attempt ran on: a fingerprint
// of what the worktree changed since the commit Base, or Note, why there is
// none to compare with.
type CodeState struct {
	Base string `json:"base,omitempty"`
	Sum  string `json:"sum,omitempty"`
	Note string `json:"note,omitempty"`
}

// codeRead is a worktree's code as it is now.
type codeRead struct {
	base string
	// ids is the identity of the content of every file that differs from
	// base (git.Repo.ContentIDs), without the files a script may write.
	ids map[string]string
	// uncommitted are the files (of the same) that differ from the last
	// commit or are not in it: what would be merged does not have them.
	uncommitted []string
}

// gitCodeState reads worktree's code against base, a ref or the commit an
// earlier read was taken against. The files of skip are left out.
func gitCodeState(ctx context.Context, worktree, base string, skip []string) (codeRead, error) {
	repo, err := git.Open(ctx, worktree)
	if err != nil {
		return codeRead{}, errors.New("the worktree is not a git checkout")
	}
	mb, ok := repo.MergeBase(ctx, "HEAD", base)
	if !ok {
		return codeRead{}, errors.New("git could not compare the worktree with its base")
	}
	read := func(from string) ([]string, error) {
		paths, err := repo.ChangedPaths(ctx, from, maxChangedPaths)
		switch {
		case errors.Is(err, git.ErrTooManyChanged):
			return nil, fmt.Errorf("more than %d files changed", maxChangedPaths)
		case err != nil:
			return nil, errors.New("git could not list the changed files")
		}
		return slices.DeleteFunc(paths, func(p string) bool { return slices.Contains(skip, p) }), nil
	}
	paths, err := read(mb)
	if err != nil {
		return codeRead{}, err
	}
	uncommitted, err := read("HEAD")
	if err != nil {
		return codeRead{}, err
	}
	ids, err := repo.ContentIDs(ctx, paths)
	if err != nil {
		return codeRead{}, errors.New("git could not read the changed files")
	}
	for _, p := range paths {
		if ids[p] == "" { // a submodule, a FIFO: a change in it would go unseen
			return codeRead{}, fmt.Errorf("%s is not a file Flint can compare", p)
		}
	}
	return codeRead{base: mb, ids: ids, uncommitted: uncommitted}, nil
}

// sum is the fingerprint of c: a hash over every path and its content.
func (c codeRead) sum() string {
	paths := make([]string, 0, len(c.ids))
	for p := range c.ids {
		paths = append(paths, p)
	}
	slices.Sort(paths)
	h := sha256.New()
	for _, p := range paths {
		// Neither a path nor an identity holds a NUL byte.
		fmt.Fprintf(h, "%s\x00%s\x00", p, c.ids[p])
	}
	return hex.EncodeToString(h.Sum(nil))
}

// moved are the paths whose content differs between c and later, sorted.
func (c codeRead) moved(later codeRead) []string {
	var out []string
	for p, id := range later.ids {
		if c.ids[p] != id {
			out = append(out, p)
		}
	}
	for p := range c.ids {
		if _, ok := later.ids[p]; !ok {
			out = append(out, p)
		}
	}
	slices.Sort(out)
	return out
}

// between is the state of a script that ran between the reads before and
// after (each with its error).
func between(before codeRead, errBefore error, after codeRead, errAfter error) *CodeState {
	if err := cmp.Or(errBefore, errAfter); err != nil {
		return &CodeState{Note: codeNote("Flint could not tell which code it ran on: " + err.Error())}
	}
	if before.base != after.base {
		return &CodeState{Note: "the branch was moved to another base while it ran"}
	}
	if m := before.moved(after); len(m) > 0 {
		return &CodeState{Note: codeNote("files changed while it ran: " + someNames(m))}
	}
	return &CodeState{Base: after.base, Sum: after.sum()}
}

// someNames is "a, b, c and 4 more": the first gateNames of names.
func someNames(names []string) string {
	shown := make([]string, 0, gateNames)
	for _, n := range names[:min(len(names), gateNames)] {
		shown = append(shown, cli.Cut(oneLine(textsafe.Plain(n)), gateName/2))
	}
	s := strings.Join(shown, ", ")
	if more := len(names) - len(shown); more > 0 {
		s += fmt.Sprintf(" and %d more", more)
	}
	return s
}

func codeNote(s string) string { return cli.Cut(oneLine(textsafe.Plain(s)), maxCodeNote) }

// scriptFiles are the files the script steps that work in step m's
// repository declare: they are written by scripts, so they are no part of
// the code's state.
func (r Run) scriptFiles(m int) []string {
	var out []string
	for i, s := range r.Steps {
		if s.Kind == KindScript && r.workTask(i) == r.workTask(m) {
			out = append(out, s.Artifacts...)
		}
	}
	return out
}

// readCode reads the code of the worktree step m works in, against base (""
// for the task's base branch).
func (e *engine) readCode(ctx context.Context, r Run, m int, base string) (codeRead, error) {
	task := r.workTask(m)
	t, ok := e.host.AgentTasks(ctx, []string{task})[task]
	if !ok || t.Stale || t.Worktree == "" || t.Base == "" {
		return codeRead{}, errors.New("the task has no worktree or base branch")
	}
	if base == "" {
		base = git.HeadRef(t.Base)
	}
	return e.codeState(ctx, t.Worktree, base, r.scriptFiles(m))
}

// watchCode reads the code just before a script step runs. The function it
// returns reads it again when the script has ended and gives the step's
// state. In a run without criteria nothing asks for it, so nothing is read.
func (e *engine) watchCode(ctx context.Context, r Run, m int) func() *CodeState {
	if len(r.Criteria) == 0 {
		return func() *CodeState { return nil }
	}
	return e.watchWorktree(ctx, r, m)
}

// watchWorktree is watchCode for any step and run.
func (e *engine) watchWorktree(ctx context.Context, r Run, m int) func() *CodeState {
	before, errBefore := e.readCode(ctx, r, m, "")
	return func() *CodeState {
		after, errAfter := e.readCode(ctx, r, m, "")
		return between(before, errBefore, after, errAfter)
	}
}
