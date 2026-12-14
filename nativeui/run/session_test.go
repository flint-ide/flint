package run

import (
	"fmt"
	"reflect"
	"testing"

	sess "flint/nativeui/session"
	"flint/nativeui/session/sessiontest"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

func TestSessionRunSelectionsAndBreakpoints(t *testing.T) {
	s, h := shelltest.New(t, false)
	rec := sessiontest.Record(s)
	changed := 0
	shell.Subscribe(s.Bus, func(sess.Changed) { changed++ })
	var a *Area
	h.Do(func() {
		a = Install(s, newFake())
		n := 0
		a.NewID = func() string { n++; return fmt.Sprintf("id%d", n) }
		s.SetWorkspace(shell.Workspace{Roots: []string{"/r"}, Trusted: map[string]bool{"/r": true}})
	})
	rec.Wait(t, h, 0, 1)
	h.Eventually(t, func() bool { return a.Root() == "/r" && len(a.AllConfigs()) == 2 })
	part := rec.Parts()[0]
	f := sess.Folders{Roots: []string{"/r", "/s"}}
	h.Do(func() {
		a.SetAllBreakpoints(BreakpointMap{"/elsewhere/x.go": {1}, "/r/old.go": {9}})
		part.Restore(&sess.Snapshot{
			RunConfigs:  map[string]string{"/r": "detected:make:all", "/t": "x"},
			Breakpoints: map[string][]int{"/r/a.go": {5, 2}, "/t/b.go": {1}},
		}, f)
		if c, _ := a.Selected(); c.ID != "detected:make:all" || a.selected["/t"] != "" {
			t.Errorf("selected %+v %v", c, a.selected)
		}
		want := BreakpointMap{"/elsewhere/x.go": {1}, "/r/a.go": {2, 5}}
		if !reflect.DeepEqual(a.Breakpoints(), want) {
			t.Errorf("breakpoints %v", a.Breakpoints())
		}
		snap := &sess.Snapshot{}
		part.Save(snap, f)
		if !reflect.DeepEqual(snap.RunConfigs, map[string]string{"/r": "detected:make:all"}) ||
			!reflect.DeepEqual(snap.Breakpoints, map[string][]int{"/r/a.go": {2, 5}}) {
			t.Errorf("saved %+v", snap)
		}
	})
	h.Do(func() { changed = 0 }) // after the handlers of the changes above
	h.Do(func() {
		a.Select("srv", "/r")
		a.ToggleBreakpoint("/r/a.go", 7)
	})
	h.Eventually(t, func() bool { return changed == 2 })
}
