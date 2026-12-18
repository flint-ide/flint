package workflows

import (
	"fmt"
	"slices"
	"strings"

	"flint/internal/textsafe"
)

// Parallel groups (docs/design/workflows.md, "Parallel steps"). Run.Current
// points at a group's first step; its steps (members) start together and
// each ends on its own (memberEnded); when none runs any more the group
// settles once for all of them. A step outside a group is a group of one
// and takes the transitions of run.go, unchanged.

// group is the half-open range of the group step i is in.
func (r Run) group(i int) (int, int) { return group(r.Steps, i) }

// grouped reports whether the current step is in a group of two or more.
func (r Run) grouped() bool {
	if !r.valid() {
		return false
	}
	lo, hi := r.group(r.Current)
	return hi-lo > 1
}

// groupRunning reports whether a member of the current group runs.
func (r Run) groupRunning() bool {
	lo, hi := r.group(r.Current)
	return slices.ContainsFunc(r.Records[lo:hi], func(rec Record) bool { return rec.State == StepRunning })
}

// nextMember is Next for a group: a pending member that no limit holds,
// while the run is running and no pause was asked for.
func (r Run) nextMember() (Step, bool) {
	if r.State != StateRunning || r.Paused {
		return Step{}, false
	}
	lo, hi := r.group(r.Current)
	for i := lo; i < hi; i++ {
		if rec := r.Records[i]; rec.State == StepPending && rec.Limit == "" {
			return r.Steps[i], true
		}
	}
	return Step{}, false
}

// startGroup is Started for a group: every pending member starts, each
// with its own Exec.
func (r Run) startGroup(now int64) Run {
	lo, hi := r.group(r.Current)
	for i := lo; i < hi; i++ {
		old := r.Records[i]
		if old.State != StepPending || old.Limit != "" {
			continue
		}
		r.Exec++
		r.Records[i] = Record{State: StepRunning, Attempts: old.Attempts + 1, Agent: old.Agent, Holds: old.Holds, Exec: r.Exec, Outputs: old.Outputs,
			SentBack: old.SentBack, Duration: old.Duration, Started: now}
		r = r.logged(now, i, fmt.Sprintf("Started %s (attempt %d)", r.title(i), r.Records[i].Attempts))
	}
	return r
}

// live reports whether s is a start the run still waits for: for a step
// outside a group the run's latest start (as before groups), for a member
// its record's running start.
func (r Run) live(s stepStart) bool {
	if r.Over() || !r.valid() {
		return false
	}
	lo, hi := r.group(r.Current)
	if s.member < lo || s.member >= hi {
		return false
	}
	if hi-lo == 1 {
		return r.Exec == s.exec
	}
	rec := r.Records[s.member]
	return rec.Exec == s.exec && rec.State == StepRunning
}

// stepStart is one start of a step: which step (member) and the run's Exec of
// it.
type stepStart struct {
	member, exec int
}

// withChat and withRunTab record what step m's attempt opened.
func (r Run) withChat(m int, chat string) Run {
	r = r.clone()
	r.Records[m].Chat = chat
	return r.addChat(m, chat)
}

func (r Run) withRunTab(m int, id string) Run {
	r = r.clone()
	r.Records[m].RunTab = id
	return r
}

// memberPassed marks member m done and settles the group.
func (r Run) memberPassed(m int, output string, p policy, now int64) Run {
	r = r.clone()
	rec := &r.Records[m]
	rec.State, rec.Output = StepDone, tailBytes(output, MaxOutput)
	rec.ended(now)
	rec.Agent, rec.Holds, rec.Reason, rec.Rework = "", 0, "", false
	return r.logged(now, m, "Passed: "+r.title(m)).settle(p, now)
}

// memberFailed marks member m failed and settles the group.
func (r Run) memberFailed(m int, reason, output string, rework bool, p policy, now int64) Run {
	r = r.clone()
	rec := &r.Records[m]
	rec.State, rec.Output = StepFailed, tailBytes(output, MaxOutput)
	rec.ended(now)
	rec.Reason, rec.Rework = tailBytes(reason, MaxNote), rework
	return r.logged(now, m, fmt.Sprintf("Failed: %s: %s", r.title(m), reason)).settle(p, now)
}

