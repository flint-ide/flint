package remote

import (
	"image"

	"gioui.org/layout"

	iremote "flint/internal/remote"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// "New Terminal on Machine…" (MachinePicker.tsx): the machines of Settings ▸
// Machines with their connection state; picking one opens a terminal tab on
// it.

// OpenMachinePicker shows the picker (openMachinePicker).
func (a *Area) OpenMachinePicker() {
	if a.closePicker != nil {
		return
	}
	u := newUI(a.s)
	u.list.Axis = layout.Vertical
	var closeFn func()
	done := func() {
		if closeFn != nil {
			closeFn()
		}
		a.closePicker = nil
	}
	closeFn = a.s.OpenModal(shell.Modal{Title: "New Terminal on Machine", Width: 560, OnClose: func() { a.closePicker = nil },
		Content: func(gtx C) D {
			defer u.flush()
			return col(a.pickerRows(u, done)...)(gtx)
		}})
	a.closePicker = done
}

// PickerOpen reports whether the machine picker is open.
func (a *Area) PickerOpen() bool { return a.closePicker != nil }

func (a *Area) pickerRows(u *ui, done func()) []layout.Widget {
	rows := []layout.Widget{u.wrap("The shell starts in your home folder on that machine, over your own ssh keys. The first time per run Flint shows the exact ssh command and asks.", "--fg-muted")}
	if len(a.machines) == 0 {
		rows = append(rows, u.text("No machines yet. Add one under Settings ▸ Machines.", "--fg-muted"))
	}
	for _, m := range a.machines {
		id := m.ID
		st := a.statusOf(id)
		dot := "--warn"
		if st != nil && st.State == iremote.StateConnected {
			dot = "--ok"
		} else if st != nil && st.State == iremote.StateFailed {
			dot = "--danger"
		}
		rows = append(rows, row(2, u.text("●", dot), u.text(MachineLabel(m), ""), u.text(MachineAddress(m), "--fg-muted"),
			u.small("term:"+id, "Open Terminal", controls.Plain, false, func() {
				done()
				a.NewTerminalOnMachine(id)
			})))
		if st != nil && st.State != iremote.StateIdle && st.State != iremote.StateClosed {
			rows = append(rows, indent(20, u.wrap(MachineLine(*st), "--fg-muted")))
		}
	}
	rows = append(rows, row(1,
		u.small("settings", "Machines Settings…", controls.Plain, false, func() {
			done()
			a.openMachinesSettings()
		}),
		func(gtx C) D { return D{Size: image.Pt(gtx.Constraints.Max.X, 0)} },
		u.small("close", "Close", controls.Primary, false, done)))
	return rows
}
