package buffer

import (
	"bytes"
	"errors"
	"math/rand"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

// check compares b with the reference text in every way the buffer can be
// read.
func check(t testing.TB, b *Buffer, want string) {
	t.Helper()
	if got := b.Text(); got != want {
		t.Fatalf("text %q, want %q", got, want)
	}
	lines := strings.Split(want, "\n")
	if b.LineCount() != len(lines) {
		t.Fatalf("LineCount %d, want %d", b.LineCount(), len(lines))
	}
	if b.Len() != len(want) {
		t.Fatalf("Len %d, want %d", b.Len(), len(want))
	}
	if b.RuneCount() != utf8.RuneCountInString(want) {
		t.Fatalf("RuneCount %d, want %d", b.RuneCount(), utf8.RuneCountInString(want))
	}
	off := 0
	for l, s := range lines {
		if got := b.Line(l); got != s {
			t.Fatalf("Line(%d) %q, want %q", l, got, s)
		}
		if b.LineRunes(l) != utf8.RuneCountInString(s) {
			t.Fatalf("LineRunes(%d)", l)
		}
		for col := 0; col <= len(s); col++ {
			if !isBoundary(s, col) {
				continue
			}
			r := off + utf8.RuneCountInString(s[:col])
			if got := b.RuneOffset(Pos{l, col}); got != r {
				t.Fatalf("RuneOffset(%d,%d) %d, want %d", l, col, got, r)
			}
			if got := b.PosAtRune(r); got != (Pos{l, col}) {
				t.Fatalf("PosAtRune(%d) %v, want %v", r, got, Pos{l, col})
			}
		}
		off += utf8.RuneCountInString(s) + 1
	}
	// The chunk invariants.
	n := 0
	for _, c := range b.chunks {
		if len(c.lines) == 0 && len(b.chunks) > 1 {
			t.Fatalf("empty chunk")
		}
		if len(c.lines) > chunkMax {
			t.Fatalf("chunk of %d lines", len(c.lines))
		}
		nb, nr := 0, 0
		for i, s := range c.lines {
			nb += len(s)
			nr += int(c.runes[i])
			if int(c.runes[i]) != utf8.RuneCountInString(s) {
				t.Fatalf("rune count of %q", s)
			}
		}
		if nb != c.nbytes || nr != c.nrunes {
			t.Fatalf("chunk sums")
		}
		n += len(c.lines)
	}
	if n != b.nlines {
		t.Fatalf("nlines %d, chunks hold %d", b.nlines, n)
	}
}

func TestNew(t *testing.T) {
	for _, c := range []struct{ in, text, eol string }{
		{"", "", "\n"},
		{"a\n\nb\n", "a\n\nb\n", "\n"},
		{"a\r\nb\r\n", "a\nb\n", "\r\n"},
		{"a\rb", "a\rb", "\n"},
	} {
		b := New(c.in)
		check(t, b, c.text)
		if b.EOL() != c.eol {
			t.Errorf("%q: EOL %q", c.in, b.EOL())
		}
		var w bytes.Buffer
		if _, err := b.WriteTo(&w); err != nil || w.String() != c.in {
			t.Errorf("%q: WriteTo %q %v", c.in, w.String(), err)
		}
	}
}

func TestApplyMultiCursor(t *testing.T) {
	b := New("ab\ncd\nef")
	res, err := b.Apply([]Edit{
		{Pos{0, 1}, Pos{0, 1}, "X"},
		{Pos{0, 2}, Pos{0, 2}, "Y\nZ"},
		{Pos{2, 0}, Pos{2, 1}, ""},
	})
	if err != nil {
		t.Fatal(err)
	}
	check(t, b, "aXbY\nZ\ncd\nf")
	if want := []Pos{{0, 2}, {1, 1}, {3, 0}}; !reflect.DeepEqual(res.Ends, want) {
		t.Fatalf("ends %v, want %v", res.Ends, want)
	}
	if want := []Pos{{0, 1}, {0, 3}, {3, 0}}; !reflect.DeepEqual(res.Starts, want) {
		t.Fatalf("starts %v, want %v", res.Starts, want)
	}
	if want := []string{"", "", "e"}; !reflect.DeepEqual(res.Removed, want) {
		t.Fatalf("removed %q", res.Removed)
	}
}

func TestApplyErrors(t *testing.T) {
	b := New("héllo\nworld")
	for _, edits := range [][]Edit{
		{{Pos{0, 2}, Pos{0, 2}, "x"}},                             // inside é
		{{Pos{0, 3}, Pos{0, 1}, ""}},                              // reversed
		{{Pos{2, 0}, Pos{2, 0}, "x"}},                             // no such line
		{{Pos{1, 6}, Pos{1, 6}, "x"}},                             // past the end
		{{Pos{0, 0}, Pos{0, 4}, ""}, {Pos{0, 3}, Pos{1, 0}, "x"}}, // overlap
	} {
		if _, err := b.Apply(edits); err == nil {
			t.Errorf("%v: no error", edits)
		}
	}
	if _, err := b.Apply([]Edit{{Pos{0, 0}, Pos{0, 4}, ""}, {Pos{0, 3}, Pos{1, 0}, "x"}}); !errors.Is(err, ErrOverlap) {
		t.Errorf("overlap: %v", err)
	}
	check(t, b, "héllo\nworld")
}

func TestClamp(t *testing.T) {
	b := New("héllo\nx")
	for in, want := range map[Pos]Pos{
		{-1, 3}: {0, 0},
		{0, 2}:  {0, 1},
		{0, 99}: {0, 6},
		{5, 0}:  {1, 1},
		{1, -2}: {1, 0},
	} {
		if got := b.Clamp(in); got != want {
			t.Errorf("Clamp(%v) %v, want %v", in, got, want)
		}
	}
	// Invalid UTF-8: every bad byte is a rune of its own.
	b = New("a\xff\x80b\xe6\x97")
	for col := 0; col <= 6; col++ {
		if !b.Valid(Pos{0, col}) {
			t.Errorf("col %d of invalid UTF-8 not valid", col)
		}
	}
	check(t, b, "a\xff\x80b\xe6\x97")
}

// Random edits on a document large enough to split and merge chunks.
func TestChunksRandom(t *testing.T) {
	rng := rand.New(rand.NewSource(1))
	var sb strings.Builder
	for i := 0; i < 3000; i++ {
		sb.WriteString(strings.Repeat("é", i%7))
		sb.WriteString("line\n")
	}
	ref := sb.String()
	b := New(ref)
	check(t, b, ref)
	for i := 0; i < 400; i++ {
		lines := strings.Split(ref, "\n")
		l0 := rng.Intn(len(lines))
		l1 := min(len(lines)-1, l0+rng.Intn(3)*rng.Intn(400))
		from := Pos{l0, 0}
		to := Pos{l1, len(lines[l1])}
		if rng.Intn(2) == 0 {
			to = from
		}
		ins := strings.Repeat("ab\n", rng.Intn(3)*rng.Intn(300)) + "ü"
		if _, err := b.Apply([]Edit{{from, to, ins}}); err != nil {
			t.Fatal(err)
		}
		fo := offsetOf(lines, from)
		ref = ref[:fo] + ins + ref[offsetOf(lines, to):]
		if i%40 == 0 {
			check(t, b, ref)
		}
	}
	check(t, b, ref)
	if len(b.chunks) < 3 {
		t.Fatalf("expected several chunks, got %d", len(b.chunks))
	}
}

func offsetOf(lines []string, p Pos) int {
	o := 0
	for l := 0; l < p.Line; l++ {
		o += len(lines[l]) + 1
	}
	return o + p.Col
}

func TestGraphemes(t *testing.T) {
	for _, c := range []struct {
		s    string
		want []int
	}{
		{"", []int{0}},
		{"ab", []int{0, 1, 2}},
		{"éx", []int{0, 3, 4}},        // combining acute
		{"👨‍👩‍👧x", []int{0, 18, 19}},   // ZWJ family
		{"🇫🇷🇩🇪", []int{0, 8, 16}},      // two flags
		{"👍🏽", []int{0, 8}},            // skin tone
		{"한글", []int{0, 3, 6}},         // precomposed Hangul
		{"한", []int{0, 9}},           // conjoining jamo
		{"a\xffb", []int{0, 1, 2, 3}},  // invalid byte
		{"नमस्ते", []int{0, 3, 6, 18}}, // Devanagari conjunct (GB9c, Unicode 15.1)
	} {
		if got := GraphemeBreaks(c.s, nil); !reflect.DeepEqual(got, c.want) {
			t.Errorf("%q: %v, want %v", c.s, got, c.want)
		}
	}
	b := New("é\n👍🏽")
	p := Pos{}
	var seen []Pos
	for {
		n := b.NextGrapheme(p)
		if n == p {
			break
		}
		seen = append(seen, n)
		p = n
	}
	if want := []Pos{{0, 3}, {1, 0}, {1, 8}}; !reflect.DeepEqual(seen, want) {
		t.Fatalf("next: %v", seen)
	}
	for i := len(seen) - 2; i >= 0; i-- {
		p = b.PrevGrapheme(p)
		if p != seen[i] {
			t.Fatalf("prev: %v, want %v", p, seen[i])
		}
	}
	if p = b.PrevGrapheme(p); p != (Pos{}) {
		t.Fatalf("prev to start: %v", p)
	}
	// An ASCII digit after a Prepend character belongs to its cluster.
	if got := PrevGraphemeIn("؀1", 3); got != 0 {
		t.Fatalf("prepend: %d", got)
	}
}

func TestWords(t *testing.T) {
	b := New("  foo.bar(x_1, é́t)  \nnext")
	var stops []int
	for p := (Pos{}); p.Line == 0; p = b.NextWord(p) {
		stops = append(stops, p.Col)
		if len(stops) > 20 {
			t.Fatal("no progress")
		}
	}
	if want := []int{0, 5, 6, 9, 10, 13, 14, 20, 21, 23}; !reflect.DeepEqual(stops, want) {
		t.Fatalf("NextWord stops %v, want %v", stops, want)
	}
	stops = stops[:0]
	for p := b.End(); p.Line == 1 || p.Col > 0; p = b.PrevWord(p) {
		stops = append(stops, p.Col)
		if len(stops) > 20 {
			t.Fatal("no progress")
		}
	}
	if want := []int{4, 0, 23, 20, 15, 13, 10, 9, 6, 5, 2}; !reflect.DeepEqual(stops, want) {
		t.Fatalf("PrevWord stops %v, want %v", stops, want)
	}
	for col, want := range map[int][2]int{2: {2, 5}, 5: {2, 5}, 4: {2, 5}, 0: {0, 2}, 15: {15, 20}, 10: {10, 13}} {
		f, to := b.WordAt(Pos{0, col})
		if f.Col != want[0] || to.Col != want[1] {
			t.Errorf("WordAt(%d) %d-%d, want %v", col, f.Col, to.Col, want)
		}
	}
}

func TestNormalize(t *testing.T) {
	cs := []Cursor{
		Caret(Pos{2, 0}),
		{Anchor: Pos{0, 5}, Head: Pos{0, 1}, Goal: -1},
		Caret(Pos{0, 3}), // inside the selection above
		Caret(Pos{2, 0}), // duplicate
		Caret(Pos{1, 0}),
	}
	got, prim := Normalize(cs, 2)
	want := []Cursor{{Anchor: Pos{0, 5}, Head: Pos{0, 1}, Goal: -1}, Caret(Pos{1, 0}), Caret(Pos{2, 0})}
	if !reflect.DeepEqual(got, want) || prim != 0 {
		t.Fatalf("got %v prim %d", got, prim)
	}
	// Adjacent non-empty selections stay apart.
	got, _ = Normalize([]Cursor{{Anchor: Pos{0, 0}, Head: Pos{0, 2}}, {Anchor: Pos{0, 2}, Head: Pos{0, 4}}}, 0)
	if len(got) != 2 {
		t.Fatalf("adjacent merged: %v", got)
	}
}

type clock struct{ t time.Time }

func (c *clock) now() time.Time { return c.t }

func typeAll(t *testing.T, d *Doc, s string) {
	t.Helper()
	for _, r := range s {
		var edits []Edit
		for _, c := range d.Cursors() {
			f, to := c.Range()
			edits = append(edits, Edit{f, to, string(r)})
		}
		if _, err := d.Apply(edits, EditInsert); err != nil {
			t.Fatal(err)
		}
	}
}

func TestUndoGrouping(t *testing.T) {
	clk := &clock{t: time.Unix(0, 0)}
	d := NewDoc("x\ny")
	d.Now = clk.now
	d.SetCursors([]Cursor{Caret(Pos{0, 1}), Caret(Pos{1, 1})}, 1)
	typeAll(t, d, "abc") // one group
	clk.t = clk.t.Add(2 * time.Second)
	typeAll(t, d, "de") // timeout: a second group
	d.SetCursors([]Cursor{Caret(Pos{0, 0})}, 0)
	typeAll(t, d, "Z") // the cursor moved: a third group
	check(t, d.Buffer(), "Zxabcde\nyabcde")

	if _, ok := d.Undo(); !ok {
		t.Fatal("undo")
	}
	check(t, d.Buffer(), "xabcde\nyabcde")
	if c := d.Cursors(); len(c) != 1 || c[0].Head != (Pos{0, 0}) {
		t.Fatalf("cursors after undo %v", c)
	}
	d.Undo()
	check(t, d.Buffer(), "xabc\nyabc")
	d.Undo()
	check(t, d.Buffer(), "x\ny")
	if c := d.Cursors(); len(c) != 2 || c[0].Head != (Pos{0, 1}) || c[1].Head != (Pos{1, 1}) || d.Primary() != 1 {
		t.Fatalf("cursors after undo %v", c)
	}
	if _, ok := d.Undo(); ok {
		t.Fatal("undo past the start")
	}
	d.Redo()
	d.Redo()
	check(t, d.Buffer(), "xabcde\nyabcde")
	if c := d.Cursors(); c[0].Head != (Pos{0, 6}) {
		t.Fatalf("cursors after redo %v", c)
	}
	// A new edit drops the redo stack.
	typeAll(t, d, "!")
	if d.CanRedo() {
		t.Fatal("redo after a new edit")
	}
	// A newline starts a new group; kinds don't mix.
	d = NewDoc("")
	d.Now = clk.now
	typeAll(t, d, "ab\ncd")
	d.Apply([]Edit{{Pos{1, 1}, Pos{1, 2}, ""}}, EditDelete)
	d.Undo()
	check(t, d.Buffer(), "ab\ncd")
	d.Undo()
	check(t, d.Buffer(), "ab")
	d.Undo()
	check(t, d.Buffer(), "")
}

func TestHistoryLimit(t *testing.T) {
	d := NewDoc("")
	d.HistoryLimit = 3
	for i := 0; i < 5; i++ {
		d.Seal()
		typeAll(t, d, "a")
	}
	n := 0
	for d.CanUndo() {
		d.Undo()
		n++
	}
	if n != 3 {
		t.Fatalf("%d undo steps, want 3", n)
	}
	check(t, d.Buffer(), "aa")
}

// GraphemeBreaks shares segmenters through a pool. Run with -race.
func TestGraphemesConcurrent(t *testing.T) {
	done := make(chan bool)
	for g := 0; g < 4; g++ {
		go func() {
			defer func() { done <- true }()
			for i := 0; i < 200; i++ {
				if got := GraphemeBreaks("é👍🏽x", nil); len(got) != 4 {
					t.Errorf("%v", got)
					return
				}
			}
		}()
	}
	for g := 0; g < 4; g++ {
		<-done
	}
}
