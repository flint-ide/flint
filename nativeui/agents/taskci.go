package agents

import (
	"flint/nativeui/github"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The CI of a task's pull request (components/tasks/TaskCI.tsx): the
// GitHub area follows it (github.FollowTaskCI) and publishes it
// (github.TaskCIChanged); the card shows its badge, "✦ Fix CI" and
// "✦ Review comments", which the GitHub area carries out.

func (a *Area) installTaskCI() {
	shell.Subscribe(a.s.Bus, func(e github.TaskCIChanged) {
		a.taskCI = e.Tasks
		a.s.Invalidate()
	})
}

// followTaskCI tells the GitHub area which tasks' pull requests to follow
// (store/ci.ts followTasks): those with one, not merged, whose worktree
// exists.
func (a *Area) followTaskCI() {
	var ts []github.TaskBranch
	for _, t := range a.tasks.list {
		if t.PullRequest == "" || t.Merged || t.Stale {
			continue
		}
		ts = append(ts, github.TaskBranch{ID: t.ID, Worktree: t.Worktree, Branch: t.Branch})
	}
	a.s.Bus.Publish(github.FollowTaskCI{Tasks: ts})
}

// TaskCI is the CI of a task's pull request as last published; ok is false
// without a pull request, or once it is merged (useTaskCI).
func (a *Area) TaskCI(t TaskView) (github.TaskCI, bool) {
	if t.PullRequest == "" || t.Merged {
		return github.TaskCI{}, false
	}
	c, ok := a.taskCI[t.ID]
	return c, ok
}

// ciBadgeColor is the processing badge's colour (processingState).
func ciBadgeColor(r github.Rollup) controls.BadgeColor {
	switch r {
	case github.RollupFailure:
		return controls.BadgeRed
	case github.RollupSuccess:
		return controls.BadgeGreen
	case github.RollupPending:
		return controls.BadgeBlue
	}
	return controls.BadgeGrey
}

// FixTaskCI is "✦ Fix CI" (TaskCIFix).
func (a *Area) FixTaskCI(t TaskView) { a.s.Bus.Publish(github.FixTaskCIRequest{ID: t.ID}) }

// AddressTaskReview is "✦ Review comments" (TaskReviewComments).
func (a *Area) AddressTaskReview(t TaskView) { a.s.Bus.Publish(github.TaskReviewRequest{ID: t.ID}) }
