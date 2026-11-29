package workflows

import (
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"flint/internal/agenttask"
	"flint/internal/feature"
	"flint/internal/feature/featuretest"
)

// Restarting an engine over stored runs with workflows.resumeInterrupted on
// (the default): a running agent or review step continues its own chat.

// atStep takes a feature run (plan, implement, review, approve) to step i
// running in its chat, and returns the run's id and that chat.
func (f *fixture) atStep(i int) (string, string) {
	f.t.Helper()
	v := f.start("feature")
	f.finishFirst(v.ID, "RESULT: DONE")
	for k := 1; k < i; k++ {
		f.finishChat(v.ID, k, "RESULT: DONE")
	}
	return v.ID, f.chatOf(v.ID, i)
}

// waitLog waits until the run's log has a line containing text.
func (f *fixture) waitLog(id, text string) Run {
	f.t.Helper()
	return f.waitFor(id, "the log line "+text, func(r Run) bool {
		return slices.ContainsFunc(r.Log, func(l LogEntry) bool { return strings.Contains(l.Text, text) })
	})
}

// modify changes the stored run id by fn, outside any transition (a test's
// set-up).
func (f *fixture) modify(id string, fn func(Run) Run) {
	f.t.Helper()
	if _, err := f.e.change(id, func(r Run) (Run, error) { return fn(r.clone()), nil }); err != nil {
		f.t.Fatal(err)
	}
}

func TestRestartContinuesAnAgentStep(t *testing.T) {
	f := newFixture(t)
	id, chat := f.atStep(1)
	before := len(f.h.StepChats())
	f.restart()

	r := f.waitLog(id, continuedText)
	calls := f.h.ContinuedChats()
	if len(calls) != 1 {
		t.Fatalf("continued %+v", calls)
	}
	want := featuretest.StepChat{Task: r.Task, Agent: "claude", Chat: chat, Prompt: continueMessage(r, 1)}
	if calls[0] != want {
		t.Errorf("call %+v, want %+v", calls[0], want)
	}
	if !strings.Contains(calls[0].Prompt, "Flint restarted") || !strings.Contains(calls[0].Prompt, "RESULT: DONE") {
		t.Errorf("message %q", calls[0].Prompt)
	}
	if rec := r.Records[1]; rec.State != StepRunning || rec.Attempts != 1 || rec.Restarts != 1 || rec.Chat != chat || r.State != StateRunning {
		t.Errorf("run %s record %+v", r.State, rec)
	}
	if !slices.ContainsFunc(r.Log, func(l LogEntry) bool { return l.Text == continuingText }) {
		t.Errorf("no launch line: %+v", r.Log)
	}

	r = f.finishChat(id, 1, "Picked up the change.\nRESULT: DONE")
	if r.Records[1].State != StepDone || r.Records[1].Attempts != 1 {
		t.Errorf("record after the continued turn %+v", r.Records[1])
	}
	f.chatOf(id, 2) // the review starts in a new chat
	if got := f.h.StepChats(); len(got) != before+1 || !got[len(got)-1].Reviewer {
		t.Errorf("step chats %+v (before %d)", got, before)
	}
}

func TestRestartContinuesAReviewStep(t *testing.T) {
	f := newFixture(t)
	id, chat := f.atStep(2)
	f.restart()
	f.waitLog(id, continuedText)
	calls := f.h.ContinuedChats()
	if len(calls) != 1 || !calls[0].Reviewer || calls[0].Chat != chat || !strings.Contains(calls[0].Prompt, "RESULT: PASS") {
		t.Fatalf("continued %+v", calls)
	}
	// FAIL sends the work back as usual; the restart counted no attempt.
	r := f.finishChat(id, 2, "Missing a test.\nRESULT: FAIL")
	if r.Current != 1 || r.Records[2].Attempts != 1 || !strings.Contains(r.Feedback, "Missing a test.") {
		t.Errorf("current %d review %+v feedback %q", r.Current, r.Records[2], r.Feedback)
	}
}

func TestRestartContinuesAForkedChat(t *testing.T) {
	f := newFixture(t)
	id, chat := f.atStep(1)
	f.h.SetContinueChat("chat-forked")
	f.restart()
	r := f.waitLog(id, continuedText)
	if r.Records[1].Chat != "chat-forked" {
		t.Errorf("record chat %q, want the fork", r.Records[1].Chat)
	}
	if calls := f.h.ContinuedChats(); len(calls) != 1 || calls[0].Chat != chat {
		t.Errorf("continued %+v", calls)
	}
	if err := f.api.Stop(id); err != nil {
		t.Fatal(err)
	}
	if got := f.h.Stopped(); !slices.Contains(got, "chat-forked") {
		t.Errorf("stopped %v", got)
	}
}

