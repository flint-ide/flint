package workflows

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"gioui.org/layout"
	"gioui.org/op"

	fw "flint/internal/features/workflows"
	"flint/nativeui/agents"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/settings"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
	"flint/nativeui/workflows/cards"
)

// Coordinate with Agent… (features/workflows/Dialogs.tsx CoordinateDialog,
// store.ts openCoordinateDialog, coordinateWithAgent): a goal and an agent;
// the prompt Go builds goes into a chat draft with that agent (nothing is
// sent for the user). When the workflow tools are off, the dialog says
// what to switch on.

// MaxGoal is Go's MaxGoal.
const MaxGoal = 2000

// GoalProblem is why a goal can't be sent ("" when it can; goalProblem).
func GoalProblem(goal string) string {
	switch {
	case strings.TrimSpace(goal) == "":
		return "Say what the goal is."
	case utf8.RuneCountInString(goal) > MaxGoal:
		return fmt.Sprintf("At most %d characters.", MaxGoal)
	}
	return ""
}

var restrictedError = regexp.MustCompile(`(?i)Restricted Mode|not trusted`)

// IsRestrictedError: Go refuses a folder in Restricted Mode; the dialog then
// offers Trust Folder… (isRestrictedError).
func IsRestrictedError(msg string) bool { return restrictedError.MatchString(msg) }

// The dialog's texts (COORDINATE_TOOL_OFF, COORDINATE_EXPLAIN).
const (
	CoordinateToolOff = "The prompt is in the chat draft, but the agent can only start and steer runs after you switch on \"Run and steer workflows\" in Settings ▸ Agent Context ▸ Actions (and \"Share Flint's context with agents\")."
	CoordinateExplain = "An agent starts and watches workflow runs for this goal. It asks you before each action and cannot approve for you. To let it hand out project items too, switch on \"Delegate project items\" in Settings ▸ Agent Context."
)

type coordinateForm struct {
	form
	goal     controls.TextArea
	agent    controls.Select
	trust    controls.Button
	settings controls.Button
	choices  agents.AgentChoices
	toolOff  bool
}

// OpenCoordinateDialog is Coordinate with Agent…: a goal and the agent, for
// the active folder, in the panel.
func (a *Area) OpenCoordinateDialog() {
	dir := a.s.ActiveRoot()
	if dir == "" {
		a.s.Toast("Open a folder first: the agent coordinates the workflows of the active folder", shell.ToastError)
		return
	}
	a.s.ShowPanel(PanelID)
	f := &coordinateForm{}
	// Read again: agent definitions are files that change while Flint runs.
	shell.Go(a.s, func() (agents.AgentChoices, error) { return a.b.AgentChoices(), nil },
		func(c agents.AgentChoices, _ error) { f.choices = c })
	a.openDialog("coordinate", shell.Modal{Title: "Coordinate with Agent", Width: 560, Content: func(gtx C) D { return a.coordinateForm(gtx, f, dir) }})
}

