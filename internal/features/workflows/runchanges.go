package workflows

import (
	"errors"
	"fmt"
)

// RepoChange is what one repository of a run across several changed.
type RepoChange struct {
	Repo string `json:"repo"`
	// Files is how many files its worktree differs in from the merge base
	// with its base branch (commits and uncommitted changes together), Ahead
	// how many commits its branch has beyond the base.
	Files int `json:"files"`
	Ahead int `json:"ahead"`
	// Note says why Flint could not tell ("" when it could).
	Note string `json:"note"`
}

// RunChanges reads, for each repository of a run across several, how many
// files changed (the read conditions use, bounded by 20,000 paths). It runs
// git in each worktree, so the run tab asks when it is shown and when the
// run changed, not with every list.
func (a *API) RunChanges(id string) ([]RepoChange, error) {
	r, err := a.run(id)
	if err != nil {
		return nil, err
	}
	if !r.multi() {
		return nil, errors.New("this run works in one repository")
	}
	ctx, cancel := a.ctx(requestTimeout)
	defer cancel()
	tasks := a.host.AgentTasks(ctx, r.tasks())
	out := make([]RepoChange, len(r.Repos))
	for i, rr := range r.Repos {
		t, ok := tasks[rr.Task]
		out[i] = RepoChange{Repo: rr.Name, Ahead: t.Ahead}
		if !ok || t.Stale || t.Worktree == "" || t.Base == "" {
			out[i].Note = "the agent task or its worktree is gone"
			continue
		}
		paths, err := a.engine.changedPaths(ctx, t.Worktree, t.Base)
		if err != nil {
			out[i].Note = fmt.Sprint(err)
			continue
		}
		out[i].Files = len(paths)
	}
	return out, nil
}