// memberLimited is a member a limit stopped: the fallback agent takes it
// again at once (as limited), else it waits, pending, for the group to
// settle as held. Its start is not counted.
func (r Run) memberLimited(m int, kind, reason string, p policy, now int64) Run {
	r = r.clone()
	before := r.memberAgent(m)
	rec := &r.Records[m]
	if rec.State == StepRunning && rec.Attempts > 0 {
		rec.Attempts--
	}
	rec.State, rec.Started = StepPending, 0 // a refused start adds no time
	refused := kind == LimitAgent && p.fallback != "" && p.fallback != before && slices.Contains(p.available, p.fallback) && p.refuses(r, m)
	if refused {
		r = r.logged(now, m, p.refusal())
		rec = &r.Records[m]
	}
	if kind == LimitAgent && p.fallback != "" && p.fallback != before && slices.Contains(p.available, p.fallback) && !refused {
		rec.Agent = p.fallback
		r = r.logged(now, m, fmt.Sprintf("%s reached its usage limit: %s takes the step", before, p.fallback))
		return r.settle(p, now)
	}
	rec.Holds++
	rec.Limit, rec.Reason = kind, tailBytes(strings.TrimSpace(reason), MaxNote)
	text := "Stopped by Flint's usage budget: " + r.title(m)
	if kind != LimitBudget {
		text = fmt.Sprintf("The agent %q reached its usage limit: %s", before, r.title(m))
	}
	return r.logged(now, m, text).settle(p, now)
}

// notRun marks step m done without taking it: its condition did not hold
// (why). The start is not counted. Outside a group the run goes on as
// after a pass; in one, the group settles.
func (r Run) notRun(m int, why string, p policy, now int64) Run {
	r = r.clone()
	rec := &r.Records[m]
	if rec.State == StepRunning && rec.Attempts > 0 {
		rec.Attempts--
	}
	rec.Started = 0
	rec.State, rec.NotRun, rec.Output = StepDone, true, tailBytes(why, MaxOutput)
	rec.Agent, rec.Holds = "", 0
	r = r.logged(now, m, "Skipped "+r.title(m)+": "+why)
	if r.grouped() {
		return r.settle(p, now)
	}
	return r.advance(now)
}

// settle decides for the current group once no member runs: a hard
// failure waits for the user; failures that all send the work back go to
// the earliest of their on-fail steps; a limit holds the run; else the
// group passed and the run goes on. While a member runs nothing changes.
func (r Run) settle(p policy, now int64) Run {
	lo, hi := r.group(r.Current)
	var failed, held, pending []int
	for i := lo; i < hi; i++ {
		switch rec := r.Records[i]; {
		case rec.State == StepRunning:
			return r
		case rec.State == StepFailed:
			failed = append(failed, i)
		case rec.State == StepPending && rec.Limit != "":
			held = append(held, i)
		case rec.State == StepPending:
			pending = append(pending, i)
		}
	}
	if len(failed) > 0 {
		target := len(r.Steps)
		for _, i := range failed {
			j := r.reworkTarget(i, lo, p.maxAttempts)
			if j < 0 {
				target = -1
				break
			}
			target = min(target, j)
		}
		if target < 0 {
			for _, i := range held {
				r.Records[i].Limit = "" // Retry or Continue anyway starts them
			}
			r.State, r.Error = StateFailed, r.groupError(failed, hi-lo)
			return r
		}
		feedback := textsafe.Plain(r.groupFeedback(failed)) // before the records are reset
		r = r.resetFrom(target)
		r.Records[target].SentBack++
		r.Feedback, r.Error = feedback, ""
		r.State = StateRunning
		if r.Paused {
			r.State = StatePaused
		}
		return r.logged(now, target, "Sent back to "+r.title(target)+" automatically")
	}
	if len(held) > 0 {
		m := held[0]
		rec := r.Records[m]
		var until int64
		if p.resumeAfter > 0 && rec.Holds < MaxAutoResumes {
			until = now + p.resumeAfter
		}
		for _, i := range held {
			r.Records[i].Limit, r.Records[i].Reason = "", ""
		}
		r.Hold = &Hold{Kind: rec.Limit, Reason: rec.Reason, Until: until, Count: rec.Holds}
		r.State, r.Paused, r.Error = StatePaused, true, ""
		text := "Paused: Flint's usage budget is spent"
		if rec.Limit != LimitBudget {
			text = fmt.Sprintf("Paused: the agent %q reached its usage limit", r.memberAgent(m))
		}
		return r.logged(now, m, text)
	}
	if len(pending) > 0 {
		if r.Paused { // asked for while the group ran: the rest waits for Resume
			r.State = StatePaused
			return r.logged(now, pending[0], "Paused")
		}
		return r // running: change starts them (Next)
	}
	r.Current = hi - 1
	return r.advance(now)
}

// reworkTarget is the on-fail step failed member i sends the work back to,
// -1 when its failure waits for the user.
func (r Run) reworkTarget(i, lo, maxAttempts int) int {
	rec, step := r.Records[i], r.Steps[i]
	if !rec.Rework || step.OnFail == "" || rec.Attempts >= maxAttempts {
		return -1
	}
	return slices.IndexFunc(r.Steps[:lo], func(s Step) bool { return s.ID == step.OnFail })
}

