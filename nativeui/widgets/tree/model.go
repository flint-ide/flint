// Package tree is a virtualized, lazily loaded tree list (a file tree).
//
// The package is split in two: Model holds the data and all the logic
// (which rows are visible, selection, keyboard navigation, scrolling to the
// selection) and has no dependency on Gio; Tree (tree.go) draws a Model with
// gioui.org/layout.List and feeds it pointer and keyboard input.
package tree

// Node is one entry of the tree, supplied by the caller.
type Node interface {
	// Name is the text shown in the row.
	Name() string
	// IsDir reports whether the node can be expanded.
	IsDir() bool
	// Children returns a directory's entries, in display order. The Model
	// calls it the first time the directory is expanded and keeps the result;
	// it is never called for a node whose IsDir is false. An error is shown
	// as an empty directory (Row.Failed).
	Children() ([]Node, error)
}

// Key is a navigation key, independent of any windowing library.
type Key int

// The keys Model.Press understands.
const (
	Up Key = iota
	Down
	Left
	Right
	Home
	End
	Enter
	PageUp
	PageDown
)

// Row is a visible row.
type Row struct {
	Node   Node
	Depth  int  // 0 for a root entry
	Dir    bool // Node.IsDir()
	Open   bool // expanded (only for a Dir)
	Failed bool // Children returned an error
}

type entry struct {
	node     Node
	parent   *entry
	depth    int
	open     bool
	loaded   bool
	failed   bool
	children []*entry
}

// Model is the tree's state. It isn't safe for concurrent use.
type Model struct {
	roots []*entry
	rows  []*entry // visible rows, in order; rebuilt when dirty
	dirty bool
	sel   *entry
}

// NewModel returns a Model showing roots (all collapsed, nothing selected).
func NewModel(roots []Node) *Model {
	m := &Model{dirty: true}
	for _, n := range roots {
		m.roots = append(m.roots, &entry{node: n})
	}
	return m
}

func (m *Model) flatten() {
	if !m.dirty {
		return
	}
	m.dirty = false
	m.rows = m.rows[:0]
	var walk func(es []*entry)
	walk = func(es []*entry) {
		for _, e := range es {
			m.rows = append(m.rows, e)
			if e.open {
				walk(e.children)
			}
		}
	}
	walk(m.roots)
}

// Len is the number of visible rows.
func (m *Model) Len() int {
	m.flatten()
	return len(m.rows)
}

// Row returns visible row i. It panics if i is out of range.
func (m *Model) Row(i int) Row {
	m.flatten()
	e := m.rows[i]
	return Row{Node: e.node, Depth: e.depth, Dir: e.node.IsDir(), Open: e.open, Failed: e.failed}
}

// Selected is the index of the selected row, or -1.
func (m *Model) Selected() int {
	m.flatten()
	return m.indexOf(m.sel)
}

func (m *Model) indexOf(e *entry) int {
	if e == nil {
		return -1
	}
	for i, r := range m.rows { // linear: only called per input event
		if r == e {
			return i
		}
	}
	return -1
}

// Select selects row i; out of range clears the selection.
func (m *Model) Select(i int) {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		m.sel = nil
		return
	}
	m.sel = m.rows[i]
}

// Expand opens directory row i, loading its children the first time. It does
// nothing for a file or an open directory.
func (m *Model) Expand(i int) {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		return
	}
	e := m.rows[i]
	if !e.node.IsDir() || e.open {
		return
	}
	if !e.loaded {
		e.loaded = true
		kids, err := e.node.Children()
		e.failed = err != nil
		for _, k := range kids {
			e.children = append(e.children, &entry{node: k, parent: e, depth: e.depth + 1})
		}
	}
	e.open = true
	m.dirty = true
}

// Collapse closes directory row i. If the selection was inside it, the
// directory becomes the selection. The loaded children are kept.
func (m *Model) Collapse(i int) {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		return
	}
	e := m.rows[i]
	if !e.open {
		return
	}
	for p := m.sel; p != nil; p = p.parent {
		if p == e {
			m.sel = e
			break
		}
	}
	e.open = false
	m.dirty = true
}

