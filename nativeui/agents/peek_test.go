package agents

import (
	"testing"

	as "flint/internal/agentsession"
)

func TestPeek(t *testing.T) {
	s, h, a, _ := setup(t)
	one := startChat(t, h, a)
	two := startChat(t, h, a)
	h.Do(func() {
		// Its own tab is in front: nothing to peek at.
		a.Peek(two)
		if a.Peeked() != "" {
			t.Error("peeked at the chat in front")
		}
		a.Peek(one)
		if a.Peeked() != one || !s.ModalOpen() || s.ActiveTab() != ChatTabID(two) {
			t.Errorf("peek %q modal %v active %s", a.Peeked(), s.ModalOpen(), s.ActiveTab())
		}
		a.KeepPeekAsTab()
		if a.Peeked() != "" || s.ModalOpen() || s.ActiveTab() != ChatTabID(one) {
			t.Errorf("keep as tab: peek %q active %s", a.Peeked(), s.ActiveTab())
		}
		// Nobody needs the user: the command says so.
		s.Commands.Run("agent.peekAttention")
	})
	h.Eventually(t, func() bool { return len(s.Toasts()) > 0 && s.Toasts()[len(s.Toasts())-1] == "No agent needs you" })
	// A chat waiting for an approval elsewhere is peeked at.
	h.Do(func() {
		a.agentEvent(as.Event{SessionID: two, Kind: as.KindTurnStart})
		a.agentEvent(as.Event{SessionID: two, Kind: as.KindPermission, Permission: &as.PermissionRequest{ID: "r",
			Options: []as.PermissionOption{{ID: "y", Name: "Allow", Kind: "allow_once"}}}})
		s.Commands.Run("agent.peekAttention")
		if a.Peeked() != two || s.ActiveTab() != ChatTabID(one) {
			t.Errorf("peek %q active %s", a.Peeked(), s.ActiveTab())
		}
		a.ClosePeek()
		if s.ModalOpen() {
			t.Error("the peek stayed open")
		}
	})
}
