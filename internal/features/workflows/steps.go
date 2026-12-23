package workflows

import (
	"context"
	"slices"

	"flint/internal/agent"
)

// advance starts the run's next step, if it has one to start now (change
// starts it).
func (e *engine) advance(id string) {
	_, _ = e.change(id, func(r Run) (Run, error) {
		if _, ok := r.Next(); !ok || r.Task == "" {
			return r, errIdle
		}
		return r, nil
	})
}

// launch takes the steps change has just started in r (those started after
// the run's Exec was from): a chat or a script each, in a goroutine. A gate
// waits for the user while Flint makes its checks, and the first step's first start is the task's own
// first chat (taskContext). The conditions of a group's members are read
// together, before any member is taken, so a sibling's script never
// changes what a member's condition sees.
func (e *engine) launch(r Run, from int) {
	if atGate(r) {
		e.startChecks(r, nil)
		return
	}
	if r.State != StateRunning || !r.valid() {
		return
	}
	if r.Current == 0 && r.Exec == 1 {
		return
	}
	lo, hi := r.group(r.Current)
	if hi-lo == 1 {
		s := stepStart{member: r.Current, exec: r.Exec}
		ctx, ok := e.track(r.ID, s)
		if !ok {
			return
		}
		e.wg.Add(1)
		go func() {
			defer e.wg.Done()
			defer e.untrack(r.ID, s.exec)
			e.take(ctx, r, s, e.evalCondition(ctx, r, s.member, &changeSet{e: e}))
		}()
		return
	}
	type tracked struct {
		s   stepStart
		ctx context.Context
	}
	var starts []tracked
	siblingRuns := false
	for m := lo; m < hi; m++ {
		rec := r.Records[m]
		if rec.State == StepRunning && rec.Exec <= from {
			siblingRuns = true
		}
		if rec.State == StepRunning && rec.Exec > from {
			s := stepStart{member: m, exec: rec.Exec}
			if ctx, ok := e.track(r.ID, s); ok {
				starts = append(starts, tracked{s, ctx})
			}
		}
	}
	if len(starts) == 0 {
		return
	}
	e.wg.Add(1)
	go func() {
		defer e.wg.Done()
		// Every member's condition first, with one read of the changed
		// files (Stop cancels every member's context at once).
		// A member the fallback agent takes again while its siblings still
		// run keeps its condition: it held when the group started, and the
		// siblings' scripts have changed the worktree since.
		changes := &changeSet{e: e}
		results := make([]condResult, len(starts))
		for k, t := range starts {
			if siblingRuns {
				results[k] = condResult{holds: true}
				continue
			}
			results[k] = e.evalCondition(t.ctx, r, t.s.member, changes)
		}
		for k, t := range starts {
			e.wg.Add(1)
			go func() {
				defer e.wg.Done()
				defer e.untrack(r.ID, t.s.exec)
				e.take(t.ctx, r, t.s, results[k])
			}()
		}
	}()
}

// take takes one start of a step whose condition was decided (cond): its
// chat or script, or nothing when the condition leaves it out.
func (e *engine) take(ctx context.Context, r Run, s stepStart, cond condResult) {
	if !e.conditionHolds(r, s, cond) {
		return
	}
	if r.Steps[s.member].Kind == KindScript {
		e.takeScript(ctx, r, s)
	} else {
		e.takeChat(ctx, r, s)
	}
}

// track records the start s of run id, with a context Stop and Close
// cancel. It fails when the run moved on meanwhile (a Stop in between). A
// step outside a group replaces what the run was taking (a stale start);
// a member of a group runs next to its siblings.
func (e *engine) track(id string, s stepStart) (context.Context, bool) {
	base := e.baseCtx()
	e.mu.Lock()
	defer e.mu.Unlock()
	i := e.index(id)
	if e.closed || i < 0 || !e.runs[i].live(s) {
		return nil, false
	}
	list := e.execs[id]
	if !e.runs[i].grouped() {
		for _, old := range list {
			old.cancel() // stale: the run started a step again
		}
		list = nil
	}
	ctx, cancel := context.WithCancel(base)
	e.execs[id] = append(slices.Clone(list), execution{exec: s.exec, cancel: cancel})
	return ctx, true
}

func (e *engine) untrack(id string, exec int) {
	e.mu.Lock()
	defer e.mu.Unlock()
	list := e.execs[id]
	k := slices.IndexFunc(list, func(x execution) bool { return x.exec == exec })
	if k < 0 {
		return
	}
	list[k].cancel()
	list = slices.Delete(slices.Clone(list), k, k+1)
	if len(list) == 0 {
		delete(e.execs, id)
		return
	}
	e.execs[id] = list
}

// cancelExec cancels every step run id is taking.
func (e *engine) cancelExec(id string) {
	e.mu.Lock()
	list := e.execs[id]
	delete(e.execs, id)
	e.mu.Unlock()
	for _, x := range list {
		x.cancel()
	}
}

// completeStep applies the end of the start s to the run, unless the run no
// longer waits for it (it moved on, or the start was already ended: a hold):
// the run's latest start for a step outside a group, the member's own
// running start in one. fn gets the step's index.
func (e *engine) completeStep(id string, s stepStart, fn func(r Run, m int, p policy, now int64) Run) error {
	p, now := e.policy(), e.now()
	_, err := e.change(id, func(r Run) (Run, error) {
		if !r.live(s) || r.Records[s.member].State != StepRunning {
			return r, errStale
		}
		return fn(r, s.member, p, now), nil
	})
	return err
}

// policy reads the settings and agents a step's end depends on.
func (e *engine) policy() policy {
	s := Section.Get(e.host.Settings())
	p := policy{maxAttempts: s.MaxAttempts, fallback: s.FallbackAgent, resumeAfter: int64(s.ResumeAfterMinutes) * 60}
	if p.fallback != "" {
		p.available = e.host.Agents().Available
		c, err := e.host.ChatModel(p.fallback, "", "")
		p.fallbackSolo = err != nil || c.Engine != string(agent.Claude)
	}
	return p
}

// current reports whether exec is still the run's current step start.
func (e *engine) current(id string, exec int) bool {
	r, ok := e.get(id)
	return ok && !r.Over() && r.Exec == exec
}

// alive reports whether the run still waits for the start s.
func (e *engine) alive(id string, s stepStart) bool {
	r, ok := e.get(id)
	return ok && r.live(s)
}

// stop stops the run and everything it started that still runs: its
// running script, and every chat its steps opened that is still open (the
// task's own first chat as Flint reported it, never a lookup of "the
// task's latest chat", which may be one the user or an agent opened).
func (e *engine) stop(id, reason string) error {
	var stopped Run
	now := e.now()
	r, err := e.change(id, func(r Run) (Run, error) { return r.Stop(reason, now) })
	if err != nil {
		return err
	}
	stopped = r
	e.cancelExec(id)
	for _, chat := range e.runChats(stopped) {
		_ = e.host.StopChat(chat)
	}
	return nil
}

// kick advances every run that is not over and looks at their tasks.
func (e *engine) kick() {
	for _, r := range e.list() {
		if !r.Over() {
			e.advance(r.ID)
		}
	}
	e.kickTasks()
}
