package tabs

import (
	"strings"
	"testing"
)

func ids(s *State) string {
	var out []string
	for i := 0; i < s.Len(); i++ {
		n := s.Tab(i).ID
		if i == s.Active() {
			n = "[" + n + "]"
		}
		out = append(out, n)
	}
	return strings.Join(out, " ")
}

func state(names ...string) *State {
	s := &State{}
	for _, n := range names {
		s.Open(Tab{ID: n, Title: n})
	}
	return s
}

func check(t *testing.T, s *State, want string) {
	t.Helper()
	if got := ids(s); got != want {
		t.Errorf("tabs = %q, want %q", got, want)
	}
}

func TestOpen(t *testing.T) {
	s := &State{}
	if s.Active() != -1 || s.Len() != 0 {
		t.Fatal("zero State isn't empty")
	}
	s.Open(Tab{ID: "a", Title: "a"})
	s.Open(Tab{ID: "b", Title: "b"})
	check(t, s, "a [b]")
	if i := s.Open(Tab{ID: "a", Title: "A!", Dirty: true}); i != 0 { // existing: activate and update
		t.Errorf("Open existing = %d", i)
	}
	check(t, s, "[a] b")
	if tab := s.Tab(0); tab.Title != "A!" || !tab.Dirty {
		t.Errorf("tab = %+v", tab)
	}
	if s.Index("zz") != -1 || s.Index("b") != 1 {
		t.Error("Index")
	}
}

func TestActivateAndCycle(t *testing.T) {
	s := state("a", "b", "c")
	s.Activate(0)
	check(t, s, "[a] b c")
	s.Activate(9)
	s.Activate(-1)
	check(t, s, "[a] b c")
	s.Prev()
	check(t, s, "a b [c]")
	s.Next()
	check(t, s, "[a] b c")
	(&State{}).Next() // no panic on empty
}

func TestClose(t *testing.T) {
	s := state("a", "b", "c", "d")
	s.Activate(1)
	s.Close(3) // after the active one
	check(t, s, "a [b] c")
	s.Close(0) // before it: active follows
	check(t, s, "[b] c")
	s.Close(0) // the active one: the right neighbour takes over
	check(t, s, "[c]")
	s.Close(0)
	check(t, s, "")
	if s.Active() != -1 {
		t.Error("Active on empty")
	}
	s.Close(0) // no panic
	s = state("a", "b", "c")
	s.Close(2) // active is the last: the new last
	check(t, s, "a [b]")
	s.Close(7)
	s.Close(-1)
	check(t, s, "a [b]")
}

func TestSetters(t *testing.T) {
	s := state("a")
	s.SetDirty("a", true)
	s.SetTitle("a", "x")
	s.SetDirty("nope", true)
	if tab := s.Tab(0); !tab.Dirty || tab.Title != "x" {
		t.Errorf("%+v", tab)
	}
}

func TestNeedsReveal(t *testing.T) {
	for _, c := range []struct {
		name                         string
		active, first, count, of, ol int
		want                         bool
	}{
		{"fully visible", 2, 0, 4, 0, 0, false},
		{"before first", 0, 1, 3, 0, 0, true},
		{"after last", 5, 1, 3, 0, 0, true},
		{"first cut", 1, 1, 3, 12, 0, true},
		{"first cut but not active", 2, 1, 3, 12, 0, false},
		{"last cut", 3, 1, 3, 0, -9, true},
		{"last exactly fits", 3, 1, 3, 0, 0, false},
		{"last has spare room", 3, 1, 3, 0, 20, false},
		{"no tabs", -1, 0, 0, 0, 0, false},
		{"nothing laid out", 0, 0, 0, 0, 0, false},
	} {
		if got := NeedsReveal(c.active, c.first, c.count, c.of, c.ol); got != c.want {
			t.Errorf("%s: %v, want %v", c.name, got, c.want)
		}
	}
}
