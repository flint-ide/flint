package syntax

import (
	"math/rand"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/internal/testdata"
)

func TestTokenize(t *testing.T) {
	spans, st := tokenizeGo(`func f(x int) string { return "a" /* c`, goNormal, nil)
	if st != goBlockComment {
		t.Fatalf("state %v", st)
	}
	kinds := map[Kind]int{}
	for _, s := range spans {
		kinds[s.Kind]++
	}
	if kinds[Keyword] != 2 || kinds[Type] != 2 || kinds[Function] != 1 || kinds[String] != 1 || kinds[Comment] != 1 {
		t.Fatalf("kinds %v", kinds)
	}
}

// Every kind maps to a theme variable Flint knows (settings.ThemeVariables;
// the list is repeated here because nativeui must not depend on Flint's
// package main, and internal/settings is checked by its own tests).
func TestThemeVars(t *testing.T) {
	known := []string{"--fg", "--syn-keyword", "--syn-string", "--syn-number", "--syn-comment", "--syn-function",
		"--syn-type", "--syn-property", "--syn-definition", "--syn-punct"}
	for k := Kind(0); k < NumKinds; k++ {
		if !slices.Contains(known, k.ThemeVar()) {
			t.Errorf("kind %d: %q", k, k.ThemeVar())
		}
	}
	if Kind(200).ThemeVar() != "--fg" {
		t.Error("unknown kind")
	}
}

func bigDoc(t testing.TB) string {
	s := testdata.BigGo()
	if s == "" {
		t.Skip("no Go sources in GOROOT")
	}
	return s
}

// Incremental re-highlighting gives the same spans as highlighting from
// scratch, including edits that open and close block comments.
func TestIncrementalMatchesFull(t *testing.T) {
	src := bigDoc(t)
	b := buffer.New(src[:indexNth(src, '\n', 3000)])
	h := NewGo()
	h.Reset(b)
	h.Update(b.LineCount())
	rng := rand.New(rand.NewSource(1))
	for i := 0; i < 300; i++ {
		l := rng.Intn(b.LineCount())
		ins := []string{"x", "/*", "*/", "`", "\n", "\"", "// "}[rng.Intn(7)]
		col := rng.Intn(len(b.Line(l)) + 1)
		res, err := b.Apply([]buffer.Edit{{From: buffer.Pos{Line: l, Col: col}, To: buffer.Pos{Line: l, Col: col}, Text: ins}})
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range res.Changes {
			h.Changed(c)
		}
		h.Update(b.LineCount())
	}
	full := NewGo()
	full.Reset(b)
	full.Update(b.LineCount())
	for l := 0; l < b.LineCount(); l++ {
		a, f := h.Spans(l), full.Spans(l)
		if len(a)+len(f) > 0 && !reflect.DeepEqual(a, f) {
			t.Fatalf("line %d differs:\n%v\n%v", l, a, f)
		}
	}
}

func indexNth(s string, c byte, n int) int {
	for i := 0; i < len(s); i++ {
		if s[i] == c {
			n--
			if n == 0 {
				return i
			}
		}
	}
	return len(s)
}

// E4: re-highlighting after a one-line edit in the middle of the 50,000-line
// file, 60 lines of viewport. "char" types a letter; "open-comment" opens a
// block comment, so every line below changes state (only the viewport is
// re-tokenized now, the rest lazily).
func BenchmarkE4Rehighlight(b *testing.B) {
	src := bigDoc(b)
	for _, c := range []struct{ name, ins string }{{"char", "x"}, {"open-comment", "/*"}} {
		b.Run(c.name, func(b *testing.B) {
			buf := buffer.New(src)
			h := NewGo()
			h.Reset(buf)
			h.Update(buf.LineCount())
			// The spike edited line 25,000; the generated file differs with
			// the Go version, so take the first line from there on that is
			// outside comments and strings, where "/*" opens a comment.
			mid := buffer.Pos{Line: 25000}
			for l := mid.Line; l < len(h.lines)-1; l++ {
				if h.lines[l].start == goNormal && h.lines[l+1].start == goNormal && !strings.Contains(buf.Line(l), "*/") {
					mid.Line = l
					break
				}
			}
			var elapsed time.Duration
			lines := 0
			b.ResetTimer()
			for b.Loop() {
				res, _ := buf.Apply([]buffer.Edit{{From: mid, To: mid, Text: c.ins}})
				t0 := time.Now()
				for _, ch := range res.Changes {
					h.Changed(ch)
				}
				lines += h.Update(mid.Line + 60)
				elapsed += time.Since(t0)
				// Undo outside the measured part, and re-highlight fully so
				// every iteration starts from the same state.
				end := buffer.Pos{Line: mid.Line, Col: len(c.ins)}
				res, _ = buf.Apply([]buffer.Edit{{From: mid, To: end}})
				for _, ch := range res.Changes {
					h.Changed(ch)
				}
				h.Update(buf.LineCount())
			}
			b.ReportMetric(float64(elapsed.Nanoseconds())/float64(b.N), "rehighlight-ns/op")
			b.ReportMetric(float64(lines)/float64(b.N), "lines/op")
		})
	}
}

// BenchmarkFullTokenize is the cost of a jump to the end of the file: every
// line tokenized once.
func BenchmarkFullTokenize(b *testing.B) {
	buf := buffer.New(bigDoc(b))
	for b.Loop() {
		h := NewGo()
		h.Reset(buf)
		h.Update(buf.LineCount())
	}
}
