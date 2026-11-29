package workflows

import (
	"errors"
	"fmt"
	"path/filepath"
	"slices"

	"flint/internal/agenttask"
)

// RunRepo is one repository of a run across several (Run.Repos).
type RunRepo struct {
	// Name is the display name the steps' repos and repo resolved to.
	Name string `json:"name"`
	// Dir is the checkout the repository's task branches from.
	Dir string `json:"dir"`
	// Task is the repository's agent task.
	Task string `json:"task"`
}

// multi reports whether the run works in several repositories.
func (r Run) multi() bool { return len(r.Repos) > 1 }

// repoIndex is the index in Repos of the repository called name, -1 when
// none.
func (r Run) repoIndex(name string) int {
	return slices.IndexFunc(r.Repos, func(rr RunRepo) bool { return rr.Name == name })
}

// stepRepos are the indexes (in Repos) of the repositories step m works in:
// its repos or repo, else every repository. Empty for a run in one
// repository.
func (r Run) stepRepos(m int) []int {
	if !r.multi() || m < 0 || m >= len(r.Steps) {
		return nil
	}
	names := r.Steps[m].stepRepoNames()
	if len(names) == 0 {
		out := make([]int, len(r.Repos))
		for i := range out {
			out[i] = i
		}
		return out
	}
	var out []int
	for _, n := range names {
		if i := r.repoIndex(n); i >= 0 {
			out = append(out, i)
		}
	}
	return out
}

// workTask is the agent task whose worktree step m's files are read from
// (artifacts, a script's folder): the task of the first repository the
// step works in, the lead's for a step in all of them or a run in one.
func (r Run) workTask(m int) string {
	if idx := r.stepRepos(m); len(idx) > 0 {
		return r.Repos[idx[0]].Task
	}
	return r.Task
}

// workRepo is the name of the repository workTask(m) is in ("" for a run in
// one repository).
func (r Run) workRepo(m int) string {
	if idx := r.stepRepos(m); len(idx) > 0 {
		return r.Repos[idx[0]].Name
	}
	return ""
}

// chatTask is the agent task step m's chat is opened for: the task of its
// repository when it works in one only (its chat then runs in that worktree
// alone), else the lead's, whose chat works in every worktree of the group.
func (r Run) chatTask(m int) string {
	if r.stepAlone(m) {
		return r.workTask(m)
	}
	return r.Task
}

// stepAlone reports whether step m works in exactly one repository of a run
// across several: its chat then runs in that repository's worktree alone.
func (r Run) stepAlone(m int) bool { return r.multi() && len(r.stepRepos(m)) == 1 }

// tasks are the agent tasks of the run's repositories.
func (r Run) tasks() []string {
	if len(r.Repos) == 0 {
		return []string{r.Task}
	}
	out := make([]string, len(r.Repos))
	for i, rr := range r.Repos {
		out[i] = rr.Task
	}
	return out
}

// ReposLost fails a run across several repositories whose repositories
// cannot all be found any more (after a restart): a running step fails
// without being continued, and a paused, waiting or pending run is failed
// with the reason. Retry takes the step again once the worktree is back.
func (r Run) ReposLost(reason string, now int64) Run {
	if !r.multi() || r.Over() {
		return r
	}
	r = r.interrupted(reason, now)
	if r.State == StateFailed && r.Error == reason {
		return r
	}
	r = r.clone()
	r.State, r.Paused, r.Error = StateFailed, false, reason
	return r.logged(now, r.Current, reason)
}

// validRepos checks a stored run's repositories.
func validRepos(r Run) error {
	if len(r.Repos) == 0 {
		for i, st := range r.Steps {
			if len(st.stepRepoNames()) > 0 {
				return fmt.Errorf("step %d names repositories, but the run has one", i+1)
			}
		}
		return nil
	}
	if len(r.Repos) < 2 || len(r.Repos) > MaxRepos {
		return fmt.Errorf("%d repositories", len(r.Repos))
	}
	tasks := map[string]bool{}
	for i, rr := range r.Repos {
		switch {
		case !validRepoName(rr.Name) || r.repoIndex(rr.Name) != i:
			return errors.New("invalid repository name")
		case rr.Dir == "" || !filepath.IsAbs(rr.Dir) || filepath.Clean(rr.Dir) != rr.Dir || len(rr.Dir) > maxPath:
			return errors.New("invalid repository checkout")
		case !agenttask.ValidID(rr.Task) || tasks[rr.Task]:
			return errors.New("invalid repository task")
		}
		tasks[rr.Task] = true
	}
	if r.Repos[0].Task != r.Task || r.Repos[0].Dir != r.Dir {
		return errors.New("the first repository is not the run's task")
	}
	for i, st := range r.Steps {
		for _, n := range st.stepRepoNames() {
			if r.repoIndex(n) < 0 {
				return fmt.Errorf("step %d names the repository %s, which the run does not work in", i+1, n)
			}
		}
		if st.Kind == KindScript && st.Repo == "" {
			return fmt.Errorf("step %d is a script without repo in a run across several repositories", i+1)
		}
		if st.Kind == KindReview && len(st.stepRepoNames()) != 1 {
			return fmt.Errorf("step %d is a review that does not name one repository", i+1)
		}
	}
	return nil
}