func TestRestartCannotContinue(t *testing.T) {
	f := newFixture(t)
	id, _ := f.atStep(1)
	f.h.SetContinueError(errors.New("this agent cannot resume earlier conversations"))
	f.restart()
	r := f.waitFor(id, "the failure", func(r Run) bool { return r.State == StateFailed })
	want := "Could not continue the step's chat after the restart (this agent cannot resume earlier conversations): Retry takes it again"
	if r.Error != want || r.Log[len(r.Log)-1].Text != want {
		t.Errorf("error %q, log %+v", r.Error, r.Log[len(r.Log)-1])
	}
	if rec := r.Records[1]; rec.State != StepFailed || rec.Attempts != 1 {
		t.Errorf("record %+v", rec)
	}
	if saved := f.savedRuns(); saved[len(saved)-1].Error != want {
		t.Errorf("not saved: %q", saved[len(saved)-1].Error)
	}
	// Retry starts a new chat: the second attempt.
	f.h.SetContinueError(nil)
	before := len(f.h.StepChats())
	if err := f.api.Retry(id); err != nil {
		t.Fatal(err)
	}
	f.chatOf(id, 1)
	r, _ = f.e.get(id)
	if r.Records[1].Attempts != 2 || r.Records[1].Restarts != 0 || len(f.h.StepChats()) != before+1 {
		t.Errorf("after Retry %+v", r.Records[1])
	}
}

// A continue the usage budget or the agent's usage limit refuses holds the
// run, as a refused start does: the step is not failed, no attempt is
// counted, and Resume (Continue anyway) takes the step again.
func TestRestartContinueRefusedByALimit(t *testing.T) {
	cases := []struct {
		name, err, kind string
	}{
		{"budget", "paused: today's budget of 100 tokens is spent (120). Choose Continue anyway or raise it", LimitBudget},
		{"agent's limit", "Claude AI usage limit reached", LimitAgent},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id, _ := f.atStep(1)
			f.h.SetContinueError(errors.New(c.err))
			f.restart()
			r := f.waitFor(id, "the hold", func(r Run) bool { return r.Hold != nil })
			if r.State != StatePaused || r.Hold.Kind != c.kind || r.Error != "" {
				t.Errorf("state %s hold %+v error %q", r.State, r.Hold, r.Error)
			}
			if rec := r.Records[1]; rec.State != StepPending || rec.Attempts != 0 || rec.Holds != 1 {
				t.Errorf("record %+v", rec)
			}
			if slices.ContainsFunc(r.Log, func(l LogEntry) bool { return strings.Contains(l.Text, "Could not continue") }) {
				t.Errorf("failed instead of held: %+v", r.Log)
			}
			f.h.SetContinueError(nil)
			before := len(f.h.StepChats())
			if err := f.api.Resume(id); err != nil {
				t.Fatal(err)
			}
			f.chatOf(id, 1)
			r, _ = f.e.get(id)
			if r.Records[1].Attempts != 1 || len(f.h.StepChats()) != before+1 {
				t.Errorf("after Resume %+v", r.Records[1])
			}
		})
	}
}

func TestRestartContinuedTurnFails(t *testing.T) {
	f := newFixture(t)
	id, _ := f.atStep(1)
	f.restart()
	f.waitLog(id, continuedText)
	r := f.endChat(id, 1, feature.ChatResult{State: agenttask.Failed, Error: "no conversation found with session ID"}, "")
	if r.State != StateFailed || r.Error != reasonNotContinued+"no conversation found with session ID" || r.Records[1].Attempts != 1 {
		t.Errorf("state %s error %q record %+v", r.State, r.Error, r.Records[1])
	}
}

// Runs that were not running a step, or that the user had paused, are
// left as they were: no chat is continued and nothing starts.
func TestRestartLeavesPausedRunsAlone(t *testing.T) {
	cases := []struct {
		name string
		set  func(f *fixture) string
	}{
		{"paused by the user", func(f *fixture) string {
			id, _ := f.atStep(1)
			if err := f.api.Pause(id); err != nil {
				f.t.Fatal(err)
			}
			f.finishChat(id, 1, "RESULT: DONE") // passes, then pauses before the review
			f.waitFor(id, "paused", func(r Run) bool { return r.State == StatePaused })
			return id
		}},
		{"held by a limit", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.modify(id, func(r Run) Run { return r.Held(LimitAgent, "usage limit reached", 0, f.clock.Load()) })
			return id
		}},
		{"waiting at a gate", func(f *fixture) string {
			id, _ := f.atStep(2)
			f.finishChat(id, 2, "RESULT: PASS")
			f.waitFor(id, "the gate", func(r Run) bool { return r.State == StateWaiting })
			return id
		}},
		{"failed", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.finishChat(id, 1, "RESULT: BLOCKED")
			return id
		}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id := c.set(f)
			before, _ := f.e.get(id)
			chats := len(f.h.StepChats())
			f.restart()
			f.e.wg.Wait()
			after, _ := f.e.get(id)
			if !reflect.DeepEqual(after, before) {
				t.Errorf("the run changed:\n got %+v\nwant %+v", after, before)
			}
			if calls := f.h.ContinuedChats(); len(calls) != 0 {
				t.Errorf("continued %+v", calls)
			}
			if len(f.h.StepChats()) != chats {
				t.Error("a step started at launch")
			}
		})
	}
}

