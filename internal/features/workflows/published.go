package workflows

import (
	"context"
	"errors"
	"strings"

	"flint/internal/git"
	"flint/internal/prtext"
	"flint/internal/testrun"
)

// What a pull request says about a run (docs/design/pull-request-evidence.md):
// the criteria and results of a gate, judged by the same rules and by the code
// as it is now. Reasons with names, notes or answers in them stay in Flint.

// taskEvidence is the Instance.TaskEvidence hook.
func (e *engine) taskEvidence(ctx context.Context, taskID string) (prtext.Run, bool) {
	r, ok := e.taskRunLocked(taskID)
	if !ok || taskID == "" {
		return prtext.Run{}, false
	}
	src := e.sources(ctx, r)
	read, onBranch := src.code, map[string]error{}
	src.code = func(m int, base string) (codeRead, error) {
		task := r.workTask(m)
		err, known := onBranch[task]
		if !known {
			err = e.branchCheckedOut(ctx, task)
			onBranch[task] = err
		}
		if err != nil {
			return codeRead{}, err
		}
		return read(m, base)
	}
	return published(r, taskID, src), true
}

// branchCheckedOut says why the worktree of task does not show what its
// branch holds: the code is read in the worktree, but the branch is pushed.
func (e *engine) branchCheckedOut(ctx context.Context, task string) error {
	t, ok := e.host.AgentTasks(ctx, []string{task})[task]
	if !ok || t.Stale {
		return errors.New("the task has no worktree")
	}
	repo, err := git.Open(ctx, t.Worktree)
	if err != nil {
		return err
	}
	head, err := repo.Resolve(ctx, "HEAD")
	if err != nil {
		return err
	}
	if branch, err := repo.Resolve(ctx, git.HeadRef(t.Branch)); err != nil || branch != head {
		return errors.New("another commit is checked out")
	}
	return nil
}

// published is what the description of the pull request of taskID says about r.
func published(r Run, taskID string, src sources) prtext.Run {
	out := prtext.Run{Workflow: r.Workflow, Over: r.Over(), Cut: r.CriteriaCut}
	for _, g := range evidenceRows(r, src) {
		out.Criteria = append(out.Criteria, r.publishedCriterion(g, taskID, src))
	}
	for m, s := range r.Steps {
		if s.Kind != KindScript && len(s.Checks) == 0 {
			continue
		}
		if r.workTask(m) != taskID {
			out.Elsewhere += max(1, len(s.Checks))
			continue
		}
		if s.Kind == KindScript {
			out.Results = append(out.Results, r.publishedScript(m, src))
		}
		for k := range s.Checks {
			out.Results = append(out.Results, r.publishedCheck(m, k, src))
		}
	}
	return out
}

func (r Run) publishedCriterion(g GateEvidence, taskID string, src sources) prtext.Criterion {
	c := prtext.Criterion{Text: g.Text, State: g.State, Claim: g.Claim}
	_, ev, ok := r.reported(g.Criterion)
	if !ok || ev.Kind == evidenceClaim {
		return c
	}
	c.Name = ev.Text
	if g.Index < 0 {
		c.Kind = prtext.KindUnknown
		return c
	}
	if r.workTask(g.Index) != taskID {
		c.Repo = r.workRepo(g.Index)
	}
	step := r.Steps[g.Index]
	why := func() string { return staleCode(r.Records[g.Index].Code, r.codeOf(g.Index, src)) }
	switch {
	case ev.Kind == evidenceFile:
		c.Kind = prtext.KindFile
	case ev.Kind == evidenceTest:
		c.Kind = prtext.KindTest
		if t := g.TestCheck; t != nil && t.Stale == "" {
			c.Without = t.Verdict
		}
	case ev.Kind == evidenceCheck:
		m, k := r.namedCheck(ev.Text)
		check := r.publishedCheck(m, k, src)
		c.Kind, c.Name = check.Kind, check.Title
		why = func() string { return check.Why }
	case step.Kind == KindScript:
		c.Kind, c.Name = prtext.KindScript, step.Title
	case step.Kind == KindGate:
		c.Kind, c.Name = prtext.KindGate, step.Title
	default:
		c.Kind, c.Name = prtext.KindAgentStep, step.Title
	}
	if g.State == EvidenceStale {
		c.Why = withoutNames(why())
	}
	return c
}

func (r Run) publishedScript(m int, src sources) prtext.Result {
	step, rec := r.Steps[m], r.Records[m]
	out := prtext.Result{Title: step.Title, Kind: prtext.KindScript}
	switch outcome := r.stepOutcome(step.ID); {
	case outcome == OutcomePassed:
		out.State = prtext.Passed
		if why := staleCode(rec.Code, r.codeOf(m, src)); why != "" {
			out.State, out.Why = prtext.Outdated, withoutNames(why)
		}
	case outcome == OutcomeContinued:
		out.State = prtext.Continued
	case outcome == OutcomeSkipped:
		out.State, out.Why = prtext.NotRun, "its condition did not hold"
		return out
	case rec.State == StepFailed:
		out.State = prtext.Failed
	default:
		out.State = prtext.NotRun
		return out
	}
	for _, t := range src.tests(m).results {
		switch t.Status {
		case testrun.Passed:
			out.TestsPassed++
		case testrun.Failed:
			out.TestsFailed++
		default:
			out.TestsSkipped++
		}
	}
	return out
}

// publishedCheck is check k of the gate m. What it got stays in Flint.
func (r Run) publishedCheck(m, k int, src sources) prtext.Result {
	c := r.Steps[m].Checks[k]
	out := prtext.Result{Title: c.Name, Kind: prtext.KindCheck}
	if c.Kind == checkQuery {
		out.Kind = prtext.KindQuery
	}
	state, why, answer := r.checkState(m, k, src)
	switch {
	case state == EvidenceChecked:
		out.State = prtext.Passed
	case state == EvidenceStale:
		out.State = prtext.Outdated
		out.Why = withoutNames(strings.TrimSuffix(strings.TrimPrefix(why, asExpectedBut), "."))
	case answer != "":
		out.State = prtext.Failed
	default:
		out.State = prtext.NotRun
	}
	return out
}

func (r Run) codeOf(m int, src sources) func(base string) (codeRead, error) {
	return func(base string) (codeRead, error) { return src.code(m, base) }
}

// withoutNames is a reason of staleCode without the files or the error it
// ends in.
func withoutNames(why string) string {
	why, _, _ = strings.Cut(why, ":")
	return why
}
