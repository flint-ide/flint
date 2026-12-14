package projects

import (
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"

	fp "flint/internal/features/projects"
	"flint/nativeui/agents"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

type planFake struct {
	*fake
	mu     sync.Mutex
	goals  []string
	toolOn bool
	err    error
}

func (f *planFake) AgentChoices() agents.AgentChoices {
	return agents.AgentChoices{Agents: []string{"claude", "codex"}, Preferred: "codex"}
}

func (f *planFake) PlanPrompt(folder, goal string) (fp.PlanPrompt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.goals = append(f.goals, folder+": "+goal)
	return fp.PlanPrompt{Prompt: "split " + goal, ToolOn: f.toolOn}, f.err
}

// Plan with Agent…: the goal typed in the dialog, ⌘↵, the prompt in a
// chat draft of the chosen agent; the dialog closes.
func TestPlanWithAgent(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &planFake{fake: &fake{project: sampleProject()}}
	var asks []agentreq.AskRequest
	chat := "c1"
	shell.Subscribe(s.Bus, func(r agentreq.AskRequest) {
		asks = append(asks, r)
		r.Done(chat)
	})
	var a *Area
	var r input.Router
	h.Do(func() {
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		a = Install(s, f)
	})
	h.Do(func() {
		a.OpenPlan("", "panel")
		if a.Dialog() != "" || !slices.Contains(s.Toasts(), "Open or create a project first: Open Project… or New Project…") {
			t.Errorf("no project: %q %q", a.Dialog(), s.Toasts())
		}
	})
	h.Do(func() {
		if !s.Commands.Run("projects.plan") {
			t.Fatal("projects.plan did not run")
		}
	})
	h.Eventually(t, func() bool { return a.Dialog() == "plan" })
	h.Do(func() {
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r) // the goal has the focus
		r.Queue(key.EditEvent{Text: "Add rate limits"})
		settingstest.Frame(s, &r)
	})
	// ⌘↵ until it is sent (the agents are read off the UI goroutine first).
	h.Eventually(t, func() bool {
		// cond runs on the UI goroutine.
		r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShortcut, State: key.Press})
		settingstest.Frame(s, &r)
		settingstest.Frame(s, &r)
		return len(asks) == 1
	})
	h.Eventually(t, func() bool { return len(asks) == 1 })
	h.Eventually(t, func() bool { return a.Dialog() == "" })
	if q := asks[0]; q.Prompt != "split Add rate limits" || q.Agent != "codex" || q.Root != "/p" || q.Send {
		t.Errorf("%+v", q)
	}
	if !slices.Contains(s.Toasts(), PlanToolOff) {
		t.Errorf("toasts %q", s.Toasts())
	}

	// Refused (Restricted Mode), and no chat could be opened: the dialog
	// stays with the error.
	var errs []string
	f.err = errors.New("the project's folder is in Restricted Mode: trust it first")
	h.Do(func() { a.PlanWithAgent("/p", "x", "claude", func(e string) { errs = append(errs, e) }) })
	h.Eventually(t, func() bool { return len(errs) == 1 })
	f.err, chat = nil, ""
	h.Do(func() { a.PlanWithAgent("/p", "x", "claude", func(e string) { errs = append(errs, e) }) })
	h.Eventually(t, func() bool { return len(errs) == 2 })
	if !IsRestrictedError(errs[0]) || errs[1] != "No chat with claude could be opened." {
		t.Errorf("%q", errs)
	}
	if GoalProblem(" ") != "Say what the goal is." || GoalProblem(strings.Repeat("é", MaxGoal+1)) != "At most 2000 characters." || GoalProblem("x") != "" {
		t.Error("goal problems")
	}
}
