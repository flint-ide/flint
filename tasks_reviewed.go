package main

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"flint/internal/agenttask"
	"flint/internal/git"
)

// "Reviewed" marks on a task's changed files (docs/discovery, idea 3): the
// user's statement that they read a file's change, kept per path with the
// identity of the content they marked (git.ContentIDs). A mark counts only
// while the file still has that content: once the file changes again it is
// reported unreviewed and the stale mark is dropped the next time the
// changes are read. Marks are set by the user's direct action in the window
// (SetReviewed) or by `flint task reviewed`, a human decision Flint asks
// about in its own dialog; no agent tool sets them.

// reviewedState compares the task's marks with the current content of the
// listed files it marked: reviewed are the listed paths whose content is
// the marked one, in the order of files; stale are the marks to drop (with
// the identity they had), those whose file changed and, when the list is
// complete, those of files the task no longer changes.
func reviewedState(ctx context.Context, r *git.Repo, task agenttask.Task, st git.DiffStat) (reviewed []string, stale map[string]string, err error) {
	reviewed = []string{}
	if len(task.Reviewed) == 0 {
		return reviewed, nil, nil
	}
	listed := map[string]bool{}
	var marked []string
	for _, f := range st.Files {
		listed[f.Path] = true
		if _, ok := task.Reviewed[f.Path]; ok {
			marked = append(marked, f.Path)
		}
	}
	ids, err := r.ContentIDs(ctx, marked)
	if err != nil {
		return reviewed, nil, err
	}
	stale = map[string]string{}
	for _, p := range marked {
		if id := ids[p]; id != "" && id == task.Reviewed[p] {
			reviewed = append(reviewed, p)
		} else {
			stale[p] = task.Reviewed[p]
		}
	}
	if !st.Truncated {
		for p, id := range task.Reviewed {
			if !listed[p] {
				stale[p] = id
			}
		}
	}
	return reviewed, stale, nil
}

// dropStaleMarks forgets the marks in stale, each only if it still holds the
// identity it had when it was found stale (a mark set again meanwhile stays).
func (a *App) dropStaleMarks(id string, stale map[string]string) {
	if len(stale) == 0 {
		return
	}
	err := a.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		_, task, ok := s.Find(id)
		if !ok {
			return s, nil
		}
		marks := maps.Clone(task.Reviewed)
		for p, old := range stale {
			if marks[p] == old {
				delete(marks, p)
			}
		}
		return s.SetReviewed(id, marks), nil
	})
	if err != nil {
		a.logf("drop stale reviewed marks: %v", err)
	}
}

// SetReviewed marks (reviewed true) or unmarks the given files of task id's
// change list as reviewed by the user, and returns the task's changes as
// Changes does. A mark records the file's content now. Only files the list
// shows can be marked, at most taskChangesLimit per task. It is the user's
// own statement: the window calls it on the user's click, and the command
// line only after the user's yes in Flint's dialog (task reviewed).
func (t *TaskAPI) SetReviewed(id string, paths []string, reviewed bool) (TaskChanges, error) {
	task, err := t.liveTask(id)
	if err != nil {
		return TaskChanges{}, err
	}
	if len(paths) == 0 || len(paths) > taskChangesLimit {
		return TaskChanges{}, fmt.Errorf("choose between 1 and %d files", taskChangesLimit)
	}
	var ids map[string]string
	if reviewed {
		ids, err = with(t.git, task.Worktree, gitTimeout, func(ctx context.Context, r *git.Repo) (map[string]string, error) {
			return t.reviewableIDs(ctx, r, task, paths)
		})
	} else {
		// Unmarking needs no content: any valid path, listed or not, loses its mark.
		for _, p := range paths {
			err = errors.Join(err, checkComparePath(p))
		}
	}
	if err != nil {
		return TaskChanges{}, err
	}
	err = t.app.saveTasks(func(s agenttask.Store) (agenttask.Store, error) {
		_, cur, ok := s.Find(id)
		if !ok {
			return nil, errors.New("no such task (it was removed)")
		}
		marks := maps.Clone(cur.Reviewed)
		if marks == nil {
			marks = map[string]string{}
		}
		for _, p := range paths {
			if reviewed {
				marks[p] = ids[p]
			} else {
				delete(marks, p)
			}
		}
		if len(marks) > taskChangesLimit {
			return nil, fmt.Errorf("a task keeps at most %d reviewed marks", taskChangesLimit)
		}
		return s.SetReviewed(id, marks), nil
	})
	if err != nil {
		return TaskChanges{}, err
	}
	t.app.tasksChanged()
	return t.Changes(id)
}

// reviewableIDs checks that each path is a file of task's change list and
// returns the identity of its content now. A file whose content has no
// identity (a folder, a link out of the worktree) cannot be marked.
func (t *TaskAPI) reviewableIDs(ctx context.Context, r *git.Repo, task agenttask.Task, paths []string) (map[string]string, error) {
	for _, p := range paths {
		if err := checkComparePath(p); err != nil {
			return nil, err
		}
	}
	st, err := r.DiffStat(ctx, task.Base, taskChangesLimit)
	if err != nil {
		return nil, err
	}
	listed := map[string]bool{}
	for _, f := range st.Files {
		listed[f.Path] = true
	}
	for _, p := range paths {
		if !listed[p] {
			return nil, fmt.Errorf("%s is not one of the files the task changed (as listed)", p)
		}
	}
	ids, err := r.ContentIDs(ctx, paths)
	if err != nil {
		return nil, err
	}
	for _, p := range paths {
		if ids[p] == "" {
			return nil, fmt.Errorf("%s is not a file Flint can tell the content of (a folder, or a link out of the worktree)", p)
		}
	}
	return ids, nil
}
