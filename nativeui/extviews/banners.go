package extviews

import (
	"image"
	"image/color"

	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"
)

// maxBanners and maxBannerActions are protocol.md's limits ("Banners"): the
// host cuts to them, and so does the drawing, for a view that didn't come
// through the host.
const (
	maxBanners       = 3
	maxBannerActions = 3
)

// bannerStrip draws a view's banners between the toolbar and the content:
// notices with a severity colour (--info, --ok, --warn, --danger), plain text
// (line breaks kept), a spinner when busy and up to 3 buttons. A click sends
// view/action {item: "", action: id}; nothing is resolved after it.
type bannerStrip struct {
	cb      callbacks
	banners []bannerW
}

type bannerW struct {
	b    Banner
	btns []widget.Clickable
}

func newBanners(list []Banner, cb callbacks) *bannerStrip {
	s := &bannerStrip{cb: cb}
	for _, b := range list[:min(len(list), maxBanners)] {
		if b.Text == "" {
			continue
		}
		b.Actions = b.Actions[:min(len(b.Actions), maxBannerActions)]
		s.banners = append(s.banners, bannerW{b: b, btns: make([]widget.Clickable, len(b.Actions))})
	}
	return s
}

// bannerSeverity is a banner's severity: info when it names none (or an
// unknown one).
func bannerSeverity(s string) string {
	switch s {
	case "ok", "warning", "error":
		return s
	}
	return "info"
}

// bannerBackground is .ext-banner's background: --info-bg, --ok-bg,
// --danger-bg, and for a warning --warn at 12%.
func bannerBackground(l *Look, severity string) color.NRGBA {
	if severity == "warning" {
		return withAlpha(l.C("--warn"), 31) // color-mix(in srgb, var(--warn) 12%, transparent)
	}
	return l.C(PillBackground(severity))
}

// press is a click on a banner's button.
func (s *bannerStrip) press(banner, action int) {
	s.cb.action("", s.banners[banner].b.Actions[action].ID)
}

func (s *bannerStrip) Layout(gtx C, l *Look) D {
	if s == nil || len(s.banners) == 0 {
		return D{}
	}
	for i := range s.banners {
		for j := range s.banners[i].btns {
			for s.banners[i].btns[j].Clicked(gtx) {
				s.press(i, j)
			}
		}
	}
	kids := make([]layout.FlexChild, len(s.banners))
	for i := range s.banners {
		kids[i] = layout.Rigid(func(gtx C) D { return s.one(gtx, l, &s.banners[i]) })
	}
	return layout.Inset{Left: 12, Right: 8, Top: 2, Bottom: 2}.Layout(gtx, func(gtx C) D {
		return layout.Flex{Axis: layout.Vertical}.Layout(gtx, kids...)
	})
}

func (s *bannerStrip) one(gtx C, l *Look, b *bannerW) D {
	c := l.Severity(bannerSeverity(b.b.Severity))
	return layout.Inset{Bottom: 4}.Layout(gtx, func(gtx C) D {
		return layout.Stack{}.Layout(gtx,
			layout.Expanded(func(gtx C) D {
				sz := gtx.Constraints.Min
				fillRR(gtx, bannerBackground(l, bannerSeverity(b.b.Severity)), image.Rectangle{Max: sz}, gtx.Dp(4))
				fillRR(gtx, c, image.Rect(0, 0, gtx.Dp(3), sz.Y), gtx.Dp(1))
				return D{Size: sz}
			}),
			layout.Stacked(func(gtx C) D {
				return layout.Inset{Left: 10, Right: 8, Top: 6, Bottom: 6}.Layout(gtx, func(gtx C) D {
					kids := []layout.FlexChild{}
					if b.b.Busy {
						kids = append(kids, layout.Rigid(func(gtx C) D {
							sz := gtx.Dp(14)
							gtx.Constraints = layout.Exact(image.Pt(sz, sz))
							ld := material.Loader(l.Mat)
							ld.Color = c
							return layout.Inset{Right: 8}.Layout(gtx, func(gtx C) D {
								gtx.Constraints = layout.Exact(image.Pt(sz, sz))
								return ld.Layout(gtx)
							})
						}))
					}
					kids = append(kids, layout.Flexed(1, l.label(b.b.Text, "--fg").Layout))
					for j := range b.btns {
						a := b.b.Actions[j]
						kids = append(kids, layout.Rigid(func(gtx C) D {
							return layout.Inset{Left: 6}.Layout(gtx, func(gtx C) D {
								bt := l.button(&b.btns[j], a.Label)
								bt.Inset = layout.Inset{Top: 2, Bottom: 2, Left: 8, Right: 8}
								return bt.Layout(gtx)
							})
						}))
					}
					return layout.Flex{Alignment: layout.Middle}.Layout(gtx, kids...)
				})
			}),
		)
	})
}
