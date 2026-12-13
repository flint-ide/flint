package tree

import (
	"errors"
	"strings"
	"testing"
)

type fake struct {
	name  string
	kids  []*fake // nil for a file when dir is false
	dir   bool
	err   error
	calls *int
}

func (f *fake) Name() string { return f.name }
func (f *fake) IsDir() bool  { return f.dir }
func (f *fake) Children() ([]Node, error) {
	if f.calls != nil {
		*f.calls++
	}
	out := make([]Node, len(f.kids))
	for i, k := range f.kids {
		out[i] = k
	}
	return out, f.err
}

func file(n string) *fake { return &fake{name: n} }
func dir(n string, kids ...*fake) *fake {
	return &fake{name: n, dir: true, kids: kids}
}

// layout:  a/ (b/ (c, d), e), f, g/ (empty)
func sample() (*Model, *int) {
	calls := new(int)
	a := dir("a", dir("b", file("c"), file("d")), file("e"))
	a.calls = calls
	return NewModel([]Node{a, file("f"), dir("g")}), calls
}

func names(m *Model) string {
	var s []string
	for i := 0; i < m.Len(); i++ {
		r := m.Row(i)
		n := strings.Repeat(".", r.Depth) + r.Node.Name()
		if i == m.Selected() {
			n = "[" + n + "]"
		}
		s = append(s, n)
	}
	return strings.Join(s, " ")
}

func check(t *testing.T, m *Model, want string) {
	t.Helper()
	if got := names(m); got != want {
		t.Errorf("rows = %q, want %q", got, want)
	}
}

func TestExpandCollapseLazy(t *testing.T) {
	m, calls := sample()
	check(t, m, "a f g")
	if *calls != 0 {
		t.Fatal("children loaded before expansion")
	}
	m.Expand(0)
	check(t, m, "a .b .e f g")
	m.Expand(1)
	check(t, m, "a .b ..c ..d .e f g")
	m.Collapse(0)
	check(t, m, "a f g")
	m.Expand(0) // b stays open: state is kept
	check(t, m, "a .b ..c ..d .e f g")
	if *calls != 1 {
		t.Errorf("Children called %d times, want 1 (cached)", *calls)
	}
	m.Toggle(5) // f is a file: no-op
	m.Expand(99)
	m.Collapse(-1)
	check(t, m, "a .b ..c ..d .e f g")
	if r := m.Row(0); !r.Dir || !r.Open || r.Depth != 0 {
		t.Errorf("row 0 = %+v", r)
	}
}

func TestChildrenError(t *testing.T) {
	d := dir("x")
	d.err = errors.New("denied")
	m := NewModel([]Node{d})
	m.Expand(0)
	if r := m.Row(0); !r.Failed || !r.Open || m.Len() != 1 {
		t.Errorf("row = %+v, len %d", r, m.Len())
	}
}

func TestSelectionFollowsCollapse(t *testing.T) {
	m, _ := sample()
	m.Expand(0)
	m.Expand(1)
	m.Select(2) // c
	check(t, m, "a .b [..c] ..d .e f g")
	m.Collapse(0)
	check(t, m, "[a] f g")
	m.Select(-1)
	if m.Selected() != -1 {
		t.Error("Select(-1) kept a selection")
	}
}

func TestKeyboard(t *testing.T) {
	m, _ := sample()
	// nothing selected
	m.Press(Down, 3)
	check(t, m, "[a] f g")
	m.Press(Up, 3) // at top: stays
	check(t, m, "[a] f g")
	m.Press(Right, 3) // expands
	check(t, m, "[a] .b .e f g")
	m.Press(Right, 3) // open dir: first child
	check(t, m, "a [.b] .e f g")
	m.Press(Right, 3) // expand b
	m.Press(Right, 3) // into c
	check(t, m, "a .b [..c] ..d .e f g")
	m.Press(Right, 3) // file: nothing
	check(t, m, "a .b [..c] ..d .e f g")
	m.Press(Left, 3) // to parent
	check(t, m, "a [.b] ..c ..d .e f g")
	m.Press(Left, 3) // collapse b
	check(t, m, "a [.b] .e f g")
	m.Press(Left, 3)
	check(t, m, "[a] .b .e f g")
	m.Press(End, 3)
	check(t, m, "a .b .e f [g]")
	m.Press(Down, 3) // at end: stays
	check(t, m, "a .b .e f [g]")
	m.Press(PageUp, 3)
	check(t, m, "a [.b] .e f g")
	m.Press(PageDown, 100)
	check(t, m, "a .b .e f [g]")
	m.Press(Home, 3)
	check(t, m, "[a] .b .e f g")
	m.Press(PageDown, 0) // at least one row
	check(t, m, "a [.b] .e f g")
}

func TestEnterAndClick(t *testing.T) {
	m, _ := sample()
	m.Select(0)
	if a := m.Press(Enter, 1); a.Kind != None {
		t.Errorf("Enter on a dir = %v", a)
	}
	check(t, m, "[a] .b .e f g")
	m.Press(Enter, 1)
	check(t, m, "[a] f g")
	m.Expand(0)
	a := m.Click(2) // e
	if a.Kind != Activate || a.Node.Name() != "e" {
		t.Errorf("click on file = %+v", a)
	}
	check(t, m, "a .b [.e] f g")
	if a := m.Click(0); a.Kind != None {
		t.Errorf("click on dir = %+v", a)
	}
	check(t, m, "[a] f g")
	if a := m.Click(42); a.Kind != None {
		t.Errorf("click out of range = %+v", a)
	}
}

func TestEmptyAndEnds(t *testing.T) {
	m := NewModel(nil)
	for k := Up; k <= PageDown; k++ {
		if a := m.Press(k, 5); a.Kind != None {
			t.Errorf("key %d on empty tree = %v", k, a)
		}
	}
	m, _ = sample()
	m.Press(Up, 1) // nothing selected: last row
	check(t, m, "a f [g]")
}

func TestReload(t *testing.T) {
	m, calls := sample()
	m.Expand(0)
	m.Expand(1)
	m.Select(2)
	m.Reload(0)
	if *calls != 2 {
		t.Errorf("Children calls = %d, want 2", *calls)
	}
	check(t, m, "[a] .b .e f g")
}

func TestScrollTarget(t *testing.T) {
	// rows 20 px, viewport 100 px (5 rows)
	for _, c := range []struct{ y, sel, want int }{
		{0, 0, 0}, {0, 4, 0}, // fully visible
		{0, 5, 20},   // just below: scroll one row
		{0, 50, 920}, // far below: row ends at the bottom edge
		{200, 9, 180},
		{200, 10, 200}, // first fully visible row
		{210, 10, 200}, // partly hidden at the top: align to the top
		{50, 0, 0},
		{0, -1, 0},
	} {
		if got := ScrollTarget(c.y, c.sel, 20, 100); got != c.want {
			t.Errorf("ScrollTarget(%d, %d) = %d, want %d", c.y, c.sel, got, c.want)
		}
	}
	if got := ScrollTarget(7, 3, 0, 100); got != 7 {
		t.Errorf("rowH 0: %d", got)
	}
	if got := ScrollTarget(0, 1, 20, 10); got != 20 { // viewport shorter than a row
		t.Errorf("tiny viewport: %d", got)
	}
}
