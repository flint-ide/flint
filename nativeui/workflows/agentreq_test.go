package workflows

import (
	"testing"

	"flint/nativeui/agents/agentreq"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestOpenTaskIsAnAgentRequest(t *testing.T) {
	s, h := shelltest.New(t, false)
	var opens []agentreq.OpenTaskRequest
	var a *Area
	h.Do(func() {
		a = Install(s, &fake{})
		// No agents area: the Agent Tasks panel at least.
		a.OpenTask("t0")
	})
	shell.Subscribe(s.Bus, func(r agentreq.OpenTaskRequest) { opens = append(opens, r) })
	h.Do(func() { a.OpenTask("t1") })
	h.Eventually(t, func() bool { return len(opens) == 1 })
	if opens[0] != (agentreq.OpenTaskRequest{ID: "t1", Missing: TaskGone}) {
		t.Errorf("%+v", opens[0])
	}
	h.Do(func() {
		a.ShowTaskChanges("t1")
		if len(opens) != 1 {
			t.Error("Show changes opened the task", opens)
		}
	})
}
