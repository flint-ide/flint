package projects

import (
	"testing"

	fp "flint/internal/features/projects"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestAskAboutProblemAndOpenTaskAreAgentRequests(t *testing.T) {
	s, h := shelltest.New(t, false)
	var asks []agentreq.AskRequest
	var opens []agentreq.OpenTaskRequest
	shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r) })
	shell.Subscribe(s.Bus, func(r agentreq.OpenTaskRequest) { opens = append(opens, r) })
	var a *Area
	p := sampleProject()
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		a = Install(s, &fake{project: p})
		a.AskAboutProblem(&p, p.Problems[0])
		a.OpenTask(fp.TaskView{ID: "t1"})
	})
	h.Eventually(t, func() bool { return len(asks) == 1 && len(opens) == 1 })
	r := asks[0]
	if r.Prompt != ProblemPrompt("Shop", "/p", p.Problems[0]) || len(r.Attachments) != 1 || r.Attachments[0].Path != "/p/items/bad.md" || r.Root != "/p" || r.Send {
		t.Errorf("%+v", r)
	}
	if opens[0].ID != "t1" {
		t.Errorf("%+v", opens[0])
	}
}
