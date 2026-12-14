package terminals

import (
	"image"
	"testing"
	"time"

	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"

	"flint/internal/terminal"
	"flint/nativeui/shell/shelltest"
)

func TestMachinesRenameBadgeAndBanner(t *testing.T) {
	s, h := shelltest.New(t, false)
	b := &remoteFake{}
	var a *Area
	h.Do(func() {
		a = Install(s, b)
		a.NewID = func() string { return "t1" }
	})
	// A restored terminal is known by its machine's id until the remote area names it.
	s.Bus.Publish(NewRequest{Machine: "box"})
	h.Eventually(t, func() bool { b.mu.Lock(); defer b.mu.Unlock(); return len(b.remote) == 1 })
	s.Bus.Publish(Title{ID: "box:t1", Info: terminal.Info{Command: "top"}})
	h.Do(func() {
		if tab, _ := s.Tab(TabID("box:t1")); tab.Title != "box ▸ top" {
			t.Errorf("title %q", tab.Title)
		}
		s.Bus.Publish(Machines{ByID: map[string]MachineView{"box": {Name: "Build box", Badge: "Build box",
			Banner: "Build box: reconnecting…"}}})
	})
	h.Do(func() {
		tab, _ := s.Tab(TabID("box:t1"))
		if tab.Title != "Build box ▸ top" {
			t.Errorf("renamed title %q", tab.Title)
		}
		tm := tab.Content.(*term)
		if tm.banner() == nil {
			t.Fatal("no banner while reconnecting")
		}
		gtx := layout.Context{Ops: new(op.Ops), Constraints: layout.Exact(image.Pt(400, 300)),
			Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}, Now: time.Now()}
		tm.Layout(gtx)
		s.Bus.Publish(Machines{ByID: map[string]MachineView{"box": {Name: "Build box", Badge: "Build box"}}})
	})
	h.Do(func() {
		tab, _ := s.Tab(TabID("box:t1"))
		if tab.Content.(*term).banner() != nil {
			t.Error("banner once connected")
		}
		// A new terminal takes the known name.
		a.NewID = func() string { return "t2" }
		a.Create(NewRequest{Machine: "box"})
		if tab, _ := s.Tab(TabID("box:t2")); tab.Title != "Build box ▸ ~" {
			t.Errorf("new title %q", tab.Title)
		}
	})
}
