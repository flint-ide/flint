package agents

import (
	"image"

	"gioui.org/layout"
	"gioui.org/unit"

	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// The peek (components/agents/AgentPeek.tsx, store/agents.ts peekAgent,
// peekAttention): one agent's chat over the current tab, which stays the
// active one: read it, answer a request or type a prompt, then go back.

type peekState struct {
	id         string
	close      func()
	keep, shut controls.Button
}

// Peek shows a chat over the current tab; nothing when its own tab is in
// front.
func (a *Area) Peek(id string) {
	c := a.chats[id]
	if c == nil || chatOfTab(a.s.ActiveTab()) == id {
		return
	}
	a.ClosePeek()
	p := &peekState{id: id}
	a.peek = p
	// What is read in the peek is seen, as in its own tab.
	a.unseen = deleteString(a.unseen, id)
	c.view.Focus()
	p.close = a.s.OpenModal(shell.Modal{Title: c.info.Agent + " · " + ChatTitle(&c.chat), Width: 860,
		OnClose: func() {
			if a.peek == p {
				a.peek = nil
			}
		},
		Content: func(gtx C) D { return a.layoutPeek(gtx, p) }})
}

// Peeked is the chat shown in the peek ("" for none).
func (a *Area) Peeked() string {
	if a.peek == nil {
		return ""
	}
	return a.peek.id
}

// ClosePeek closes the peek.
func (a *Area) ClosePeek() {
	if p := a.peek; p != nil {
		a.peek = nil
		p.close()
	}
}

// KeepPeekAsTab closes the peek and makes the chat's tab the active one.
func (a *Area) KeepPeekAsTab() {
	id := a.Peeked()
	a.ClosePeek()
	if id != "" {
		a.unsettle(id)
		a.s.ActivateTab(ChatTabID(id))
	}
}

// PeekAttention peeks at the first chat in the panel's order that needs the
// user, past the chat in front; false when none does. A terminal agent has
// no chat to show over the tab.
func (a *Area) PeekAttention() bool {
	here := chatOfTab(a.s.ActiveTab())
	var rows []Row
	for _, r := range a.Rows() {
		if r.SessionID != "" && r.SessionID != here {
			rows = append(rows, r)
		}
	}
	r, ok := FirstNeedingAttention(rows)
	if !ok || r.SessionID == "" {
		return false
	}
	a.Peek(r.SessionID)
	return true
}

func (a *Area) layoutPeek(gtx C, p *peekState) D {
	c := a.chats[p.id]
	if c == nil {
		// Closed meanwhile.
		a.s.Post(a.ClosePeek)
		return D{}
	}
	if p.keep.Clicked() {
		a.s.Post(a.KeepPeekAsTab)
	}
	if p.shut.Clicked() {
		a.s.Post(a.ClosePeek)
	}
	return column(gtx, 6,
		func(gtx C) D {
			return spread(gtx, func(gtx C) D {
				return p.keep.Layout(gtx, a.kit, controls.ButtonProps{Label: "Keep as Tab", Variant: controls.Ghost, Size: controls.SM,
					Tooltip: controls.TooltipProps{Text: "Close the peek and switch to the chat's tab"}})
			}, func(gtx C) D {
				return p.shut.Layout(gtx, a.kit, controls.ButtonProps{Icon: "close", Variant: controls.Ghost, Size: controls.SM,
					Tooltip: controls.TooltipProps{Text: "Close (Esc)"}})
			})
		},
		func(gtx C) D {
			h := gtx.Dp(unit.Dp(560))
			if m := gtx.Constraints.Max.Y; m > gtx.Dp(200) && m < h {
				h = m
			}
			gtx.Constraints = layout.Exact(image.Pt(gtx.Constraints.Max.X, h))
			return c.view.Layout(gtx)
		})
}
