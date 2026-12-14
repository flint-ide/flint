package github

import (
	"encoding/json"
	"strings"
	"sync"

	gh "flint/internal/github"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/files"
	"flint/nativeui/shell"
)

// Agent tasks' pull requests (store/ci.ts followTasks, components/tasks/
// TaskCI.tsx): the agents area says which tasks have an open pull request
// (FollowTaskCI); their checks are read and polled here like the current
// branch's, and published as TaskCIChanged for the Agent Tasks panel's CI
// badge, "✦ Fix CI" (FixTaskCIRequest) and "✦ Review comments"
// (TaskReviewRequest).

// TaskBranch is an agent task whose pull request's CI is followed.
type TaskBranch struct {
	ID, Worktree, Branch string
}

// FollowTaskCI is published by the agents area whenever its task list
// changes: the tasks with a pull request that is not merged and a worktree
// that still exists. Tasks not listed are no longer followed.
type FollowTaskCI struct{ Tasks []TaskBranch }

// TaskCI is the CI of one task's pull request.
type TaskCI struct {
	Root, Branch string
	// Data is nil before the first read.
	Data  *gh.BranchChecks
	State Rollup
	Err   string
	// Fixing: Fix CI is reading the failed logs; Drafting: Review comments
	// is reading the comments.
	Fixing, Drafting bool
}

// TaskCIChanged is published when a followed task's CI changed: all of
// them, by task id.
type TaskCIChanged struct{ Tasks map[string]TaskCI }

// FixTaskCIRequest is "✦ Fix CI" of a task whose pull request fails CI:
// the failure goes to the task's chat.
type FixTaskCIRequest struct{ ID string }

// TaskReviewRequest is "✦ Review comments" of a task with an open pull
// request: the unresolved comments go to the task's chat.
type TaskReviewRequest struct{ ID string }

// TaskCIBadge is the processing badge of a task's card: the rollup and a
// tooltip of the counts and the failed checks; ok is false without a pull
// request or checks (useTaskCIBadge).
func TaskCIBadge(c TaskCI) (state Rollup, title string, ok bool) {
	if c.Data == nil || c.Data.PR == nil || c.State == RollupNone {
		return RollupNone, "", false
	}
	lines := []string{ChecksSummary(c.Data.Counts)}
	for _, ch := range c.Data.Checks {
		if ch.State == "failure" {
			lines = append(lines, "✗ "+CheckName(ch))
		}
	}
	return c.State, strings.Join(lines, "\n"), true
}

// CanFix: the task's pull request fails CI (TaskCIFix).
func (c TaskCI) CanFix() bool {
	return c.Data != nil && c.Data.PR != nil && c.State == RollupFailure
}

// CanAddressReview: the task's pull request is open (TaskReviewComments).
func (c TaskCI) CanAddressReview() bool {
	return c.Data != nil && c.Data.PR != nil && c.Data.PR.State == "OPEN"
}

// taskCIEntry is a followed task's ciEntry and its read sequence.
type taskCIEntry struct {
	ciEntry
	seq    int
	fixing bool
}

func (a *Area) installTaskCI() {
	a.taskCI = map[string]*taskCIEntry{}
	shell.Subscribe(a.s.Bus, a.followTasks)
	shell.Subscribe(a.s.Bus, func(r FixTaskCIRequest) { a.FixTaskCI(r.ID) })
	shell.Subscribe(a.s.Bus, func(r TaskReviewRequest) { a.AddressTaskReview(r.ID) })
}

// followTasks follows the listed tasks and forgets the others (followTasks).
func (a *Area) followTasks(f FollowTaskCI) {
	wanted := map[string]bool{}
	changed := false
	for _, t := range f.Tasks {
		if t.ID == "" || t.Worktree == "" || t.Branch == "" {
			continue
		}
		wanted[t.ID] = true
		if e := a.taskCI[t.ID]; e != nil && e.root == t.Worktree && e.branch == t.Branch {
			continue
		}
		a.forgetTaskCI(t.ID)
		a.taskCI[t.ID] = &taskCIEntry{ciEntry: ciEntry{root: t.Worktree, branch: t.Branch, state: RollupNone, loading: true}}
		changed = true
		a.RefreshTaskCI(t.ID)
	}
	for id := range a.taskCI {
		if !wanted[id] {
			a.forgetTaskCI(id)
			changed = true
		}
	}
	if changed {
		a.publishTaskCI()
	}
}

func (a *Area) forgetTaskCI(id string) {
	if e := a.taskCI[id]; e != nil {
		if e.stop != nil {
			e.stop()
		}
		e.seq++ // drops reads under way
		delete(a.taskCI, id)
	}
}

// TaskCI is a followed task's CI.
func (a *Area) TaskCI(id string) (TaskCI, bool) {
	e := a.taskCI[id]
	if e == nil {
		return TaskCI{}, false
	}
	return a.taskCIOf(e), true
}

