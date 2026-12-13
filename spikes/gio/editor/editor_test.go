package main

import (
	"math/rand"
	"os"
	"reflect"
	"strings"
	"testing"
	"time"
	"unicode/utf8"
)

func TestApplyMultiCursor(t *testing.T) {
	b := NewBuffer("ab\ncd\nef")
	ends, _ := b.Apply([]Edit{
		{Pos{0, 1}, Pos{0, 1}, "X"},
		{Pos{0, 2}, Pos{0, 2}, "Y\nZ"},
		{Pos{2, 0}, Pos{2, 1}, ""},
	})
	if got := b.Text(); got != "aXbY\nZ\ncd\nf" {
		t.Fatalf("text %q", got)
	}
	want := []Pos{{0, 2}, {1, 1}, {3, 0}}
	if !reflect.DeepEqual(ends, want) {
		t.Fatalf("ends %v want %v", ends, want)
	}
}

func TestTokenize(t *testing.T) {
	toks, st := tokenizeLine(`func f(x int) string { return "a" /* c`, stNormal, nil)
	if st != stBlockComment {
		t.Fatalf("state %v", st)
	}
	kinds := map[Kind]int{}
	for _, tk := range toks {
		kinds[tk.Kind]++
	}
	if kinds[KKeyword] != 2 || kinds[KType] != 2 || kinds[KFunc] != 1 || kinds[KString] != 1 || kinds[KComment] != 1 {
		t.Fatalf("kinds %v", kinds)
	}
}

func bigFile(t testing.TB) string {
	raw, err := os.ReadFile("testdata/big.go")
	if err != nil {
		t.Skip("run `go run . gen` first")
	}
	return string(raw)
}

// Incremental re-highlighting must give the same tokens as tokenizing from
// scratch, including edits that open and close block comments.
func TestIncrementalMatchesFull(t *testing.T) {
	b := NewBuffer(bigFile(t))
	b.Lines = b.Lines[:3000]
	h := NewHighlighter(b)
	h.Update(len(b.Lines))
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		l := rng.Intn(len(b.Lines))
		ins := []string{"x", "/*", "*/", "`", "\n", "\"", "// "}[rng.Intn(7)]
		col := rng.Intn(len(b.Lines[l]) + 1)
		_, changes := b.Apply([]Edit{{Pos{l, col}, Pos{l, col}, ins}})
		for _, c := range changes {
			h.Changed(c)
		}
		h.Update(len(b.Lines))
	}
	full := NewHighlighter(b)
	full.Update(len(b.Lines))
	for l := range b.Lines {
		if !reflect.DeepEqual(h.lines[l].tokens, full.lines[l].tokens) && (len(h.lines[l].tokens)+len(full.lines[l].tokens)) > 0 {
			t.Fatalf("line %d differs:\n%v\n%v", l, h.lines[l].tokens, full.lines[l].tokens)
		}
	}
}

// E4: re-highlighting after a one-line edit in the 50k-line file, viewport of
// 60 lines around the edit. Reported: typical edit, and the worst case of
// opening a block comment (everything below changes, but only the viewport is
// re-tokenized now; the rest lazily on scroll).
func TestE4Rehighlight(t *testing.T) {
	text := bigFile(t)
	for _, c := range []struct{ name, ins string }{{"char", "x"}, {"open-comment", "/*"}} {
		var times []time.Duration
		for rep := 0; rep < 50; rep++ {
			b := NewBuffer(text)
			h := NewHighlighter(b)
			mid := 25000 + rep*10
			h.Update(len(b.Lines) - 1) // everything highlighted
			_, changes := b.Apply([]Edit{{Pos{mid, 0}, Pos{mid, 0}, c.ins}})
			t0 := time.Now()
			for _, ch := range changes {
				h.Changed(ch)
			}
			h.Update(mid + 60)
			times = append(times, time.Since(t0))
		}
		med, worst := medWorst(times)
		t.Logf("E4 %-13s median %v worst %v", c.name, med, worst)
	}
	// Full tokenization of the whole file (what a jump to the end costs once).
	b := NewBuffer(text)
	h := NewHighlighter(b)
	t0 := time.Now()
	h.Update(len(b.Lines) - 1)
	t.Logf("full tokenize of %d lines: %v", len(b.Lines), time.Since(t0))
}

func medWorst(d []time.Duration) (time.Duration, time.Duration) {
	s := append([]time.Duration(nil), d...)
	for i := range s {
		for j := i + 1; j < len(s); j++ {
			if s[j] < s[i] {
				s[i], s[j] = s[j], s[i]
			}
		}
	}
	return s[len(s)/2], s[len(s)-1]
}

func TestSplitKeepsLines(t *testing.T) {
	b := NewBuffer("a\n\nb\n")
	if len(b.Lines) != 4 || strings.Join(b.Lines, "|") != "a||b|" {
		t.Fatalf("%q", b.Lines)
	}
}

// The IME rune-offset table must agree with counting from the start, after
// edits that add and remove lines.
func TestLineRunes(t *testing.T) {
	b := NewBuffer("héllo\n日本\n\nx👍🏽y")
	var lr lineRunes
	lr.reset(b)
	check := func() {
		t.Helper()
		off := 0
		for l, s := range b.Lines {
			for col := 0; col <= len(s); col++ {
				if col < len(s) && !utf8.RuneStart(s[col]) {
					continue
				}
				want := off + utf8.RuneCountInString(s[:col])
				if got := lr.offset(Pos{l, col}); got != want {
					t.Fatalf("offset(%d,%d)=%d want %d", l, col, got, want)
				}
				for _, hint := range []int{0, l, len(b.Lines) - 1} {
					if p := lr.pos(want, hint); p != (Pos{l, col}) {
						t.Fatalf("pos(%d, hint %d)=%v want %v", want, hint, p, Pos{l, col})
					}
				}
			}
			off += utf8.RuneCountInString(s) + 1
		}
	}
	check()
	_, ch := b.Apply([]Edit{{Pos{1, 3}, Pos{1, 3}, "\nzz\n"}})
	for _, c := range ch {
		lr.changed(c)
	}
	check()
	_, ch = b.Apply([]Edit{{Pos{0, 2}, Pos{3, 1}, "Ω"}})
	for _, c := range ch {
		lr.changed(c)
	}
	check()
}
