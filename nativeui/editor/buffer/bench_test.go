package buffer

import (
	"strings"
	"testing"
)

// BenchmarkNewline100 is Enter at 100 cursors in a 50,000-line buffer: the
// edit that took 124 ms with the spike's flat line slice (E5 worst frame).
func BenchmarkNewline100(b *testing.B) {
	d := NewDoc(strings.Repeat("\tx := y + z // some code\n", 50000))
	cs := make([]Cursor, 100)
	for i := range cs {
		cs[i] = Caret(Pos{25000 + 2*i, 3})
	}
	d.SetCursors(cs, 0)
	d.HistoryLimit = 10
	for b.Loop() {
		var edits []Edit
		for _, c := range d.Cursors() {
			edits = append(edits, Edit{c.Head, c.Head, "\n\t"})
		}
		if _, err := d.Apply(edits, EditOther); err != nil {
			b.Fatal(err)
		}
	}
}

// BenchmarkRuneOffset converts a position in the middle of a 50,000-line
// buffer to a rune offset and back (twice per frame for the IME).
func BenchmarkRuneOffset(b *testing.B) {
	buf := New(strings.Repeat("\tx := y + z // some cöde\n", 50000))
	p := Pos{25000, 10}
	for b.Loop() {
		if buf.PosAtRune(buf.RuneOffset(p)) != p {
			b.Fatal("round trip")
		}
	}
}