func (a *Area) coordinateForm(gtx C, f *coordinateForm, dir string) D {
	u := a.u
	if f.toolOff {
		if f.settings.Clicked() {
			a.openAgentContextSettings()
		}
		if f.cancel.Clicked() {
			a.CloseDialog()
		}
		return cards.Column(gtx, 10, func(gtx C) D { return u.Wrapped(gtx, CoordinateToolOff, "--warn", 12) },
			func(gtx C) D {
				return layout.Inset{Top: 6}.Layout(gtx, func(gtx C) D {
					return cards.Row(gtx, 6,
						func(gtx C) D {
							return f.cancel.Layout(gtx, u.K, controls.ButtonProps{Label: "Close", Variant: controls.Plain, Size: controls.SM})
						},
						func(gtx C) D {
							return f.settings.Layout(gtx, u.K, controls.ButtonProps{Label: "Open Agent Context Settings", Variant: controls.Primary, Size: controls.SM})
						})
				})
			})
	}
	if !f.focused {
		f.focused = true
		f.goal.Focus(gtx)
		gtx.Execute(op.InvalidateCmd{}) // the focus applies on the next frame
	}
	if f.goal.Changed() {
		f.err = ""
	}
	chosen := f.agent.Value
	if chosen == "" {
		chosen = f.choices.Fallback()
	}
	goal := f.goal.Text()
	ready := !f.busy && GoalProblem(goal) == "" && chosen != ""
	submit := func() {
		if !ready {
			return
		}
		f.busy = true
		a.CoordinateWithAgent(dir, goal, chosen, func(err string, toolOff bool) {
			f.busy = false
			f.err, f.toolOff = err, toolOff
		})
	}
	if _, ok := f.goal.Submitted(); ok {
		submit()
	}
	if f.trust.Clicked() {
		a.TrustFolder(dir, func() { f.err = "" })
	}
	n := utf8.RuneCountInString(goal)
	countColor := "--fg-muted"
	if n > MaxGoal {
		countColor = "--danger"
	}
	ws := []layout.Widget{
		func(gtx C) D {
			return f.goal.Layout(gtx, u.K, controls.TextAreaProps{Size: controls.MD, Label: "Goal", SubmitOnMod: true,
				Placeholder: "What should be built or changed? The agent starts the workflow runs for it."})
		},
		func(gtx C) D { return u.Text(gtx, strconv.Itoa(n)+" / "+strconv.Itoa(MaxGoal), countColor, 12) },
		func(gtx C) D {
			if len(f.choices.Agents) == 0 {
				return u.Field(gtx, "Agent", help(u, "No agent installed (claude, codex or a custom agent in Settings ▸ Agents)"), "")
			}
			return u.Field(gtx, "Agent", func(gtx C) D {
				f.agent.Value = chosen
				return f.agent.Layout(gtx, u.K, controls.SelectProps{Options: f.choices.Options(chosen), Block: true, Size: controls.SM})
			}, "")
		},
		help(u, CoordinateExplain+" You read the prompt in a chat draft and send it yourself."),
	}
	if IsRestrictedError(f.err) {
		ws = append(ws, func(gtx C) D {
			return cards.Row(gtx, 6,
				func(gtx C) D {
					return u.Wrapped(gtx, "This folder is in Restricted Mode: agents get no workflow tools there.", "--danger", 12)
				},
				func(gtx C) D {
					return f.trust.Layout(gtx, u.K, controls.ButtonProps{Label: "Trust Folder…", Variant: controls.Link, Size: controls.SM})
				})
		})
	} else {
		ws = append(ws, errLine(u, f.err))
	}
	label := "Put Prompt in Chat"
	if f.busy {
		label = "Preparing…"
	}
	ws = append(ws, func(gtx C) D {
		d, ok := f.actions(gtx, u, label, !ready, a.CloseDialog)
		if ok {
			submit()
		}
		return d
	})
	return cards.Column(gtx, 10, ws...)
}

// CoordinateWithAgent asks Go for the coordinator prompt and puts it into
// a chat draft with the agent: the user reads it and sends it. done gets
// the error to show ("" on success) and whether the workflow tools are off
// (then the dialog stays open to say what to switch on); on success with
// the tools on, the dialog closes.
func (a *Area) CoordinateWithAgent(dir, goal, agent string, done func(err string, toolOff bool)) {
	shell.Go(a.s, func() (fw.CoordinatePrompt, error) { return a.b.CoordinatePrompt(dir, strings.TrimSpace(goal)) },
		func(p fw.CoordinatePrompt, err error) {
			if err != nil {
				done(err.Error(), false)
				return
			}
			root := shell.RootOf(a.s.Workspace().Roots, dir)
			if root == "" {
				root = dir
			}
			none := "No chat with " + agent + " could be opened."
			if !a.s.Bus.Publish(agentreq.AskRequest{Prompt: p.Prompt, Root: root, Agent: agent, Done: func(id string) {
				if id == "" {
					done(none, false)
					return
				}
				if p.ToolOn && a.Dialog() == "coordinate" {
					a.CloseDialog()
				}
				done("", !p.ToolOn)
			}}) {
				done(none, false)
			}
		})
}

// openAgentContextSettings opens Settings ▸ Agent Context, where the
// workflow tools are switched on.
func (a *Area) openAgentContextSettings() {
	a.CloseDialog()
	a.s.Bus.Publish(settings.OpenRequest{Page: "agentContext"})
}
