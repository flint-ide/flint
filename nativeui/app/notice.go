package app

import (
	"image"

	"gioui.org/layout"
	"gioui.org/widget/material"

	"flint/nativeui/hand"
	"flint/nativeui/shell"
)

// The in-app notice (components/layout/Overlays.tsx AttentionNotice): an
// agent waits for an answer in a tab that is not the active one. It stays
// until the request is answered, shown or closed. The command "Show Agent
// Waiting for You" (commands/taskCommands.ts agent.showNotice) does what
// its Show button does.

func (a *Area) installNotice() {
	a.s.AddBanner(5, a.layoutNotice)
	a.s.Commands.Register(shell.Command{ID: "agent.showNotice", Title: "Show Agent Waiting for You", Category: "Agent",
		Keywords: "notice approval waiting terminal show",
		Run: func() {
			if n := a.CurrentNotice(); n != nil {
				a.ShowNeed(*n)
			} else {
				a.s.Toast("No agent waits for you in another tab", shell.ToastInfo)
			}
		}})
}

// CurrentNotice is the in-app notice now (store/alerts.ts currentNotice);
// nil for none.
func (a *Area) CurrentNotice() *Need {
	return inAppNotice(a.alerts.att, a.s.ActiveTab(), a.alerts.dismissed)
}

// ShowNeed shows the tab a need is about and closes its notice (showNeed).
func (a *Area) ShowNeed(n Need) {
	if _, ok := a.s.Tab(n.Tab); ok {
		a.s.ActivateTab(n.Tab)
	}
	a.DismissNotice(n.Key)
}

// DismissNotice closes a need's in-app notice; it stays counted until
// answered (dismissNotice).
func (a *Area) DismissNotice(key string) {
	a.alerts.dismissed[key] = true
	a.s.Invalidate()
}

func (a *Area) layoutNotice(gtx shell.C) shell.D {
	n := a.CurrentNotice()
	if n == nil {
		return shell.D{}
	}
	s, al := a.s, &a.alerts
	if al.noticeShow.Clicked(gtx) {
		a.ShowNeed(*n)
	}
	if al.noticeOff.Clicked(gtx) {
		a.DismissNotice(n.Key)
	}
	rec := shell.Record(gtx, func(gtx shell.C) shell.D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 8}.Layout(gtx, func(gtx shell.C) shell.D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx shell.C) shell.D {
					l := material.Body2(s.Mat, n.InApp)
					l.Color = s.Color("--fg")
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx shell.C) shell.D {
					btn := material.Button(s.Mat, &al.noticeShow, "Show")
					btn.Background, btn.Color = s.Color("--accent"), s.Color("--accent-fg")
					btn.Inset = layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}
					return layout.Inset{Left: 10}.Layout(gtx, func(gtx shell.C) shell.D { return hand.Over(gtx, btn.Layout) })
				}),
				layout.Rigid(func(gtx shell.C) shell.D {
					if al.noticeOff.Hovered() {
						s.Tooltip("Close this notice (the request stays open)")
					}
					return layout.Inset{Left: 6}.Layout(gtx, func(gtx shell.C) shell.D {
						return al.noticeOff.Layout(gtx, func(gtx shell.C) shell.D {
							return s.DrawIcon(gtx, "close", 16, "--fg-muted")
						})
					})
				}),
			)
		})
	})
	size := rec.Dims.Size
	shell.Fill(gtx, s.Color("--bg-raised"), image.Rectangle{Max: size})
	shell.Fill(gtx, s.Color("--accent"), image.Rect(0, 0, gtx.Dp(3), size.Y))
	shell.Fill(gtx, s.Color("--border"), image.Rect(0, size.Y-1, size.X, size.Y))
	rec.Call.Add(gtx.Ops)
	return rec.Dims
}
