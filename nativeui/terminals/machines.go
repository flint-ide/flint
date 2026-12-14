package terminals

// What a terminal on a machine shows of it (EditorArea.tsx
// TerminalTabView and TerminalMachineBadge, store/terminal.ts tabTitle):
// the machine's name from Settings ▸ Machines before the title, its badge
// after the title, and a banner above the terminal while the machine is
// connecting, reconnecting or failed (lib/machines.ts tabBanner). The
// remote area knows the machines and publishes Machines.

import (
	"image"

	"gioui.org/layout"

	"flint/nativeui/shell"
)

type (
	// Machines is the remote area's view of the machines, by id; published
	// whenever the settings or a machine's state change.
	Machines struct {
		ByID map[string]MachineView
	}
	// MachineView is one machine as a terminal on it shows it.
	MachineView struct {
		// Name is the machine's label (lib/machines.ts machineLabel).
		Name string
		// Badge is the tab's badge (machineBadge).
		Badge string
		// Banner is the line above the terminal, "" for none; Failed
		// draws it as an error, else as busy.
		Banner string
		Failed bool
	}
)

// followMachines takes the remote area's Machines.
func (a *Area) followMachines() {
	shell.Subscribe(a.s.Bus, func(m Machines) {
		a.machines = m.ByID
		a.mu.Lock()
		terms := make([]*term, 0, len(a.terms))
		for _, t := range a.terms {
			terms = append(terms, t)
		}
		a.mu.Unlock()
		for _, t := range terms {
			if t.machine == "" || t.disposed {
				continue
			}
			if v, ok := m.ByID[t.machine]; ok && v.Name != "" && v.Name != t.machineName {
				t.machineName = v.Name
				t.retitle()
			}
			if t.agent == "" {
				t.showMachineBadge()
			}
		}
		a.s.Invalidate()
	})
}

// knownName is a machine's label when the remote area told one.
func (a *Area) knownName(machine string) string {
	if v, ok := a.machines[machine]; ok {
		return v.Name
	}
	return ""
}

// showMachineBadge puts the machine's badge on the tab (the shell has one
// badge per tab: an agent's state takes it while there is one).
func (t *term) showMachineBadge() {
	if t.machine == "" {
		t.a.s.SetTabBadge(TabID(t.id), "", "")
		return
	}
	badge := t.machineName
	if v, ok := t.a.machines[t.machine]; ok && v.Badge != "" {
		badge = v.Badge
	}
	t.a.s.SetTabBadge(TabID(t.id), badge, "--fg-muted")
}

// banner draws the machine's state above the terminal; nil for none.
func (t *term) banner() layout.Widget {
	if t.machine == "" {
		return nil
	}
	v, ok := t.a.machines[t.machine]
	if !ok || v.Banner == "" {
		return nil
	}
	s := t.a.s
	bg, fg := "--accent-dim", "--fg"
	if v.Failed {
		bg, fg = "--diff-del-bg", "--danger"
	}
	return func(gtx shell.C) shell.D {
		m := shell.Record(gtx, func(gtx shell.C) shell.D {
			return layout.UniformInset(6).Layout(gtx, func(gtx shell.C) shell.D { return s.Label(gtx, v.Banner, fg) })
		})
		shell.FillRRect(gtx, s.Color(bg), image.Rectangle{Max: image.Pt(gtx.Constraints.Max.X, m.Dims.Size.Y)}, 0)
		m.Call.Add(gtx.Ops)
		return shell.D{Size: image.Pt(gtx.Constraints.Max.X, m.Dims.Size.Y)}
	}
}