func (a *Area) taskCIOf(e *taskCIEntry) TaskCI {
	c := TaskCI{Root: e.root, Branch: e.branch, Data: e.data, State: e.state, Err: e.err, Fixing: e.fixing}
	if e.data != nil && e.data.PR != nil {
		c.Drafting = a.drafting[detailsKey(e.root, e.data.PR.Number)+"#"]
	}
	return c
}

func (a *Area) publishTaskCI() {
	all := make(map[string]TaskCI, len(a.taskCI))
	for id, e := range a.taskCI {
		all[id] = a.taskCIOf(e)
	}
	a.s.Bus.Publish(TaskCIChanged{Tasks: all})
	a.s.Invalidate()
}

// RefreshTaskCI reads a followed task's checks now.
func (a *Area) RefreshTaskCI(id string) {
	e := a.taskCI[id]
	if e == nil {
		return
	}
	if e.stop != nil {
		e.stop()
		e.stop = nil
	}
	e.loading = true
	e.seq++
	seq := e.seq
	root, branch := e.root, e.branch
	shell.Go(a.s, func() (gh.BranchChecks, error) { return a.b.BranchChecks(root, branch) }, func(d gh.BranchChecks, err error) {
		if a.taskCI[id] != e || e.seq != seq {
			return // stopped following meanwhile
		}
		e.loading = false
		if err != nil {
			e.failures++
			e.err = err.Error()
		} else {
			raw, _ := json.Marshal(d.Counts)
			sig := string(raw)
			if d.PR != nil {
				sig += d.PR.HeadSHA
			}
			if sig == e.sig {
				e.unchanged++
			} else {
				e.unchanged = 0
			}
			e.sig, e.failures, e.err = sig, 0, ""
			e.data, e.state = &d, CIStateOf(&d)
		}
		a.scheduleTaskCI(id, e)
		a.publishTaskCI()
	})
}

// scheduleTaskCI polls again only while checks are running (ci.ts
// schedule), as scheduleCI does for the current branch.
func (a *Area) scheduleTaskCI(id string, e *taskCIEntry) {
	pending := e.data != nil && e.data.PR != nil && e.data.Counts.Pending > 0
	d, ok := PollDelay(a.b.CIPollSeconds(), pending, e.unchanged, e.failures, true, false)
	if !ok {
		return
	}
	e.stop = a.After(d, func() {
		if a.taskCI[id] == e {
			e.stop = nil
			a.RefreshTaskCI(id)
		}
	})
}

// showFolder adds a task's worktree to the workspace unless a folder of it
// holds it (store/agentTasks.ts showFolder).
func (a *Area) showFolder(path string) {
	for _, r := range a.s.Workspace().Roots {
		if path == r || strings.HasPrefix(path, strings.TrimSuffix(r, "/")+"/") {
			return
		}
	}
	a.s.Bus.Publish(files.AddRootRequest{Path: path})
}

// FixTaskCI hands a task's failed CI to its chat (fixCIWithAgent with a
// task target): Go reads the failed jobs' logs of up to MaxFixRuns runs;
// the draft lands in the chat of the task's worktree for the user to
// review and send.
func (a *Area) FixTaskCI(id string) {
	e := a.taskCI[id]
	if e == nil || e.fixing {
		return
	}
	c := a.taskCIOf(e)
	if !c.CanFix() {
		return
	}
	runs := FailedRuns(c.Data.Checks)
	if len(runs) == 0 {
		a.s.Toast("No failed GitHub Actions checks to read: open the check on GitHub", shell.ToastError)
		return
	}
	runs = runs[:min(len(runs), MaxFixRuns)]
	pr := *c.Data.PR
	root, branch := e.root, e.branch
	e.fixing = true
	a.publishTaskCI()
	shell.Go(a.s, func() ([]CIReport, error) {
		reports := make([]CIReport, len(runs))
		errs := make([]error, len(runs))
		var wg sync.WaitGroup
		for i, r := range runs {
			wg.Go(func() { reports[i], errs[i] = a.b.CIFailure(root, r.RunID, r.JobIDs) })
		}
		wg.Wait()
		for _, err := range errs {
			if err != nil {
				return nil, err
			}
		}
		return reports, nil
	}, func(reports []CIReport, err error) {
		e.fixing = false
		defer a.publishTaskCI()
		if err != nil {
			msg := err.Error()
			if IsSignInError(msg) {
				a.RequestSignIn()
			} else {
				a.s.Toast("Couldn't read the CI log: "+msg, shell.ToastError)
			}
			return
		}
		prompt := CIFixPrompt(reports, CIPromptContext{PR: &pr, WorkspaceBranch: branch})
		a.showFolder(root)
		a.s.Bus.Publish(agentreq.AskRequest{Prompt: prompt, Root: root})
	})
}

// AddressTaskReview puts the unresolved review comments of a task's open
// pull request in the task's chat (addressReviewComments with a task
// target).
func (a *Area) AddressTaskReview(id string) {
	e := a.taskCI[id]
	if e == nil {
		return
	}
	c := a.taskCIOf(e)
	if !c.CanAddressReview() {
		return
	}
	a.AddressReviewComments(ReviewTarget{Root: e.root, Number: c.Data.PR.Number, Task: true}, "", false)
}
