package main

import (
	"context"

	"flint/internal/feature"
)

// TaskChangedFiles is the Host's read of what an agent task changed, for a
// workflow's gate. It goes through the same two calls the Agent Tasks panel
// makes (TaskAPI.Changes and TaskAPI.Overlaps), so the gate, the panel and
// the command line count the same files and mark the same ones outside the
// scope, whatever decides the scope. Both bound themselves (taskChangesLimit
// files, gitTimeout); ctx is not threaded into them, they take the app's.
func (h featureHost) TaskChangedFiles(_ context.Context, id string) (feature.ChangedFiles, error) {
	api := &TaskAPI{app: h.a, git: &GitAPI{app: h.a}}
	task, err := api.liveTask(id)
	if err != nil {
		return feature.ChangedFiles{}, err
	}
	c, err := api.Changes(id)
	if err != nil {
		return feature.ChangedFiles{}, err
	}
	out := feature.ChangedFiles{
		Files: c.Count, Added: c.Added, Deleted: c.Deleted, Truncated: c.Truncated, Reviewed: len(c.Reviewed),
		Scoped: len(c.Scope) > 0, Outside: append([]string{}, c.Outside...),
	}
	overlaps, err := api.Overlaps(task.Worktree)
	if err != nil {
		out.OverlapNote = err.Error()
		return out, nil
	}
	store := h.a.taskStore()
	for _, o := range overlaps {
		if o.Task != id {
			continue
		}
		for _, w := range o.With {
			title := w.Task
			if _, other, ok := store.Find(w.Task); ok && other.Title != "" {
				title = other.Title
			}
			out.Overlaps = append(out.Overlaps, feature.FileOverlap{Task: w.Task, Title: title, Files: w.Files, More: w.More})
		}
	}
	return out, nil
}
