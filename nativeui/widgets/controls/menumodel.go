package controls

import (
	"strings"
	"time"
	"unicode"
)

// EntryKind is what a menu Entry is.
type EntryKind uint8

const (
	// EntryItem is a selectable row (the zero value).
	EntryItem EntryKind = iota
	// EntrySeparator is a line between groups.
	EntrySeparator
	// EntrySection is a small uppercase heading.
	EntrySection
)

// Entry is a row of a Menu: the Go counterpart of the web Dropdown's
// DropdownItem (frontend/src/components/ui/Dropdown.tsx).
type Entry struct {
	Kind EntryKind
	// Key identifies the entry (a Select option's value).
	Key string
	// Label is the text; Hint is dimmed text at the end (a path, a type);
	// Kbd is a shortcut shown as a key cap; Keywords are extra words the
	// filter matches.
	Label, Hint, Kbd, Keywords string
	// Icon is an icon name (widgets/icons) before the label.
	Icon     string
	Checked  bool
	Disabled bool
	// Danger draws the label in the danger colour.
	Danger bool
	// OnSelect runs when the entry is chosen (Enter or a click), after the
	// menu closed.
	OnSelect func()
}

// Item builds a selectable entry.
func Item(label string, onSelect func()) Entry { return Entry{Label: label, OnSelect: onSelect} }

// Separator is a line between groups.
func Separator() Entry { return Entry{Kind: EntrySeparator} }

// Section is a heading.
func Section(label string) Entry { return Entry{Kind: EntrySection, Label: label} }

// selectable reports whether the cursor may rest on e.
func (e Entry) selectable() bool { return e.Kind == EntryItem && !e.Disabled }

// AutoSearchAt is the number of items from which a menu gets a filter box
// unless told otherwise (AUTO_SEARCH_AT in Dropdown.tsx).
const AutoSearchAt = 9

// FilterEntries returns the indexes of the entries a query leaves, like
// filterItems in Dropdown.tsx: an entry stays when its label, hint and
// keywords together contain the query (case-insensitive, trimmed); a section
// stays only above a kept entry; separators go while a query is typed. An
// empty query keeps everything.
func FilterEntries(entries []Entry, query string) []int {
	q := strings.ToLower(strings.TrimSpace(query))
	out := make([]int, 0, len(entries))
	if q == "" {
		for i := range entries {
			out = append(out, i)
		}
		return out
	}
	section := -1
	for i, e := range entries {
		switch e.Kind {
		case EntrySeparator:
			continue
		case EntrySection:
			section = i
			continue
		}
		if !strings.Contains(strings.ToLower(e.Label+" "+e.Hint+" "+e.Keywords), q) {
			continue
		}
		if section >= 0 {
			out = append(out, section)
			section = -1
		}
		out = append(out, i)
	}
	return out
}

// CountItems is the number of item entries.
func CountItems(entries []Entry) int {
	n := 0
	for _, e := range entries {
		if e.Kind == EntryItem {
			n++
		}
	}
	return n
}

// cursorStart is the position in vis (indexes into entries) the cursor starts
// on: the first checked item, else the first selectable one, else -1.
func cursorStart(entries []Entry, vis []int) int {
	for p, i := range vis {
		if e := entries[i]; e.Kind == EntryItem && e.Checked && !e.Disabled {
			return p
		}
	}
	for p, i := range vis {
		if entries[i].selectable() {
			return p
		}
	}
	return -1
}

// cursorMove moves the cursor from position cur by delta selectable entries,
// stopping at the first and last (the menu doesn't wrap: Dropdown.tsx clamps).
// cur -1 means no cursor yet. It returns the new position (cur when there is
// nothing selectable).
func cursorMove(entries []Entry, vis []int, cur, delta int) int {
	var sel []int
	at := -1
	for p, i := range vis {
		if entries[i].selectable() {
			if p == cur {
				at = len(sel)
			}
			sel = append(sel, p)
		}
	}
	if len(sel) == 0 {
		return cur
	}
	if at < 0 {
		if delta >= 0 {
			return sel[0]
		}
		return sel[len(sel)-1]
	}
	at = min(max(at+delta, 0), len(sel)-1)
	return sel[at]
}

// cursorEdge returns the position of the first (end=false) or last selectable entry.
func cursorEdge(entries []Entry, vis []int, end bool) int {
	pos := -1
	for p, i := range vis {
		if entries[i].selectable() {
			pos = p
			if !end {
				return p
			}
		}
	}
	return pos
}

// Typeahead selects an item by typing the start of its label, as a menu or a
// select listbox does: letters typed within a second of each other add up to
// a prefix; the same letter pressed repeatedly cycles through the entries
// that start with it.
type Typeahead struct {
	buf  []rune
	last time.Time
}

// typeaheadReset is how long a pause ends the typed prefix.
const typeaheadReset = time.Second

// Type adds r to the typed prefix at time now and returns the position (in
// vis) of the entry to put the cursor on, searching from cur; -1 when nothing
// matches.
func (t *Typeahead) Type(entries []Entry, vis []int, cur int, r rune, now time.Time) int {
	if !unicode.IsPrint(r) || unicode.IsSpace(r) && len(t.buf) == 0 {
		return -1
	}
	if now.Sub(t.last) > typeaheadReset {
		t.buf = t.buf[:0]
	}
	t.last = now
	t.buf = append(t.buf, unicode.ToLower(r))
	n := len(vis)
	find := func(prefix string, from int) int {
		for k := 0; k < n; k++ {
			p := (from + k + n) % n
			e := entries[vis[p]]
			if e.selectable() && strings.HasPrefix(strings.ToLower(e.Label), prefix) {
				return p
			}
		}
		return -1
	}
	same := true
	for _, c := range t.buf {
		if c != t.buf[0] {
			same = false
		}
	}
	if len(t.buf) == 1 {
		// One letter: look after the cursor, so repeating it cycles.
		return find(string(t.buf), cur+1)
	}
	if p := find(string(t.buf), max(cur, 0)); p >= 0 {
		return p
	}
	if same { // "cc": cycle on the single letter
		t.buf = t.buf[:1]
		return find(string(t.buf), cur+1)
	}
	return -1
}
