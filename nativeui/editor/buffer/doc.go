package buffer

import (
	"slices"
	"sort"
	"strings"
	"time"
)

// Normalize sorts cursors by position and merges overlapping selections, as
// well as an empty selection touching another one. primary is the index of
// the primary cursor (the one the view follows); the returned index is
// where it ended up. cs is modified.
func Normalize(cs []Cursor, primary int) ([]Cursor, int) {
	if len(cs) == 0 {
		return cs, 0
	}
	primary = min(max(primary, 0), len(cs)-1)
	type item struct {
		c    Cursor
		prim bool
	}
	items := make([]item, len(cs))
	for i, c := range cs {
		items[i] = item{c, i == primary}
	}
	sort.SliceStable(items, func(i, j int) bool {
		fi, ti := items[i].c.Range()
		fj, tj := items[j].c.Range()
		if fi != fj {
			return fi.Less(fj)
		}
		return ti.Less(tj)
	})
	out := items[:1]
	for _, it := range items[1:] {
		last := &out[len(out)-1]
		lf, lt := last.c.Range()
		f, t := it.c.Range()
		if f.Less(lt) || (f == lt && (it.c.Empty() || last.c.Empty())) {
			to := lt
			if lt.Less(t) {
				to = t
			}
			// Keep the direction of the selection that has one.
			dir := last.c
			if dir.Empty() {
				dir = it.c
			}
			merged := Cursor{Anchor: lf, Head: to, Goal: -1}
			if dir.Head.Less(dir.Anchor) {
				merged.Anchor, merged.Head = to, lf
			}
			last.c, last.prim = merged, last.prim || it.prim
			continue
		}
		out = append(out, it)
	}
	cs = cs[:len(out)]
	primary = len(out) - 1
	for i, it := range out {
		cs[i] = it.c
		if it.prim {
			primary = i
		}
	}
	return cs, primary
}

// EditKind says how an edit groups with the previous one for undo.
type EditKind uint8

const (
	// EditOther starts an undo group of its own (paste, cut, a command).
	EditOther EditKind = iota
	// EditInsert is typing: consecutive inserts are undone together.
	EditInsert
	// EditDelete is Backspace or Delete: consecutive deletes are undone
	// together.
	EditDelete
)

type step struct {
	edits   []Edit // as applied, in the coordinates before the step
	inverse []Edit // undoes the step, in the coordinates after it
}

type entry struct {
	steps         []step
	before, after []Cursor
	beforePrim    int
	afterPrim     int
	kind          EditKind
	last          time.Time
}

// Doc is a buffer with cursors and an undo history. It is not safe for
// concurrent use.
type Doc struct {
	buf     *Buffer
	cursors []Cursor
	primary int
	undo    []*entry
	redo    []*entry
	sealed  bool

	// GroupTimeout is the longest pause between two edits of the same kind
	// that are undone together. Zero means 1 second.
	GroupTimeout time.Duration
	// HistoryLimit is the number of undo groups kept. Zero means 1000.
	HistoryLimit int
	// Now returns the time for grouping; nil means time.Now (tests set it).
	Now func() time.Time
}

// NewDoc returns a document holding text with one cursor at its start.
func NewDoc(text string) *Doc {
	return &Doc{buf: New(text), cursors: []Cursor{Caret(Pos{})}}
}

// Buffer returns the document's text. Change it only through the Doc, or
// the history goes out of step.
func (d *Doc) Buffer() *Buffer { return d.buf }

// SetText replaces the text, puts one cursor at the start and clears the
// history.
func (d *Doc) SetText(text string) {
	d.buf.SetText(text)
	d.cursors, d.primary = []Cursor{Caret(Pos{})}, 0
	d.undo, d.redo = nil, nil
	d.sealed = false
}

// Cursors returns the cursors, sorted and not overlapping. The slice is the
// Doc's own: do not modify it.
func (d *Doc) Cursors() []Cursor { return d.cursors }

// Primary returns the index of the primary cursor.
func (d *Doc) Primary() int { return d.primary }

// PrimaryCursor returns the primary cursor.
func (d *Doc) PrimaryCursor() Cursor { return d.cursors[d.primary] }

// SetCursors replaces the cursors. Positions are clamped to the buffer and
// the set is normalized. An empty set becomes one cursor at the start.
func (d *Doc) SetCursors(cs []Cursor, primary int) {
	if len(cs) == 0 {
		cs = []Cursor{Caret(Pos{})}
	}
	cs = slices.Clone(cs)
	for i := range cs {
		cs[i].Anchor = d.buf.Clamp(cs[i].Anchor)
		cs[i].Head = d.buf.Clamp(cs[i].Head)
	}
	d.cursors, d.primary = Normalize(cs, primary)
}

