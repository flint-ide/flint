package workflows

import (
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/feature"
)

// After a restart a run across several repositories goes on in all of them
// or not at all: every repository's task must be found, its worktree there
// and the task still in the run's group.
func TestRestartChecksEveryRepository(t *testing.T) {
	type breakIt func(f *fixture, web string)
	cases := []struct {
		name string
		do   breakIt
		why  string
	}{
		{"a worktree gone", func(f *fixture, web string) {
			f.h.UpdateAgentTask(f.webTask, func(a *feature.AgentTask) { a.Stale = true })
		}, "the worktree of web ("},
		{"a task removed", func(f *fixture, web string) { f.h.RemoveAgentTask(f.webTask) }, "the agent task of web was removed"},
		{"out of the group", func(f *fixture, web string) {
			f.h.UpdateAgentTask(f.webTask, func(a *feature.AgentTask) { a.Joint = "" })
		}, "the agent task of web is no longer in the run's group"},
	}
	// States a stored run can be in: running a step in its chat, paused,
	// waiting at the gate, failed.
	states := []string{"running", "paused", "waiting", "failed"}
	for _, c := range cases {
		for _, state := range states {
			t.Run(c.name+"/"+state, func(t *testing.T) {
				f := newFixture(t)
				web := f.twoRepos()
				f.webTask = ""
				writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
				v := f.startMulti("multi", web)
				f.finishFirst(v.ID, "RESULT: DONE")
				f.chatOf(v.ID, 1)
				r, _ := f.e.get(v.ID)
				f.webTask = r.Repos[1].Task
				switch state {
				case "paused":
					f.modify(v.ID, func(r Run) Run { p, _ := r.Pause(f.clock.Load()); return p })
				case "waiting":
					f.modify(v.ID, func(r Run) Run { r.State = StateWaiting; r.Records[1].State = StepPending; return r })
				case "failed":
					f.modify(v.ID, func(r Run) Run { return r.Interrupted(f.clock.Load()) })
				}
				attempts := r.Records[1].Attempts
				continuedBefore := len(f.h.ContinuedChats())
				c.do(f, web)
				f.restart()
				got := f.waitFor(v.ID, "the run to fail", func(r Run) bool { return r.State == StateFailed && strings.Contains(r.Error, c.why) })
				if got.Records[1].Attempts != attempts {
					t.Errorf("attempts %d, want %d", got.Records[1].Attempts, attempts)
				}
				if !strings.Contains(got.Error, "cannot go on in all of its repositories") {
					t.Errorf("error %q", got.Error)
				}
				if len(f.h.ContinuedChats()) != continuedBefore {
					t.Errorf("a chat was continued: %+v", f.h.ContinuedChats())
				}
				if state == "running" && got.Records[1].State != StepFailed {
					t.Errorf("the running step is %s", got.Records[1].State)
				}
			})
		}
	}
}

func TestRestartWithEveryRepositoryContinues(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	f.finishFirst(v.ID, "RESULT: DONE")
	chat := f.chatOf(v.ID, 1)
	f.restart()
	r := f.waitLog(v.ID, continuedText)
	calls := f.h.ContinuedChats()
	if len(calls) != 1 || calls[0].Chat != chat || calls[0].Task != r.Task || calls[0].Alone || r.State != StateRunning {
		t.Errorf("continued %+v, run %s", calls, r.State)
	}
}

// A step in one repository is continued in that repository's worktree alone.
func TestRestartContinuesAStepInOneRepository(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	f.finishFirst(v.ID, "RESULT: DONE")
	f.finishChat(v.ID, 1, "RESULT: DONE")
	chat := f.chatOf(v.ID, 2)
	f.restart()
	r := f.waitLog(v.ID, continuedText)
	calls := f.h.ContinuedChats()
	if len(calls) != 1 || calls[0].Chat != chat || calls[0].Task != r.Repos[1].Task || !calls[0].Alone {
		t.Errorf("continued %+v", calls)
	}
}

func TestOverRunsAreNotCheckedAfterARestart(t *testing.T) {
	f := newFixture(t)
	web := f.twoRepos()
	writeFile(t, filepath.Join(ProjectDir(f.root), "multi.md"), multiWorkflow)
	v := f.startMulti("multi", web)
	r, _ := f.e.get(v.ID)
	if err := f.api.Stop(v.ID); err != nil {
		t.Fatal(err)
	}
	f.h.RemoveAgentTask(r.Repos[1].Task)
	f.restart()
	got, _ := f.e.get(v.ID)
	if got.State != StateStopped {
		t.Errorf("state %s: %s", got.State, got.Error)
	}
}
