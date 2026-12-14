package controls

import (
	"reflect"
	"testing"
	"time"
)

func sample() []Entry {
	return []Entry{
		Section("Fruit"),
		{Label: "Apple", Hint: "red", Key: "a"},
		{Label: "Apricot", Key: "ap", Disabled: true},
		{Label: "Banana", Keywords: "yellow", Key: "b", Checked: true},
		Separator(),
		Section("Veg"),
		{Label: "Carrot", Key: "c"},
		{Label: "Cabbage", Key: "cb"},
	}
}

func TestFilterEntries(t *testing.T) {
	e := sample()
	all := []int{0, 1, 2, 3, 4, 5, 6, 7}
	if got := FilterEntries(e, ""); !reflect.DeepEqual(got, all) {
		t.Errorf("empty query: %v", got)
	}
	if got := FilterEntries(e, "  "); !reflect.DeepEqual(got, all) {
		t.Errorf("blank query: %v", got)
	}
	// Sections only above kept entries; separators dropped.
	if got, want := FilterEntries(e, "ca"), []int{5, 6, 7}; !reflect.DeepEqual(got, want) {
		t.Errorf("ca: %v, want %v", got, want)
	}
	// Hints and keywords match, case-insensitively.
	if got, want := FilterEntries(e, "RED"), []int{0, 1}; !reflect.DeepEqual(got, want) {
		t.Errorf("RED: %v", got)
	}
	if got, want := FilterEntries(e, "yellow"), []int{0, 3}; !reflect.DeepEqual(got, want) {
		t.Errorf("yellow: %v", got)
	}
	if got := FilterEntries(e, "zzz"); len(got) != 0 {
		t.Errorf("zzz: %v", got)
	}
	if n := CountItems(e); n != 5 {
		t.Errorf("CountItems = %d", n)
	}
}

func TestCursor(t *testing.T) {
	e := sample()
	vis := FilterEntries(e, "")
	// Starts on the checked item (position 3), skipping disabled and headings.
	if got := cursorStart(e, vis); got != 3 {
		t.Errorf("start = %d", got)
	}
	e[3].Checked = false
	if got := cursorStart(e, vis); got != 1 {
		t.Errorf("start without a checked item = %d", got)
	}
	// Moving skips the disabled item, the separator and sections, and clamps.
	if got := cursorMove(e, vis, 1, 1); got != 3 {
		t.Errorf("down from Apple = %d", got)
	}
	if got := cursorMove(e, vis, 3, 1); got != 6 {
		t.Errorf("down from Banana = %d", got)
	}
	if got := cursorMove(e, vis, 7, 1); got != 7 {
		t.Errorf("down at the end = %d", got)
	}
	if got := cursorMove(e, vis, 1, -1); got != 1 {
		t.Errorf("up at the start = %d", got)
	}
	if got := cursorMove(e, vis, -1, 1); got != 1 {
		t.Errorf("down from nothing = %d", got)
	}
	if got := cursorMove(e, vis, -1, -1); got != 7 {
		t.Errorf("up from nothing = %d", got)
	}
	if cursorEdge(e, vis, false) != 1 || cursorEdge(e, vis, true) != 7 {
		t.Error("edges")
	}
	if got := cursorStart(e, nil); got != -1 {
		t.Errorf("empty start = %d", got)
	}
	if got := cursorMove(e, nil, -1, 1); got != -1 {
		t.Errorf("empty move = %d", got)
	}
}

func TestTypeahead(t *testing.T) {
	e := sample()
	vis := FilterEntries(e, "")
	var ty Typeahead
	now := time.Unix(100, 0)
	// "b" finds Banana.
	if got := ty.Type(e, vis, 1, 'b', now); got != 3 {
		t.Errorf("b -> %d", got)
	}
	// "ba" stays on Banana (a longer prefix may keep the cursor).
	if got := ty.Type(e, vis, 3, 'a', now.Add(100*time.Millisecond)); got != 3 {
		t.Errorf("ba -> %d", got)
	}
	// After a pause the prefix starts over: "c" then "c" again cycles Carrot, Cabbage.
	now = now.Add(5 * time.Second)
	if got := ty.Type(e, vis, 3, 'c', now); got != 6 {
		t.Errorf("c -> %d", got)
	}
	if got := ty.Type(e, vis, 6, 'c', now.Add(100*time.Millisecond)); got != 7 {
		t.Errorf("cc -> %d", got)
	}
	// A disabled entry is never found: only Apple starts with "a".
	now = now.Add(5 * time.Second)
	if got := ty.Type(e, vis, 3, 'a', now); got != 1 {
		t.Errorf("a from Banana -> %d", got)
	}
	if got := ty.Type(e, vis, 1, 'z', now.Add(5*time.Second)); got != -1 {
		t.Errorf("z -> %d", got)
	}
}