// Seal ends the current undo group: the next edit starts a new one.
func (d *Doc) Seal() { d.sealed = true }

func (d *Doc) now() time.Time {
	if d.Now != nil {
		return d.Now()
	}
	return time.Now()
}

// Apply applies edits at once (see Buffer.Apply), records them for undo and
// places one empty cursor at the end of each edit's inserted text; if there
// is one edit per cursor, the primary cursor stays the primary. It returns
// the line changes for listeners.
//
// An insert or delete groups with the previous edit of the same kind if no
// cursor moved in between and it came within GroupTimeout; an insert that
// contains a line break starts a new group.
func (d *Doc) Apply(edits []Edit, kind EditKind) ([]Change, error) {
	if len(edits) == 0 {
		return nil, nil
	}
	before, beforePrim := slices.Clone(d.cursors), d.primary
	res, err := d.buf.Apply(edits)
	if err != nil {
		return nil, err
	}
	// Both lists in document order, so that ties (an insert where a
	// deletion ends) come out the same way when they are applied again.
	st := step{edits: make([]Edit, len(edits)), inverse: make([]Edit, len(edits))}
	for k, i := range res.Order {
		st.edits[k] = edits[i]
		st.inverse[k] = Edit{From: res.Starts[i], To: res.Ends[i], Text: res.Removed[i]}
	}
	cs := make([]Cursor, len(edits))
	for i, p := range res.Ends {
		cs[i] = Caret(d.buf.Clamp(p)) // Clamp: joined invalid UTF-8 (see apply)
	}
	prim := len(edits) - 1
	if len(edits) == len(d.cursors) {
		prim = d.primary
	}
	d.cursors, d.primary = Normalize(cs, prim)

	now := d.now()
	timeout := d.GroupTimeout
	if timeout == 0 {
		timeout = time.Second
	}
	d.redo = d.redo[:0]
	if n := len(d.undo); n > 0 && !d.sealed && kind != EditOther {
		top := d.undo[n-1]
		newline := false
		if kind == EditInsert {
			for _, e := range edits {
				newline = newline || strings.Contains(e.Text, "\n")
			}
		}
		if top.kind == kind && !newline && now.Sub(top.last) < timeout &&
			top.afterPrim == beforePrim && slices.Equal(top.after, before) {
			top.steps = append(top.steps, st)
			top.after, top.afterPrim, top.last = slices.Clone(d.cursors), d.primary, now
			return res.Changes, nil
		}
	}
	d.sealed = false
	d.undo = append(d.undo, &entry{
		steps:  []step{st},
		before: before, beforePrim: beforePrim,
		after: slices.Clone(d.cursors), afterPrim: d.primary,
		kind: kind, last: now,
	})
	limit := d.HistoryLimit
	if limit <= 0 {
		limit = 1000
	}
	if len(d.undo) > limit {
		d.undo = slices.Delete(d.undo, 0, len(d.undo)-limit)
	}
	return res.Changes, nil
}

// CanUndo reports whether there is an edit to undo.
func (d *Doc) CanUndo() bool { return len(d.undo) > 0 }

// CanRedo reports whether there is an undone edit to redo.
func (d *Doc) CanRedo() bool { return len(d.redo) > 0 }

func (d *Doc) mustApply(edits []Edit) []Change {
	res, err := d.buf.apply(edits, false)
	if err != nil {
		// The history is built from edits that applied, so this is a bug.
		panic("buffer: undo history out of step with the text: " + err.Error())
	}
	return res.Changes
}

// Undo undoes the last group of edits and restores the cursors from before
// it. It returns the line changes, and false if there was nothing to undo.
func (d *Doc) Undo() ([]Change, bool) {
	n := len(d.undo)
	if n == 0 {
		return nil, false
	}
	e := d.undo[n-1]
	d.undo = d.undo[:n-1]
	var changes []Change
	for i := len(e.steps) - 1; i >= 0; i-- {
		changes = append(changes, d.mustApply(e.steps[i].inverse)...)
	}
	d.cursors, d.primary = slices.Clone(e.before), e.beforePrim
	d.redo = append(d.redo, e)
	d.sealed = true
	return changes, true
}

// Redo redoes the last undone group and restores the cursors from after it.
func (d *Doc) Redo() ([]Change, bool) {
	n := len(d.redo)
	if n == 0 {
		return nil, false
	}
	e := d.redo[n-1]
	d.redo = d.redo[:n-1]
	var changes []Change
	for _, s := range e.steps {
		changes = append(changes, d.mustApply(s.edits)...)
	}
	d.cursors, d.primary = slices.Clone(e.after), e.afterPrim
	d.undo = append(d.undo, e)
	d.sealed = true
	return changes, true
}
