package main

import (
	"context"
	"fmt"

	"flint/internal/agenttask"
	"flint/internal/git"
)

// Actions on one file of a task's change list (the Agent Tasks panel's row
// menu, flint task revert). The path always comes from outside (the web view,
// the command line): it must be one of the files the task's Changes lists,
// which git itself named, and it is handed to git only after "--" as a
// literal pathspec.

// RevertResult says what RevertFile did.
type RevertResult struct {
	// Paths are the files brought back to their content at the task's base
	// (two for a rename: the new path and the one it was renamed from).
	Paths []string `json:"paths"`
	// Commit is the short hash of the commit Flint made on the task's
	// branch to undo a change that was already committed there; "" when the
	// change was only in the worktree (then nothing is committed).
	Commit string `json:"commit"`
}

// errTaskBusy refuses a change to a task's worktree while its agent's turn
// runs: the agent would go on from files that changed under it.
func errTaskBusy(task agenttask.Task) error {
	return fmt.Errorf("the agent of %q is working (or waits for an answer): stop it or wait until its turn ends, then try again", task.Title)
}

// changedFile finds path among the files task changed (the list Changes
// shows, bounded by taskChangesLimit), in the worktree r. A file left out of
// a truncated list is refused like one the task did not change.
func changedFile(ctx context.Context, r *git.Repo, task agenttask.Task, path string) (git.FileStat, git.DiffStat, error) {
	if err := checkComparePath(path); err != nil {
		return git.FileStat{}, git.DiffStat{}, err
	}
	st, err := r.DiffStat(ctx, task.Base, taskChangesLimit)
	if err != nil {
		return git.FileStat{}, git.DiffStat{}, err
	}
	for _, f := range st.Files {
		if f.Path == path {
			return f, st, nil
		}
	}
	return git.FileStat{}, st, fmt.Errorf("%s is not one of the files the task changed (as listed)", path)
}

// RevertFile undoes task id's change to one file of its change list: the
// file goes back to its content where the task's branch left its base (a
// file the task added is deleted, one it deleted is restored; for a rename
// both paths go back). Uncommitted edits to it are lost.
//
// A change the task already committed is undone by a commit on the task's
// branch (only these paths, other staged changes stay staged). Restoring the
// work tree alone would leave an uncommitted reversal: the panel would show
// the file as unchanged while the branch still carries the change, and Merge
// refuses a worktree with uncommitted changes, so the reversal would wait for
// someone to commit it (or be lost with the worktree). A change that is only
// in the worktree needs no commit: restored, the file matches the branch.
//
// It refuses while the task's agent is mid-turn, and while a merge or rebase
// is in progress in the worktree.
func (t *TaskAPI) RevertFile(id, path string) (RevertResult, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return RevertResult{}, err
	}
	if agenttask.Busy(t.app.tasks.State(task.ID, task.State).State) {
		return RevertResult{}, errTaskBusy(task)
	}
	res, err := with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (RevertResult, error) {
		st, err := r.Status(ctx)
		if err != nil {
			return RevertResult{}, err
		}
		if st.Operation != "" {
			return RevertResult{}, fmt.Errorf("a %s is in progress in %s: finish or abort it first", st.Operation, task.Worktree)
		}
		f, diff, err := changedFile(ctx, r, task, path)
		if err != nil {
			return RevertResult{}, err
		}
		paths := []string{f.Path}
		if f.OrigPath != "" {
			paths = append(paths, f.OrigPath)
		}
		committed, err := r.CommittedPaths(ctx, diff.MergeBase, paths)
		if err != nil {
			return RevertResult{}, err
		}
		if err := r.RestoreFrom(ctx, diff.MergeBase, paths); err != nil {
			return RevertResult{}, err
		}
		res := RevertResult{Paths: paths}
		if len(committed) == 0 {
			return res, nil
		}
		msg := fmt.Sprintf("Undo the task's change to %s\n\nRestored as it was where %s left %s (%s), from Flint at the user's request.",
			path, task.Branch, task.Base, shortHash(diff.MergeBase))
		res.Commit, err = r.Commit(ctx, msg, committed, false)
		if err != nil {
			return RevertResult{}, fmt.Errorf("%s was restored in the worktree, but committing the undo failed (commit it before merging): %w", path, err)
		}
		t.app.committed(ctx, r, res.Commit)
		return res, nil
	})
	if err != nil {
		return RevertResult{}, err
	}
	t.app.tasksChanged()
	return res, nil
}

func shortHash(h string) string {
	if len(h) > 10 {
		return h[:10]
	}
	return h
}
