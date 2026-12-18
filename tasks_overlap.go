package main

import (
	"errors"

	"flint/internal/agenttask"
	"flint/internal/git"
)

// Warning about parallel tasks that change the same files. File level only:
// it says that two live tasks of one repository both touched a path, not
// that their changes conflict, and it is no merge preview (MergeConflicts).

// overlapFiles bounds the shared files listed for one pair of tasks.
const overlapFiles = 20

// Overlaps lists, for each live unmerged task of the repository containing
// dir that shares changed files with another such task, the other tasks and
// the shared files. It is separate from List so the task list stays cheap.
// Tasks of one group overlap by design and are not paired; a task whose
// worktree is gone, that was merged, or that changed more files than
// taskChangesLimit is left out. Tasks of other repositories are never
// compared (a joint task has one task per repository).
func (t *TaskAPI) Overlaps(dir string) ([]agenttask.TaskOverlaps, error) {
	ctx, cancel := t.ctx(gitTimeout)
	defer cancel()
	r, err := t.git.repo(ctx, dir)
	if errors.Is(err, git.ErrNotRepository) {
		return []agenttask.TaskOverlaps{}, nil
	}
	if err != nil {
		return nil, err
	}
	var paths []agenttask.TaskPaths
	for _, task := range t.app.taskStore().List(cleanFolder(r.CommonDir)) {
		if !isDir(task.Worktree) || t.view(ctx, r, task).Merged {
			continue
		}
		wr, err := t.git.repo(ctx, task.Worktree)
		if err != nil {
			continue
		}
		changed, err := wr.ChangedPaths(ctx, git.HeadRef(task.Base), taskChangesLimit)
		if err != nil { // too many files, or no merge base: nothing to compare
			continue
		}
		paths = append(paths, agenttask.TaskPaths{ID: task.ID, Group: task.Group, Paths: changed})
	}
	return agenttask.Overlaps(paths, overlapFiles), nil
}
