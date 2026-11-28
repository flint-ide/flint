package workflows

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"flint/internal/git"
)

// Conditions (docs/design/workflows.md, "Conditions"): a step with if is
// started as any step, and its condition is read before it is taken: in
// its goroutine outside a group, and for a group once for every member
// before any of them is taken (launch). When
// it does not hold the step is done without being taken (Run.notRun). When
// Flint cannot tell which files changed, the step runs: a condition only
// ever leaves a step out on an answer Flint is sure of.

// maxChangedPaths bounds the changed files a condition reads.
const maxChangedPaths = 20000

// gitChangedPaths lists the files the worktree changed since its merge base
// with the branch base.
func gitChangedPaths(ctx context.Context, worktree, base string) ([]string, error) {
	repo, err := git.Open(ctx, worktree)
	if err != nil {
		return nil, errors.New("the worktree is not a git checkout")
	}
	paths, err := repo.ChangedPaths(ctx, "refs/heads/"+base, maxChangedPaths)
	switch {
	case errors.Is(err, git.ErrTooManyChanged):
		return nil, fmt.Errorf("more than %d files changed", maxChangedPaths)
	case err != nil:
		return nil, fmt.Errorf("git could not compare the worktree with %s", base)
	}
	return paths, nil
}

// condResult is a decided condition: whether the step is taken, why not
// (the step's output), a note for the log when Flint could not tell, and
// stopped when the start was stopped while it was read.
type condResult struct {
	holds     bool
	why, note string
	stopped   bool
}

// changeSet reads the files a run's task changed once, for every condition
// that asks: the members of a group read the same answer, taken before any
// of them started (their scripts change the worktree while they run).
type changeSet struct {
	e     *engine
	task  string
	read  bool
	paths []string
	note  string // why Flint could not tell ("" when paths is the answer)
}

// get reads the changed files, the first time only.
func (c *changeSet) get(ctx context.Context) ([]string, string) {
	if c.read {
		return c.paths, c.note
	}
	t, ok := c.e.host.AgentTasks(ctx, []string{c.task})[c.task]
	switch {
	case !ok || t.Stale || t.Worktree == "" || t.Base == "":
		c.note = "could not tell which files changed (the task has no worktree or base branch): the step runs"
	default:
		paths, err := c.e.changedPaths(ctx, t.Worktree, t.Base)
		if err != nil {
			c.note = fmt.Sprintf("could not tell which files changed (%v): the step runs", err)
		}
		c.paths = paths
	}
	if ctx.Err() == nil { // a stopped read is no answer to keep
		c.read = true
	}
	return c.paths, c.note
}

// conditionHolds applies the decided condition res of the start s and
// reports whether the step is to be taken; when it is not, the step is
// marked not run.
func (e *engine) conditionHolds(r Run, s stepStart, res condResult) bool {
	if res.stopped {
		return false // Stop decides, or Flint quits (interrupted at the next start)
	}
	if res.note != "" {
		_ = e.completeStep(r.ID, s, func(r Run, m int, _ policy, now int64) Run { return r.clone().logged(now, m, res.note) })
	}
	if res.holds {
		return true
	}
	_ = e.completeStep(r.ID, s, func(r Run, m int, p policy, now int64) Run { return r.notRun(m, res.why, p, now) })
	return false
}

// evalCondition decides step m's condition, reading the changed files from
// changes. A step without one is taken.
func (e *engine) evalCondition(ctx context.Context, r Run, m int, changes *changeSet) condResult {
	if r.Steps[m].If == nil {
		return condResult{holds: true}
	}
	c := *r.Steps[m].If
	if c.Step != "" {
		got := r.stepOutcome(c.Step)
		if (got == c.Outcome) != c.Not {
			return condResult{holds: true}
		}
		return condResult{why: fmt.Sprintf("if %s: %s %s", conditionText(c, r.Steps), r.titleOf(c.Step), outcomeWords(got))}
	}
	patterns := strings.Join(c.Changed, ", ")
	paths, note := changes.get(ctx)
	if ctx.Err() != nil {
		return condResult{stopped: true}
	}
	if note != "" {
		return condResult{holds: true, note: note}
	}
	match, path, err := anyMatch(ctx, c.Changed, paths)
	switch {
	case err != nil:
		return condResult{stopped: true}
	case match != c.Not:
		return condResult{holds: true}
	case c.Not:
		return condResult{why: fmt.Sprintf("%s changed, which matches %s", path, patterns)}
	}
	return condResult{why: "no changed file matches " + patterns}
}

// stepOutcome is how the step id ended: passed, continued, skipped, or ""
// when it has not ended.
func (r Run) stepOutcome(id string) string {
	for i, s := range r.Steps {
		if s.ID != id {
			continue
		}
		switch rec := r.Records[i]; {
		case rec.State != StepDone:
			return ""
		case rec.NotRun:
			return OutcomeSkipped
		case rec.Skipped:
			return OutcomeContinued
		}
		return OutcomePassed
	}
	return ""
}

// titleOf is the title of the step id (the id when there is none).
func (r Run) titleOf(id string) string {
	for _, s := range r.Steps {
		if s.ID == id {
			return s.Title
		}
	}
	return id
}

// conditionText is the condition as the user reads it, with the step's
// title: "changed docs/**, *.md", "Test continued", "not Lint skipped".
func conditionText(c Condition, steps []Step) string {
	if c.Step != "" {
		for _, s := range steps {
			if s.ID == c.Step {
				c.Step = s.Title
			}
		}
	}
	return c.String()
}

func outcomeWords(outcome string) string {
	switch outcome {
	case OutcomePassed:
		return "passed"
	case OutcomeContinued:
		return "was continued past"
	case OutcomeSkipped:
		return "was skipped"
	}
	return "has not ended"
}
