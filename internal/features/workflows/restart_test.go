package workflows

import (
	"reflect"
	"strings"
	"testing"
)

// The pure part of continuing a step after a restart (run.go).

// atCode is a run whose second step (an agent step) runs with chat "c1".
func atCode(t *testing.T) Run {
	t.Helper()
	r := start(t, newTestRun(), 1).Passed("ok", 2)
	return start(t, r, 3).WithChat("c1")
}

func TestContinuable(t *testing.T) {
	paused := func(r Run) Run { p, _ := r.Pause(4); return p }
	stopped := func(r Run) Run { s, _ := r.Stop("", 4); return s }
	cases := []struct {
		name   string
		run    func(*testing.T) Run
		ok     bool
		reason string
	}{
		{"agent step with a chat", atCode, true, ""},
		{"review step with a chat", func(t *testing.T) Run { return atReview(t).WithChat("c1") }, true, ""},
		{"first step with a chat", func(t *testing.T) Run { return start(t, newTestRun(), 1).WithChat("c1") }, true, ""},
		{"no chat", func(t *testing.T) Run { return start(t, newTestRun(), 1) }, false, ""},
		{"a pause asked for", func(t *testing.T) Run { return paused(atCode(t)) }, false, reasonPauseAsked},
		{"paused between steps", func(t *testing.T) Run { return paused(newTestRun()) }, false, ""},
		{"held by a limit", func(t *testing.T) Run { return atCode(t).Held(LimitAgent, "limit", 0, 4) }, false, ""},
		{"failed", func(t *testing.T) Run { return atCode(t).Failed("x", "", false, 3, 4) }, false, ""},
		{"stopped", func(t *testing.T) Run { return stopped(atCode(t)) }, false, ""},
		{"waiting at a gate", func(t *testing.T) Run {
			r := atReview(t).Passed("RESULT: PASS", 4)
			return r.Started(5)
		}, false, ""},
		{"a script", func(t *testing.T) Run {
			r := atCode(t).Passed("ok", 4)
			return start(t, r, 5).WithChat("c1")
		}, false, ""},
		{"restarted too often", func(t *testing.T) Run {
			r := atCode(t)
			for range maxRestarts {
				r = r.Continuing(4)
			}
			return r
		}, false, reasonRestarts},
		{"restarted below the bound", func(t *testing.T) Run {
			r := atCode(t)
			for range maxRestarts - 1 {
				r = r.Continuing(4)
			}
			return r
		}, true, ""},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok, reason := c.run(t).Continuable()
			if ok != c.ok || reason != c.reason {
				t.Errorf("Continuable = %v, %q; want %v, %q", ok, reason, c.ok, c.reason)
			}
		})
	}
}

func TestContinuableGroup(t *testing.T) {
	steps := []Step{
		{ID: "code", Title: "Code", Kind: KindAgent},
		{ID: "a", Title: "A", Kind: KindReview, Parallel: "checks"},
		{ID: "b", Title: "B", Kind: KindReview, Parallel: "checks"},
	}
	r := NewRun("r1", "wf", steps, "x", "claude", "/repo", 1)
	r = start(t, r, 1).Passed("ok", 2)
	r = r.Started(3)
	r = r.withChat(1, "c1").withChat(2, "c2")
	if ok, reason := r.Continuable(); ok || reason != "" {
		t.Errorf("a group is continuable: %v %q", ok, reason)
	}
}

func TestContinuing(t *testing.T) {
	r := atCode(t)
	c := r.Continuing(10)
	rec := c.Records[1]
	if rec.State != StepRunning || rec.Attempts != 1 || rec.Restarts != 1 || rec.Chat != "c1" {
		t.Errorf("record %+v", rec)
	}
	if c.Exec != r.Exec+1 || c.State != StateRunning || c.Current != 1 {
		t.Errorf("run exec %d state %s current %d", c.Exec, c.State, c.Current)
	}
	if last := c.Log[len(c.Log)-1]; last.Text != continuingText || last.Step != "code" || len(c.Log) != len(r.Log)+1 {
		t.Errorf("log %+v", c.Log)
	}
	if _, ok := c.Next(); ok {
		t.Error("a continued step is offered as a new start")
	}
	// A first step taken by its task is followed by its chat once continued.
	first := start(t, newTestRun(), 1).WithChat("c0")
	if !byTask(first) || byTask(first.Continuing(2)) {
		t.Error("a continued first step is still followed by its task")
	}
	// A new attempt starts its restarts at 0.
	failed := c.Failed("x", "", false, 3, 11)
	again, err := failed.Retry(12)
	if err != nil {
		t.Fatal(err)
	}
	if rec := again.Started(13).Records[1]; rec.Restarts != 0 || rec.Attempts != 2 {
		t.Errorf("a new attempt: %+v", rec)
	}
}

func TestContinueFailed(t *testing.T) {
	r := atCode(t).Continuing(10)
	f := r.ContinueFailed("this agent cannot resume\nearlier conversations", 11)
	if f.State != StateFailed || f.Records[1].State != StepFailed || f.Records[1].Attempts != 1 {
		t.Errorf("run %s record %+v", f.State, f.Records[1])
	}
	want := "Could not continue the step's chat after the restart (this agent cannot resume earlier conversations): Retry takes it again"
	if f.Error != want || f.Log[len(f.Log)-1].Text != want {
		t.Errorf("error %q", f.Error)
	}
	if long := r.ContinueFailed(strings.Repeat("x", 5000), 11); len(long.Error) > maxContinueReason+200 {
		t.Errorf("the reason is not bounded: %d bytes", len(long.Error))
	}
	if again, err := f.Retry(12); err != nil || again.State != StateRunning {
		t.Errorf("Retry after ContinueFailed: %v", err)
	}
	// A run that moved on is left alone.
	done := atCode(t).Passed("ok", 4)
	if got := done.ContinueFailed("x", 5); !reflect.DeepEqual(got, done) {
		t.Error("ContinueFailed changed a run whose step does not run")
	}
}

func TestInterruptedKeepsItsText(t *testing.T) {
	r := atCode(t).Interrupted(5)
	if r.Error != "Flint quit while this step was running: Retry takes it again" {
		t.Errorf("error %q", r.Error)
	}
}

func TestContinueMessage(t *testing.T) {
	r := atReview(t)
	if got := continueMessage(r, 3); !strings.HasPrefix(got, continueText+"\n") || !strings.HasSuffix(got, resultRule(KindReview)) || !strings.Contains(got, "RESULT: PASS") {
		t.Errorf("review message %q", got)
	}
	if got := continueMessage(r, 1); !strings.Contains(got, "RESULT: DONE") || strings.Contains(got, "PASS") {
		t.Errorf("agent message %q", got)
	}
	// The step's prompt says the same rule.
	if !strings.Contains(stepPrompt(r, 3, true), resultRule(KindReview)) {
		t.Error("the review prompt and the continue message differ")
	}
	if continueMessage(r, -1) != "" || continueMessage(r, 99) != "" {
		t.Error("a message for no step")
	}
}

func TestValidRestarts(t *testing.T) {
	for n, ok := range map[int]bool{0: true, 1: true, maxRestarts: true, maxRestarts + 1: false, -1: false} {
		if err := validRecord(Record{State: StepRunning, Restarts: n}); (err == nil) != ok {
			t.Errorf("restarts %d: %v", n, err)
		}
	}
}
