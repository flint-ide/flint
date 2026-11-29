package main

import (
	"cmp"
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/agenttask"
	"flint/internal/feature"
)

// resumingDriver is the fake agent that can also reopen a conversation
// (as.Resumer), recording each Resume and whether its context marked a
// reviewer; fork, when set, is the id the conversation comes back under.
type resumingDriver struct {
	*chatDriver
	rmu     sync.Mutex
	resumed []resumeCall
	fork    string
	// gate, when set, holds every Resume until it is closed.
	gate chan struct{}
}

type resumeCall struct {
	cwd, id  string
	reviewer bool
}

func (d *resumingDriver) Resume(ctx context.Context, cwd, sessionID string, _ as.Sink) (as.SessionInfo, error) {
	if d.gate != nil {
		<-d.gate
	}
	d.rmu.Lock()
	defer d.rmu.Unlock()
	d.resumed = append(d.resumed, resumeCall{cwd, sessionID, as.Reviewer(ctx)})
	return as.SessionInfo{ID: cmp.Or(d.fork, sessionID), Cwd: cwd, Model: "m"}, nil
}

func (d *resumingDriver) calls() []resumeCall {
	d.rmu.Lock()
	defer d.rmu.Unlock()
	return append([]resumeCall(nil), d.resumed...)
}

// resumable registers the agent "resumable" on the fixture's manager: its
// turns end at once.
func (f *stepFixture) resumable() *resumingDriver {
	d := &resumingDriver{chatDriver: newChatDriver()}
	f.app.agentMgr.Register("resumable", d)
	return d
}

// idle waits until the chat's turn is over.
func (f *stepFixture) idle(id string) {
	f.t.Helper()
	for i := 0; i < 500 && f.app.agents.Busy(id); i++ {
		time.Sleep(5 * time.Millisecond)
	}
}

func TestContinueStepChatResumesAndSendsFromFlint(t *testing.T) {
	f := newStepFixture(t)
	d := f.resumable()
	id, err := f.h.ContinueStepChat(context.Background(), f.task.ID, "resumable", "s-1", "Flint restarted: continue", feature.StepChatOptions{})
	if err != nil || id != "s-1" {
		t.Fatalf("ContinueStepChat = %q, %v", id, err)
	}
	if got := d.calls(); len(got) != 1 || got[0] != (resumeCall{f.task.Worktree, "s-1", false}) {
		t.Fatalf("resumed %+v", got)
	}
	if n, ok := f.app.orch.Get(id); !ok || n.Cwd != f.task.Worktree {
		t.Errorf("node %+v, %v", n, ok)
	}
	msgs := f.rec.announced(id)
	if len(msgs) != 1 || msgs[0].Origin == nil || *msgs[0].Origin != stepOrigin || msgs[0].Text != "Flint restarted: continue" {
		t.Fatalf("messages %+v", msgs)
	}
	if got := d.waitPrompts(t, id, 1); got[0] != "Flint restarted: continue" {
		t.Errorf("prompts %q", got)
	}
	f.mu.Lock()
	if len(f.opened) != 1 || f.opened[0].Info.ID != id || f.opened[0].TaskID != f.task.ID || !f.opened[0].Background {
		t.Errorf("chat:opened %+v", f.opened)
	}
	f.mu.Unlock()
	if live := f.app.tasks.State(f.task.ID, ""); live.State != agenttask.Working && live.State != agenttask.Finished {
		t.Errorf("the task is %s", live.State)
	}

	// The registry has it now: a second continuation only sends.
	f.idle(id)
	if again, err := f.h.ContinueStepChat(context.Background(), f.task.ID, "resumable", id, "again", feature.StepChatOptions{}); err != nil || again != id {
		t.Fatalf("second ContinueStepChat = %q, %v", again, err)
	}
	if len(d.calls()) != 1 {
		t.Errorf("an open chat was resumed again: %+v", d.calls())
	}
	d.waitPrompts(t, id, 2)
}

func TestContinueStepChatForkedAndReviewer(t *testing.T) {
	f := newStepFixture(t)
	d := f.resumable()
	d.fork = "s-forked"
	id, err := f.h.ContinueStepChat(context.Background(), f.task.ID, "resumable", "s-2", "review on", feature.StepChatOptions{Reviewer: true})
	if err != nil || id != "s-forked" {
		t.Fatalf("ContinueStepChat = %q, %v", id, err)
	}
	if got := d.calls(); len(got) != 1 || !got[0].reviewer {
		t.Errorf("a reviewer's chat was not resumed as one: %+v", got)
	}
	// The fork is the live chat: registered, adopted by the window as a new
	// tab (the restored tab of s-2 stays as it was), bound to the task, and
	// its turns and usage counted for the conversation it continues.
	if _, ok := f.app.orch.Get("s-forked"); !ok {
		t.Error("the fork is not registered")
	}
	if _, ok := f.app.orch.Get("s-2"); ok {
		t.Error("the old id is registered")
	}
	f.mu.Lock()
	if len(f.opened) != 1 || f.opened[0].Info.ID != "s-forked" || f.opened[0].TaskID != f.task.ID {
		t.Errorf("chat:opened %+v", f.opened)
	}
	f.mu.Unlock()
	if u, ok := f.app.usageChats.get("s-forked"); !ok || u.chat != "s-2" || u.cwd != f.task.Worktree {
		t.Errorf("usage binding %+v, %v", u, ok)
	}
	if _, ok := f.app.usageChats.get("s-2"); ok {
		t.Error("the old id has a usage binding")
	}
	if live := f.app.tasks.State(f.task.ID, ""); live.State != agenttask.Working && live.State != agenttask.Finished {
		t.Errorf("the task is %s: the fork is not bound to it", live.State)
	}
}

