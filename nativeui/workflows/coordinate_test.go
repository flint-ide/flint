package workflows

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"gioui.org/io/input"
	"gioui.org/io/key"

	fw "flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/settings"
	"flint/nativeui/settings/settingstest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func (f *fake) AgentChoices() agents.AgentChoices {
	return agents.AgentChoices{Agents: []string{"claude", "codex"}, DefaultAgent: "codex"}
}

func (f *fake) CoordinatePrompt(dir, goal string) (fw.CoordinatePrompt, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, "coordinate "+dir+" "+goal)
	return fw.CoordinatePrompt{Prompt: "coordinate: " + goal, ToolOn: !f.toolOff}, f.coordErr
}

// Coordinate with Agent…: typed, ⌘↵, the prompt in a chat draft of the
// chosen agent; with the workflow tools off the dialog says what to switch
// on and opens Settings ▸ Agent Context.
func TestCoordinateWithAgent(t *testing.T) {
	s, h := shelltest.New(t, false)
	f := &fake{}
	var asks []agentreq.AskRequest
	var opened []settings.OpenRequest
	shell.Subscribe(s.Bus, func(r agentreq.AskRequest) { asks = append(asks, r); r.Done("c1") })
	shell.Subscribe(s.Bus, func(r settings.OpenRequest) { opened = append(opened, r) })
	var a *Area
	var r input.Router
	h.Do(func() {
		a = Install(s, f)
		s.Commands.Run("workflows.coordinate")
		if a.Dialog() != "" || !slices.Contains(s.Toasts(), "Open a folder first: the agent coordinates the workflows of the active folder") {
			t.Errorf("no folder: %q %q", a.Dialog(), s.Toasts())
		}
		s.SetWorkspace(shell.Workspace{Roots: []string{"/w"}})
	})
	// typeGoal types the goal, then presses ⌘↵ until the n-th ask (the
	// agents are read off the UI goroutine first).
	typeGoal := func(goal string, n int) {
		h.Do(func() {
			settingstest.Frame(s, &r)
			settingstest.Frame(s, &r) // the goal has the focus
			r.Queue(key.EditEvent{Text: goal})
			settingstest.Frame(s, &r)
		})
		h.Eventually(t, func() bool {
			// cond runs on the UI goroutine.
			r.Queue(key.Event{Name: key.NameReturn, Modifiers: key.ModShortcut, State: key.Press})
			settingstest.Frame(s, &r)
			settingstest.Frame(s, &r)
			return len(asks) >= n
		})
	}
	h.Do(func() { s.Commands.Run("workflows.coordinate") })
	h.Eventually(t, func() bool { return a.Dialog() == "coordinate" })
	typeGoal("Ship the release", 1)
	h.Eventually(t, func() bool { return len(asks) == 1 && a.Dialog() == "" })
	if q := asks[0]; q.Prompt != "coordinate: Ship the release" || q.Agent != "codex" || q.Root != "/w" || q.Send {
		t.Errorf("%+v", q)
	}

	// The tools are off: the dialog stays and leads to the settings.
	f.mu.Lock()
	f.toolOff = true
	f.mu.Unlock()
	h.Do(func() { a.OpenCoordinateDialog() })
	typeGoal("Again", 2)
	h.Eventually(t, func() bool { return len(asks) == 2 })
	h.Do(func() {
		if a.Dialog() != "coordinate" {
			t.Errorf("dialog %q", a.Dialog())
		}
		a.openAgentContextSettings()
	})
	h.Eventually(t, func() bool { return len(opened) == 1 && a.Dialog() == "" })
	if opened[0].Page != "agentContext" {
		t.Errorf("%+v", opened)
	}

	// Refused: the error comes back for the dialog.
	f.mu.Lock()
	f.coordErr = errors.New("the folder /w is not trusted")
	f.mu.Unlock()
	var errs []string
	h.Do(func() { a.CoordinateWithAgent("/w", "x", "claude", func(e string, _ bool) { errs = append(errs, e) }) })
	h.Eventually(t, func() bool { return len(errs) == 1 })
	if !IsRestrictedError(errs[0]) || GoalProblem(strings.Repeat("x", MaxGoal+1)) == "" || GoalProblem("\n") != "Say what the goal is." {
		t.Errorf("%q", errs)
	}
}
