package app

import (
	"testing"
	"time"

	"flint/nativeui/shell"
	"flint/nativeui/terminals"
)

func TestTerminalChanged(t *testing.T) {
	p := NotifyPrefs{NotifyInBackground: true, NotifyOnApproval: true}
	a := emptyAttention()
	a.Front = false
	term := TerminalAgentChanged{Tab: "term:1", Cwd: "/home/me/proj/", Command: "claude --resume"}
	at := time.Unix(1000, 0)
	ch := func(a Attention, prev, next string, now time.Time) step {
		term.Prev, term.Next = prev, next
		return terminalChanged(a, term, now, p)
	}
	st := ch(a, "working", "waiting", at)
	if len(st.notify) != 1 || st.notify[0].Title != "claude is waiting for you" || st.notify[0].Body != "In a terminal in proj" ||
		len(st.state.Needs) != 1 || st.state.Needs[0].InApp != "claude is waiting for you in a terminal in proj" {
		t.Fatalf("waiting: %+v", st)
	}
	// Done after waiting: the need closes, the turn's end is announced.
	st = ch(st.state, "waiting", "done", at.Add(time.Second))
	if len(st.state.Needs) != 0 || len(st.notify) != 1 || st.notify[0].Title != "claude finished its turn" || st.state.Finished != 1 {
		t.Fatalf("done: %+v", st)
	}
	// Within the interval: a wait counts but is not announced; a finish is not counted.
	st = ch(st.state, "done", "waiting", at.Add(10*time.Second))
	if len(st.notify) != 0 || len(st.state.Needs) != 1 || !st.state.Needs[0].Announced {
		t.Fatalf("quiet wait: %+v", st)
	}
	st = ch(st.state, "waiting", "done", at.Add(20*time.Second))
	if len(st.notify) != 0 || st.state.Finished != 1 {
		t.Fatalf("quiet done: %+v", st)
	}
	// After it, announced again.
	if st2 := ch(st.state, "done", "waiting", at.Add(2*time.Minute)); len(st2.notify) != 1 {
		t.Fatalf("after the interval: %+v", st2)
	}
	// A program that is not an agent CLI never notifies.
	term.Command = "vim"
	if st2 := ch(a, "working", "waiting", at); len(st2.notify) != 0 || len(st2.state.Needs) != 0 {
		t.Fatalf("vim: %+v", st2)
	}
	// tabGone forgets the tab.
	if g := tabGone(st.state, "term:1"); len(g.Terminals) != 0 {
		t.Fatalf("tabGone: %+v", g)
	}
	if TerminalAgentName("codex exec") != "codex" || TerminalAgentName("bash") != "" {
		t.Fatal("TerminalAgentName")
	}
}

func TestInAppNotice(t *testing.T) {
	b := &fakeBackend{front: Front{Front: true}}
	s, h, a := setup(t, b, nil)
	h.Do(func() {
		_, _ = s.RegisterTabKind(shell.TabKind{ID: "chat"})
		s.OpenTab(shell.Tab{ID: "chat:1", Kind: "chat", Title: "claude"})
		s.OpenTab(shell.Tab{ID: "chat:2", Kind: "chat", Title: "codex"})
		s.Bus.Publish(NeedOpened{Need: Need{Key: "k1", Kind: "approval", Tab: "chat:1", InApp: "claude is waiting"}})
	})
	h.Eventually(t, func() bool { n := a.CurrentNotice(); return n != nil && n.Key == "k1" })
	// Show: its tab, and the notice closes.
	h.Do(func() { s.Commands.Run("agent.showNotice") })
	h.Eventually(t, func() bool { return s.ActiveTab() == "chat:1" && a.CurrentNotice() == nil })
	// No notice for the active tab; dismissing one keeps it counted.
	h.Do(func() {
		s.ActivateTab("chat:2")
		s.Bus.Publish(NeedOpened{Need: Need{Key: "k2", Kind: "approval", Tab: "chat:1", InApp: "again"}})
	})
	h.Eventually(t, func() bool { n := a.CurrentNotice(); return n != nil && n.Key == "k2" })
	h.Do(func() { a.DismissNotice("k2") })
	h.Eventually(t, func() bool { return a.CurrentNotice() == nil && len(a.alerts.att.Needs) == 2 })
	h.Do(func() { s.Bus.Publish(TabNeedsClosed{Tab: "chat:1"}) })
	h.Eventually(t, func() bool { return len(a.alerts.att.Needs) == 0 && len(a.alerts.dismissed) == 0 })
	h.Do(func() { s.Commands.Run("agent.showNotice") })
	h.Eventually(t, func() bool { return hasToast(s, "No agent waits for you in another tab") })
	// A terminal's state change reaches the model.
	h.Do(func() {
		s.Bus.Publish(TerminalAgentChanged{Tab: "term:9", Cwd: "/p", Command: "codex", Prev: "working", Next: "waiting"})
	})
	h.Eventually(t, func() bool { n := a.CurrentNotice(); return n != nil && n.Key == "term:9" })
	h.Do(func() { s.Bus.Publish(terminals.Gone{ID: "9"}) })
	h.Eventually(t, func() bool { return a.CurrentNotice() == nil })
	h.Do(func() {
		s.Bus.Publish(terminals.AgentChanged{ID: "8", Cwd: "/p", Command: "claude", Prev: "working", Next: "waiting"})
	})
	h.Eventually(t, func() bool { n := a.CurrentNotice(); return n != nil && n.Tab == "term:8" })
}