func TestContinueStepChatRefusals(t *testing.T) {
	f := newStepFixture(t)
	d := f.resumable()
	ctx := context.Background()
	for _, tc := range []struct {
		name, task, agent, chat, prompt, want string
	}{
		{"no resume", f.task.ID, "", "s-1", "go", "cannot resume"},
		{"empty id", f.task.ID, "resumable", " ", "go", "no chat to continue"},
		{"control characters", f.task.ID, "resumable", "s\n1", "go", "invalid"},
		{"long id", f.task.ID, "resumable", strings.Repeat("a", maxStepChatID+1), "go", "invalid"},
		{"empty prompt", f.task.ID, "resumable", "s-1", " ", "needs a first message"},
		{"invalid task", "../x", "resumable", "s-1", "go", "invalid agent task id"},
		{"unknown task", agenttask.NewID(), "resumable", "s-1", "go", "no agent task"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := f.h.ContinueStepChat(ctx, tc.task, tc.agent, tc.chat, tc.prompt, feature.StepChatOptions{})
			if err == nil || id != "" || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("ContinueStepChat = %q, %v; want an error with %q", id, err, tc.want)
			}
		})
	}
	t.Run("untrusted worktree", func(t *testing.T) {
		if err := f.app.setTrust(f.task.Worktree, false); err != nil {
			t.Fatal(err)
		}
		id, err := f.h.ContinueStepChat(ctx, f.task.ID, "resumable", "s-1", "go", feature.StepChatOptions{})
		if err == nil || id != "" || !strings.Contains(err.Error(), "Restricted Mode") {
			t.Fatalf("ContinueStepChat = %q, %v", id, err)
		}
	})
	if got := d.calls(); len(got) != 0 {
		t.Errorf("a refused continuation reached the driver: %+v", got)
	}
	if all := f.app.orch.All(); len(all) != 0 {
		t.Errorf("a refused continuation opened chats: %+v", all)
	}
}

// A spent budget refuses the message of a chat that did reopen: the id
// comes with the error.
func TestContinueStepChatOverBudget(t *testing.T) {
	f := newStepFixture(t)
	d := f.resumable()
	first := f.start("plan")
	f.app.settings.Usage.PauseOverBudget = true
	f.app.settings.Usage.DailyBudgetTokens = 100
	f.app.openUsage()
	t.Cleanup(f.app.closeUsage)
	f.app.recordUsage(first, mustChat(t, f.app, first), &as.Usage{InputTokens: 90, OutputTokens: 20})

	id, err := f.h.ContinueStepChat(context.Background(), f.task.ID, "resumable", "s-3", "continue", feature.StepChatOptions{})
	if err == nil || !strings.Contains(err.Error(), "paused") || id != "s-3" {
		t.Fatalf("ContinueStepChat = %q, %v", id, err)
	}
	if len(d.got(id)) != 0 {
		t.Error("a refused message reached the agent")
	}
}

// The window reopening the chat (AgentChatAPI.Resume, resumeChat) while a
// step continues it: one session attaches to the conversation, and both
// get it, a fork's id included.
func TestContinueStepChatAndWindowResumeOnce(t *testing.T) {
	for _, fork := range []string{"", "s-forked"} {
		t.Run(cmp.Or(fork, "same id"), func(t *testing.T) {
			f := newStepFixture(t)
			d := f.resumable()
			d.fork, d.gate = fork, make(chan struct{})
			var wg sync.WaitGroup
			var stepID, windowID string
			var stepErr, windowErr error
			wg.Add(2)
			go func() {
				defer wg.Done()
				stepID, stepErr = f.h.ContinueStepChat(context.Background(), f.task.ID, "resumable", "s-4", "continue", feature.StepChatOptions{})
			}()
			go func() {
				defer wg.Done()
				var info as.SessionInfo
				info, windowErr = f.app.resumeChat(context.Background(), "resumable", f.task.Worktree, "s-4", "")
				windowID = info.ID
			}()
			time.Sleep(20 * time.Millisecond) // both are reopening
			close(d.gate)
			wg.Wait()
			want := cmp.Or(fork, "s-4")
			if stepErr != nil || windowErr != nil || stepID != want || windowID != want {
				t.Fatalf("step %q %v, window %q %v; want %q", stepID, stepErr, windowID, windowErr, want)
			}
			if got := d.calls(); len(got) != 1 {
				t.Errorf("the conversation was reopened %d times: %+v", len(got), got)
			}
			if all := f.app.orch.All(); len(all) != 1 {
				t.Errorf("chats %+v", all)
			}
			// Once the chat ended, reopening it opens it again.
			f.idle(want)
			if err := f.app.stopChatTree(want); err != nil {
				t.Fatal(err)
			}
			if _, err := f.app.resumeChat(context.Background(), "resumable", f.task.Worktree, "s-4", ""); err != nil {
				t.Fatal(err)
			}
			if got := d.calls(); len(got) != 2 {
				t.Errorf("an ended chat was not reopened: %+v", got)
			}
		})
	}
}
