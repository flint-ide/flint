package workflows

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"flint/internal/git"
)

// Conditions (docs/design/workflows.md, "Conditions"): a step with if is
// started as any step, and its goroutine reads the condition first. When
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

// conditionHolds reads the condition of the start s and reports whether
// the step is to be taken; when it is not, the step is marked not run.
func (e *engine) conditionHolds(ctx context.Context, r Run, s stepStart) bool {
	if r.Steps[s.member].If == nil {
		return true
	}
	holds, why, note := e.evalCondition(ctx, r, s.member)
	if note != "" {
		_ = e.completeStep(r.ID, s, func(r Run, m int, _ policy, now int64) Run { return r.clone().logged(now, m, note) })
	}
	if holds {
		return true
	}
	_ = e.completeStep(r.ID, s, func(r Run, m int, p policy, now int64) Run { return r.notRun(m, why, p, now) })
	return false
}

// evalCondition decides step m's condition: whether it holds, why not
// (the step's output), and a note for the log when Flint could not tell.
func (e *engine) evalCondition(ctx context.Context, r Run, m int) (holds bool, why, note string) {
	c := *r.Steps[m].If
	if c.Step != "" {
		got := r.stepOutcome(c.Step)
		if (got == c.Outcome) != c.Not {
			return true, "", ""
		}
		return false, fmt.Sprintf("if %s: %s %s", conditionText(c, r.Steps), r.titleOf(c.Step), outcomeWords(got)), ""
	}
	patterns := strings.Join(c.Changed, ", ")
	t, ok := e.host.AgentTasks(ctx, []string{r.Task})[r.Task]
	if !ok || t.Stale || t.Worktree == "" || t.Base == "" {
		return true, "", "could not tell which files changed (the task has no worktree or base branch): the step runs"
	}
	paths, err := e.changedPaths(ctx, t.Worktree, t.Base)
	if err != nil {
		return true, "", fmt.Sprintf("could not tell which files changed (%v): the step runs", err)
	}
	match, path := anyMatch(c.Changed, paths)
	switch {
	case match != c.Not:
		return true, "", ""
	case c.Not:
		return false, fmt.Sprintf("%s changed, which matches %s", path, patterns), ""
	}
	return false, "no changed file matches " + patterns, ""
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