// Toggle expands or collapses directory row i.
func (m *Model) Toggle(i int) {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		return
	}
	if m.rows[i].open {
		m.Collapse(i)
	} else {
		m.Expand(i)
	}
}

// Reload forgets the loaded children of directory row i, so the next
// expansion (done now if it was open) calls Children again. Open
// descendants are collapsed; a selection inside moves to row i.
func (m *Model) Reload(i int) {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		return
	}
	e := m.rows[i]
	if !e.node.IsDir() {
		return
	}
	wasOpen := e.open
	if wasOpen {
		m.Collapse(i)
	}
	for p := m.sel; p != nil; p = p.parent {
		if p == e {
			m.sel = e
			break
		}
	}
	e.loaded, e.failed, e.children = false, false, nil
	m.dirty = true
	if wasOpen {
		m.Expand(m.indexOf(e))
	}
}

// ActionKind says what Press did that the caller may need to react to.
type ActionKind int

// The kinds of Action.
const (
	// None: nothing to react to (the selection or the open state may still
	// have changed; read the Model).
	None ActionKind = iota
	// Activate: Enter was pressed on a file; Node is the file.
	Activate
)

// Action is the result of Press and Click.
type Action struct {
	Kind ActionKind
	Node Node
}

// Press handles a navigation key. pageRows is how many rows a PageUp or
// PageDown moves (at least 1 is used). With nothing selected, Down, Home and
// PageDown (and Right, Enter) select the first row, and Up, End, PageUp (and
// Left) the last; nothing else happens on that key.
//
//	Up/Down      previous/next visible row
//	Home/End     first/last row
//	PageUp/Down  pageRows up/down, stopping at the ends
//	Right        closed directory: expand; open directory: first child
//	Left         open directory: collapse; otherwise: the parent directory
//	Enter        directory: toggle; file: Activate
func (m *Model) Press(k Key, pageRows int) Action {
	m.flatten()
	n := len(m.rows)
	if n == 0 {
		return Action{}
	}
	if pageRows < 1 {
		pageRows = 1
	}
	cur := m.indexOf(m.sel)
	if cur < 0 {
		switch k {
		case Down, Home, PageDown, Right, Enter:
			m.sel = m.rows[0]
		case Up, End, PageUp, Left:
			m.sel = m.rows[n-1]
		}
		return Action{}
	}
	move := func(to int) { m.sel = m.rows[min(max(to, 0), n-1)] }
	e := m.rows[cur]
	switch k {
	case Up:
		move(cur - 1)
	case Down:
		move(cur + 1)
	case Home:
		move(0)
	case End:
		move(n - 1)
	case PageUp:
		move(cur - pageRows)
	case PageDown:
		move(cur + pageRows)
	case Right:
		switch {
		case !e.node.IsDir():
		case !e.open:
			m.Expand(cur)
		case len(e.children) > 0:
			move(cur + 1)
		}
	case Left:
		switch {
		case e.open:
			m.Collapse(cur)
		case e.parent != nil:
			m.sel = e.parent
		}
	case Enter:
		if e.node.IsDir() {
			m.Toggle(cur)
			return Action{}
		}
		return Action{Kind: Activate, Node: e.node}
	}
	return Action{}
}

// Click handles a click on row i: it selects the row, toggles a directory and
// reports Activate for a file (the same as Enter).
func (m *Model) Click(i int) Action {
	m.flatten()
	if i < 0 || i >= len(m.rows) {
		return Action{}
	}
	m.sel = m.rows[i]
	return m.Press(Enter, 1)
}

// ScrollTarget returns the scroll offset (in pixels from the top of the
// content) that makes row sel, rowH pixels high, fully visible in a viewport
// viewH pixels high, given the current offset y. It moves as little as
// possible, and returns y itself if the row is already visible. A row taller
// than the viewport is aligned to the top.
func ScrollTarget(y, sel, rowH, viewH int) int {
	if rowH <= 0 || sel < 0 {
		return y
	}
	top := sel * rowH
	switch {
	case rowH > viewH: // can't fit: show its top
		return top
	case top < y:
		return top
	case top+rowH > y+viewH:
		return max(top+rowH-viewH, 0)
	}
	return y
}
