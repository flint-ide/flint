package workflows

import (
	"context"
	"sync"
	"time"

	"flint/internal/away"
)

// "Since you last looked" for a run (docs/design/limits-and-progress.md): the
// window says when the user leaves the run's tab and when they are back.

// awayRuns are the runs the user left, with the state each step had.
type awayRuns struct {
	list  away.List
	mu    sync.Mutex
	steps map[string][]stepMark
}

// stepMark tells one end of a step from the next.
type stepMark struct {
	state    string
	attempts int
}

func stepMarks(r Run) []stepMark {
	out := make([]stepMark, len(r.Records))
	for i, rec := range r.Records {
		out[i] = stepMark{rec.State, rec.Attempts}
	}
	return out
}

// endedSince are the steps of r that ended after was, in their order.
func endedSince(r Run, was []stepMark) []away.Step {
	var out []away.Step
	for i, m := range stepMarks(r) {
		if i < len(was) && m == was[i] || r.Records[i].NotRun || m.state != StepDone && m.state != StepFailed {
			continue
		}
		out = append(out, away.Step{Title: r.Steps[i].Title, Failed: m.state == StepFailed})
	}
	return out
}

// Left says that the user stopped looking at the run.
func (a *API) Left(id string) { a.leaveRun(id, time.Now()) }

func (a *API) leaveRun(id string, now time.Time) {
	r, err := a.run(id)
	if err != nil || r.Over() {
		return
	}
	l := away.Leave(now, a.runUsage(r).Total)
	a.away.mu.Lock()
	if a.away.steps == nil {
		a.away.steps = map[string][]stepMark{}
	}
	a.away.steps[id] = stepMarks(r)
	for old := range a.away.steps {
		if old != id && a.away.list.Get(old) == nil {
			delete(a.away.steps, old) // the list dropped it
		}
	}
	a.away.mu.Unlock()
	a.away.list.Set(id, l)
	l.Read(a.engine.baseCtx(), func(ctx context.Context) []string {
		var out []string
		tasks := a.host.AgentTasks(ctx, r.tasks())
		for _, t := range r.tasks() {
			if dir := tasks[t].Worktree; dir != "" {
				out = append(out, dir)
			}
		}
		return out
	})
}

// Back says that the user looks at the run again and returns what happened
// since Left, nil when that is nothing worth a line.
func (a *API) Back(ctx context.Context, id string) *away.Since {
	return a.backAtRun(ctx, id, time.Now())
}

func (a *API) backAtRun(ctx context.Context, id string, now time.Time) *away.Since {
	l := a.away.list.Take(id)
	a.away.mu.Lock()
	was := a.away.steps[id]
	delete(a.away.steps, id)
	a.away.mu.Unlock()
	r, err := a.run(id)
	if err != nil || l == nil {
		return nil
	}
	s := l.Since(ctx, now, a.runUsage(r).Total, endedSince(r, was))
	if s != nil {
		for _, st := range withChats(runView(r, ""), a.host).Steps {
			if st.Question != nil {
				s.Questions++
			}
		}
	}
	return s
}