// groupError names each failed member with its reason.
func (r Run) groupError(failed []int, size int) string {
	parts := make([]string, len(failed))
	for k, i := range failed {
		parts[k] = r.title(i) + ": " + oneLine(r.Records[i].Reason)
	}
	return tailBytes(fmt.Sprintf("%d of %d steps failed: %s", len(failed), size, strings.Join(parts, " · ")), maxStoredLogText)
}

// groupFeedback joins what each failed member said, each part cut to an
// equal share of the stored bound, so the agent sees every finding at once.
func (r Run) groupFeedback(failed []int) string {
	share := maxStoredLogText/len(failed) - 2
	parts := make([]string, len(failed))
	for k, i := range failed {
		parts[k] = r.failureFeedback(i, r.Records[i].Reason, share)
	}
	return strings.Join(parts, "\n\n")
}

// failedMembers are the failed steps of the current group.
func (r Run) failedMembers() []int {
	var out []int
	if !r.valid() {
		return out
	}
	lo, hi := r.group(r.Current)
	for i := lo; i < hi; i++ {
		if r.Records[i].State == StepFailed {
			out = append(out, i)
		}
	}
	return out
}

// retryGroup is Retry for a group: the members that did not pass start
// again; the feedback stays.
func (r Run) retryGroup(now int64) Run {
	r = r.clone()
	lo, hi := r.group(r.Current)
	var names []string
	for i := lo; i < hi; i++ {
		if rec := &r.Records[i]; rec.State != StepDone {
			rec.State, rec.Reason, rec.Rework, rec.Limit = StepPending, "", false, ""
			names = append(names, r.title(i))
		}
	}
	r.State, r.Paused, r.Error, r.Hold = StateRunning, false, "", nil
	return r.logged(now, r.Current, "Taking "+strings.Join(names, ", ")+" again")
}

// skipGroup is Continue anyway for a group: every failed member passes
// (continued); members that did not run yet start, else the run goes on.
func (r Run) skipGroup(now int64) Run {
	r = r.clone()
	r.Error, r.Paused = "", false
	pending := false
	for _, i := range r.failedMembers() {
		r.Records[i].State, r.Records[i].Skipped = StepDone, true
		r = r.logged(now, i, "Continued anyway past "+r.title(i))
	}
	lo, hi := r.group(r.Current)
	for i := lo; i < hi; i++ {
		if r.Records[i].State == StepPending {
			r.Records[i].Limit, pending = "", true
		}
	}
	if pending {
		r.State = StateRunning
		return r
	}
	r.Current = hi - 1
	return r.advance(now)
}

// interruptedGroup is Interrupted for a group: every member that was
// running has failed.
func (r Run) interruptedGroup(now int64) Run {
	if !r.groupRunning() {
		return r
	}
	r = r.clone()
	const reason = "Flint quit while this step was running: Retry takes it again"
	lo, hi := r.group(r.Current)
	for i := lo; i < hi; i++ {
		if r.Records[i].State == StepRunning {
			r.Records[i].State, r.Records[i].Reason, r.Records[i].Rework = StepFailed, reason, false
			r.Records[i].Started = 0 // no time added: how long Flint was down is unknown
		}
	}
	for i := lo; i < hi; i++ {
		r.Records[i].Limit = ""
	}
	r.State, r.Error = StateFailed, reason
	return r.logged(now, r.Current, r.Error)
}

// recheckMembers are the failed review members of the current group that
// have a chat: Check again reads them.
func (r Run) recheckMembers() []int {
	var out []int
	for _, i := range r.failedMembers() {
		if k := r.Steps[i].Kind; (k == KindReview || k == KindAgent) && r.Records[i].Chat != "" {
			out = append(out, i)
		}
	}
	return out
}

// RecheckedGroup is Check again for a group: outputs are the ends of the
// failed review members' chats as they read now, by step index. Each is
// judged as when its turn ended (Decide), then the group settles once
// more. Attempts are not counted.
func (r Run) RecheckedGroup(outputs map[int]string, p policy, now int64) Run {
	r = r.clone()
	r.Error = ""
	for _, i := range r.recheckMembers() {
		out, ok := outputs[i]
		if !ok {
			continue
		}
		word, _ := ParseResult(out)
		v := Decide(r.Steps[i].Kind, word)
		rec := &r.Records[i]
		rec.Output = tailBytes(out, MaxOutput)
		if word != "" {
			r = r.logged(now, i, "Checked again: "+r.Steps[i].Title+" ends with RESULT: "+word)
		} else {
			r = r.logged(now, i, "Checked again: "+r.Steps[i].Title+": "+v.Reason)
		}
		if v.Pass {
			rec.State, rec.Reason, rec.Rework, rec.Agent, rec.Holds = StepDone, "", false, "", 0
			continue
		}
		rec.Reason, rec.Rework = v.Reason, v.Rework
	}
	return r.settle(p, now)
}
