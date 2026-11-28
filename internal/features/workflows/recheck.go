package workflows

import (
	"context"
	"errors"

	"flint/internal/textsafe"
)

// errChatNotOpen is the known limitation after a restart: an agent's chat
// (a custom ACP agent's, say) cannot be resumed, so there is nothing to read.
var errChatNotOpen = errors.New("The step's chat is not open any more (Flint was restarted): choose Retry to take the step again.")

// recheck is "Check again" for run id: it reads the end of the failed step's
// chat now and lets Run.Rechecked judge it. The chat is read without the
// engine's lock held, and the run must still be at the same start of the same
// step when the result is applied.
func (e *engine) recheck(id string) error {
	r, ok := e.get(id)
	if !ok {
		return errNoRun
	}
	if !r.Recheckable() {
		_, err := r.Rechecked("", 0, 0) // the reason
		return err
	}
	if r.grouped() {
		return e.recheckGroup(r)
	}
	chat := r.Records[r.Current].Chat
	out := e.host.ChatOutput(chat, outputLines)
	if out == "" { // the host knows no such chat: it was open before Flint restarted
		return errChatNotOpen
	}
	p, now := e.policy(), e.now()
	// No result line, but the agent's provider announced its limit: a pause
	// by the limit, as when the turn first ended (chatOutcome).
	tail := lastLines(out, limitLines)
	word, _ := ParseResult(out)
	limit := word == "" && LimitInOutput(tail) == LimitAgent
	// A step that must leave files passes only with them: they are checked
	// again too (the user may have asked the agent to write one).
	var kept []Artifact
	var missing error
	if step := r.Steps[r.Current]; !limit && Decide(step.Kind, word).Pass && len(step.Artifacts) > 0 {
		ctx, cancel := context.WithTimeout(e.baseCtx(), requestTimeout)
		var release func()
		kept, release, missing = e.checkArtifacts(ctx, r, r.Current)
		cancel()
		defer release() // after the change below recorded them
	}
	_, err := e.change(id, func(cur Run) (Run, error) {
		if cur.Recheckable() && (cur.Exec != r.Exec || cur.Current != r.Current || cur.Records[cur.Current].Chat != chat) {
			return cur, errors.New("the run moved on meanwhile: look at it again")
		}
		if limit && cur.Recheckable() {
			cur = cur.clone()
			cur.Records[cur.Current].Output = tailBytes(out, MaxOutput)
			return limited(cur.logged(now, cur.Current, "Checked again: the agent reached its usage limit"), LimitAgent, tail, p, now), nil
		}
		if missing != nil && cur.Recheckable() {
			cur = cur.clone()
			cur.Records[cur.Current].Output = tailBytes(out, MaxOutput)
			cur.Error = missing.Error()
			cur.Feedback = textsafe.Plain("The step ended without the files it must leave: " + missing.Error() + ".")
			return cur.logged(now, cur.Current, "Checked again: "+missing.Error()), nil
		}
		if kept != nil && cur.Recheckable() {
			cur = cur.withKept(cur.Current, kept)
		}
		return cur.Rechecked(out, p.maxAttempts, now)
	})
	return err
}

// recheckGroup is Check again for a group: the end of each failed review
// step's chat is read again, and the group settles once more.
func (e *engine) recheckGroup(r Run) error {
	outputs := map[int]string{}
	for _, i := range r.recheckMembers() {
		if out := e.host.ChatOutput(r.Records[i].Chat, outputLines); out != "" {
			outputs[i] = out
		}
	}
	if len(outputs) == 0 {
		return errChatNotOpen
	}
	p, now := e.policy(), e.now()
	_, err := e.change(r.ID, func(cur Run) (Run, error) {
		if !cur.Recheckable() || cur.Exec != r.Exec || cur.Current != r.Current {
			return cur, errors.New("the run moved on meanwhile: look at it again")
		}
		return cur.RecheckedGroup(outputs, p, now), nil
	})
	return err
}
