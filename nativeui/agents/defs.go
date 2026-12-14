package agents

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gioui.org/op"

	as "flint/internal/agentsession"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Agent definitions (store/agentDefs.ts, lib/agentDefs.ts,
// components/agent/AgentDefDialog.tsx): Markdown files that define an
// agent. Go has no change event, so they are read again whenever the area
// reads its agents (Start) and after New Agent Definition… made one.

// AgentDefinitions mirrors what the area uses of main's AgentDefinitions
// (AgentDefsAPI.List).
type AgentDefinitions struct {
	Agents   []DefinedAgent
	Problems []string
	// Ignored are the project folders in Restricted Mode whose definitions
	// were not loaded; PersonalDir holds the user's own definitions.
	Ignored     []IgnoredDefs
	PersonalDir string
}

// IgnoredDefs mirrors agentdefs.Ignored: a project's definition folder
// and how many files it holds.
type IgnoredDefs struct {
	Dir   string
	Count int
}

// ValidAgentName is Go's agentdefs.ValidName: lowercase letters, digits and
// dashes, starting with a letter, at most 32.
func ValidAgentName(name string) bool {
	return len(name) <= 32 && validAgentName.MatchString(name)
}

var validAgentName = regexp.MustCompile(`^[a-z][a-z0-9-]*$`)

// TrustedRoots are the trusted workspace folders, in order: where a
// repository definition can be created (trustedRoots).
func TrustedRoots(ws shell.Workspace) []string {
	var out []string
	for _, r := range ws.Roots {
		if ws.Trusted[r] {
			out = append(out, r)
		}
	}
	return out
}

// EngineOf is the program behind an agent name: a session's engine when it
// knows it, a defined agent's engine as a new conversation would resolve
// it, else the name itself (engineOf).
func EngineOf(name string, defs []DefinedAgent, sessionEngine string) string {
	if sessionEngine != "" {
		return sessionEngine
	}
	if d := definitionOf(name, defs); d != nil {
		if d.Engine != "" {
			return d.Engine
		}
		return d.ResolvedEngine
	}
	return name
}

// ProfileDetails is a whole profile, one line per part, for a tooltip; ""
// for none (profileDetails).
func ProfileDetails(p *as.Profile) string {
	if p == nil {
		return ""
	}
	tools := "all"
	if p.Tools != nil {
		var have []string
		for _, t := range []string{"read", "edit", "commands", "web"} {
			if hasTool(p, t) {
				have = append(have, t)
			}
		}
		tools = strings.Join(have, ", ")
	}
	approve := "as Settings ▸ Agents"
	switch {
	case p.ApproveNone:
		approve = "nothing: you answer every request"
	case p.AutoApprove != nil && len(p.AutoApprove) == 0:
		approve = "nothing"
	case p.AutoApprove != nil:
		approve = strings.Join(p.AutoApprove, ", ")
	}
	if !p.ApproveNone && p.AutoApprove != nil {
		approve += " (when Settings ▸ Agents does too)"
	}
	lines := []string{"Tools: " + tools, "Flint answers by itself: " + approve}
	if len(p.Scope) > 0 {
		outside := "asks"
		if p.OutsideScope == "refuse" {
			outside = "refused"
		}
		cmds := ""
		if hasTool(p, "commands") {
			cmds = "; commands are not limited to it"
		}
		lines = append(lines, "Edit tools only in: "+strings.Join(p.Scope, ", ")+" (outside: "+outside+")"+cmds)
	}
	switch {
	case p.NoFlintTools:
		lines = append(lines, "Flint tools: none")
	case p.FlintTools != nil:
		lines = append(lines, "Flint tools: "+strings.Join(p.FlintTools, ", "))
	}
	if p.MaxTurns > 0 {
		lines = append(lines, fmt.Sprintf("Turns per chat: %d", p.MaxTurns))
	}
	if p.DailyUSD > 0 {
		lines = append(lines, "Daily budget: "+money(p.DailyUSD))
	}
	if p.DailyTokens > 0 {
		lines = append(lines, "Daily budget: "+grouped(p.DailyTokens)+" tokens")
	}
	return strings.Join(lines, "\n")
}

// chatProfile is what a chat's header shows: its own profile, or for a
// restored chat that has not reconnected its definition's profile as it is
// now, which is what it resumes with (AgentChat.tsx ProfileChip).
func (a *Area) chatProfile(c *session) *as.Profile {
	if c.info.Profile != nil {
		return c.info.Profile
	}
	if c.dormant {
		if d := definitionOf(c.info.Agent, a.defined); d != nil {
			return d.Profile
		}
	}
	return nil
}

// Defined are the defined agents of the last read.
func (a *Area) Defined() []DefinedAgent { return slices.Clone(a.defined) }

// loadDefs reads the definitions (loadAgentDefs); then, if set, runs after.
func (a *Area) loadDefs(then func()) {
	shell.Go(a.s, func() (AgentDefinitions, error) { return a.b.AgentDefinitions() }, func(d AgentDefinitions, err error) {
		if err != nil {
			a.s.Toast("Couldn't read the agent definitions: "+err.Error(), shell.ToastError)
		} else {
			a.defined = d.Agents
			a.defs = &d
			a.registerChatCommands()
		}
		if then != nil {
			then()
		}
	})
}

// reloadAgents reads the agents and the definitions again
// (store/agentChat.ts load).
func (a *Area) reloadAgents() {
	a.loadDefs(nil)
	shell.Go(a.s, func() ([]string, error) { return a.b.Agents(), nil }, func(l []string, _ error) {
		a.agents = l
		a.registerChatCommands()
	})
}

// --- New Agent Definition… (AgentDefDialog.tsx) ---

type defForm struct {
	name     controls.Input
	where    controls.Segment
	root     controls.Select
	cancel   controls.Button
	ok       controls.Button
	err      string
	busy     bool
	focused  bool
	projects []string
}

// OpenNewDefinition opens New Agent Definition…: a name, and where to
// create it (personal, or .flint/agents of a trusted workspace folder).
func (a *Area) OpenNewDefinition() {
	if a.closeDlg != nil {
		a.closeDlg()
	}
	f := &defForm{projects: TrustedRoots(a.s.Workspace())}
	f.where.Value = "repository"
	if len(f.projects) == 0 {
		f.where.Value = "personal"
	}
	f.root.Value = a.s.ActiveRoot()
	if !slices.Contains(f.projects, f.root.Value) {
		f.root.Value = ""
		if len(f.projects) > 0 {
			f.root.Value = f.projects[0]
		}
	}
	a.dialog = "definition"
	// Definitions are files: read them again, so a taken name shows up
	// before Go says so.
	a.reloadAgents()
	closeFn := a.s.OpenModal(shell.Modal{Title: "New Agent", Width: 480, Content: func(gtx C) D { return a.layoutDefForm(gtx, f) },
		OnClose: func() { a.dialog, a.closeDlg = "", nil }})
	a.closeDlg = func() { closeFn(); a.dialog, a.closeDlg = "", nil }
}

// Dialog is the open dialog of the area ("definition", "prompt", "run" or
// "" for none).
func (a *Area) Dialog() string { return a.dialog }

// CreateDefinition creates a definition and opens it (createAgentDef); done
// gets the error to show ("" on success).
func (a *Area) CreateDefinition(root string, personal bool, name string, done func(err string)) {
	shell.Go(a.s, func() (string, error) { return a.b.CreateAgentDef(root, personal, name) }, func(path string, err error) {
		if err != nil {
			done(err.Error())
			return
		}
		a.s.Bus.Publish(files.OpenFileRequest{Path: path})
		a.reloadAgents()
		done("")
	})
}

func (a *Area) layoutDefForm(gtx C, f *defForm) D {
	if !f.focused {
		f.focused = true
		f.name.Focus(gtx)
		gtx.Execute(op.InvalidateCmd{})
	}
	if f.name.Changed() {
		f.err = ""
	}
	name := strings.TrimSpace(f.name.Text())
	valid := ValidAgentName(name)
	problem := ""
	if name != "" && !valid {
		problem = "Lowercase letters, digits and - only, starting with a letter (at most 32)."
	}
	personal := f.where.Value == "personal"
	create := func() {
		if !valid || f.busy {
			return
		}
		root := f.root.Value
		if personal {
			root = ""
		}
		f.busy = true
		a.CreateDefinition(root, personal, name, func(err string) {
			f.busy = false
			if f.err = err; err == "" && a.closeDlg != nil {
				a.closeDlg()
			}
		})
	}
	if _, ok := f.name.Submitted(); ok {
		create()
	}
	if f.cancel.Clicked() && a.closeDlg != nil {
		a.closeDlg()
	}
	if f.ok.Clicked() {
		create()
	}
	desc := "Only you, in every folder"
	if !personal {
		desc = ".flint/agents, shared with the team through the repository"
	}
	if len(f.projects) == 0 {
		desc += ". Open and trust a folder to create a repository agent."
	}
	return column(gtx, 10,
		func(gtx C) D {
			return f.name.Layout(gtx, a.kit, controls.InputProps{Label: "Name (used wherever an agent name is)", Placeholder: "reviewer", Error: problem})
		},
		func(gtx C) D {
			return f.where.Layout(gtx, a.kit, controls.SegmentProps{Options: []controls.SegmentOption{
				{Value: "repository", Label: "Repository", Disabled: len(f.projects) == 0},
				{Value: "personal", Label: "Personal"},
			}})
		},
		func(gtx C) D { return a.wrapped(gtx, desc, "--fg-muted", 12) },
		func(gtx C) D {
			if personal || len(f.projects) < 2 {
				return D{}
			}
			labels := shell.RootLabels(f.projects)
			opts := make([]controls.Option, len(f.projects))
			for i, r := range f.projects {
				opts[i] = controls.Option{Value: r, Label: labels[i]}
			}
			return f.root.Layout(gtx, a.kit, controls.SelectProps{Options: opts, Block: true, Size: controls.SM})
		},
		func(gtx C) D {
			if f.err == "" {
				return D{}
			}
			return a.wrapped(gtx, f.err, "--danger", 12)
		},
		func(gtx C) D {
			return row(gtx, 6,
				func(gtx C) D {
					return f.cancel.Layout(gtx, a.kit, controls.ButtonProps{Label: "Cancel", Variant: controls.Plain, Size: controls.SM})
				},
				func(gtx C) D {
					return f.ok.Layout(gtx, a.kit, controls.ButtonProps{Label: "Create and Open", Variant: controls.Primary, Size: controls.SM, Disabled: !valid || f.busy})
				})
		})
}