// A step that is not continued fails as before a restart, with the reason.
func TestRestartFailsWhatItDoesNotContinue(t *testing.T) {
	cases := []struct {
		name   string
		set    func(f *fixture) string
		reason string
	}{
		{"a pause asked for", func(f *fixture) string {
			id, _ := f.atStep(1)
			if err := f.api.Pause(id); err != nil {
				f.t.Fatal(err)
			}
			return id
		}, reasonPauseAsked},
		{"a script step", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.modify(id, func(r Run) Run {
				r.Steps = slices.Clone(r.Steps)
				r.Steps[1].Kind, r.Steps[1].Run, r.Steps[1].Text = KindScript, "test", ""
				return r
			})
			return id
		}, interruptedText},
		{"restarted too often", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.modify(id, func(r Run) Run { r.Records[1].Restarts = maxRestarts; return r })
			return id
		}, reasonRestarts},
		{"the setting off", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.settings(base(func(s *Settings) { s.ResumeInterrupted = false }))
			return id
		}, interruptedText},
		{"the setting off and a pause asked for", func(f *fixture) string {
			id, _ := f.atStep(1)
			f.settings(base(func(s *Settings) { s.ResumeInterrupted = false }))
			if err := f.api.Pause(id); err != nil {
				f.t.Fatal(err)
			}
			return id
		}, interruptedText},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t)
			id := c.set(f)
			f.restart()
			f.e.wg.Wait()
			r, _ := f.e.get(id)
			if r.State != StateFailed || r.Error != c.reason || r.Records[1].State != StepFailed || r.Records[1].Attempts != 1 {
				t.Errorf("state %s error %q record %+v", r.State, r.Error, r.Records[1])
			}
			if calls := f.h.ContinuedChats(); len(calls) != 0 {
				t.Errorf("continued %+v", calls)
			}
		})
	}
}

// The first step, taken by its task's own chat: with that chat known it is
// continued and judged by the chat; without one its task still follows it.
func TestRestartFirstStep(t *testing.T) {
	f := newFixture(t)
	withChat := f.start("feature")
	f.taskChat(withChat.ID, "task-chat")
	without := f.start("bug-fix")
	f.restart()

	f.waitLog(withChat.ID, continuedText)
	if calls := f.h.ContinuedChats(); len(calls) != 1 || calls[0].Chat != "task-chat" || calls[0].Task != withChat.Task {
		t.Fatalf("continued %+v", calls)
	}
	r, _ := f.e.get(without.ID)
	if !byTask(r) || r.State != StateRunning {
		t.Fatalf("the first step without a chat: %s %+v", r.State, r.Records[0])
	}
	// The task reads "interrupted" after a restart: the continued step is
	// judged by its chat, not by that.
	f.h.UpdateAgentTask(withChat.Task, func(t *feature.AgentTask) { t.State = agenttask.Interrupted })
	f.e.kickTasks()
	r = f.finishChat(withChat.ID, 0, "RESULT: DONE")
	if r.Records[0].State != StepDone || r.Records[0].Attempts != 1 {
		t.Errorf("first step %s %+v", r.State, r.Records[0])
	}
	f.chatOf(withChat.ID, 1)
	f.finishFirst(without.ID, "RESULT: DONE")
}

// Each launch that continues a step counts it: Flint closing while the
// continued turn runs continues it again, up to maxRestarts.
func TestRestartCountsEachContinuation(t *testing.T) {
	f := newFixture(t)
	id, _ := f.atStep(1)
	for n := 1; n <= maxRestarts; n++ {
		f.restart()
		r := f.waitFor(id, "the continuation", func(r Run) bool {
			return r.Records[1].Restarts == n && len(f.h.ContinuedChats()) == n
		})
		if r.State != StateRunning || r.Records[1].Attempts != 1 {
			t.Fatalf("restart %d: %s %+v", n, r.State, r.Records[1])
		}
	}
	f.restart()
	f.e.wg.Wait()
	r, _ := f.e.get(id)
	if r.State != StateFailed || r.Error != reasonRestarts || len(f.h.ContinuedChats()) != maxRestarts {
		t.Errorf("past the bound: %s %q", r.State, r.Error)
	}
}
