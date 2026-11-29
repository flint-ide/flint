package main

import (
	"strings"
	"testing"
	"unicode/utf8"
)

func TestStepLog(t *testing.T) {
	big := func(n int, line string) string { return strings.Repeat(line, n/len(line)+1) }
	tests := []struct {
		name   string
		writes []string
		// want is the whole text; with cut, has/lacks are parts it must and
		// must not hold.
		want  string
		cut   bool
		has   []string
		lacks []string
	}{
		{name: "short output is kept whole", writes: []string{"ok  \tflint\t0.1s\n", "FAIL\n"}, want: "ok  \tflint\t0.1s\nFAIL"},
		{name: "escape sequences are dropped", writes: []string{"\x1b[31mFAIL\x1b[0m x\r\n"}, want: "FAIL x"},
		{name: "a secret is redacted", writes: []string{"token ghp_abcdefghijklmnopqrstuvwxyz0123456789 here\n"}, lacks: []string{"ghp_abcdefghijklmnopqrstuvwxyz0123456789"}, has: []string{"token "}},
		{
			name:   "head and tail with the left-out line",
			writes: []string{"--- FAIL: TestEarly (0.00s)\n    secret_test.go:1: ghp_abcdefghijklmnopqrstuvwxyz0123456789\n", big(3*maxStepLog, "ok  \tflint/internal/pkg\t0.01s\n"), "FAIL\tthe end\n"},
			cut:    true,
			has:    []string{"--- FAIL: TestEarly", "KiB left out …", "FAIL\tthe end"},
			lacks:  []string{"ghp_abcdefghijklmnopqrstuvwxyz0123456789"},
		},
		{
			name:   "a cut half line and escape sequence at the tail's start are dropped",
			writes: []string{big(maxStepLogHead, "h\n"), "\x1b[31" + strings.Repeat("x", 2*maxStepLog) + "\n", "last line\n"},
			cut:    true,
			has:    []string{"\n… ", "last line"},
			lacks:  []string{"xxx", "[31"},
		},
		{
			name:   "multi-byte text past the bound without a drop is cut at a rune",
			writes: []string{big(maxStepLogHead, "é\n"), strings.Repeat("é", maxStepLog) + "\n"},
			cut:    true,
			has:    []string{"KiB left out"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := &stepLog{}
			for _, w := range tt.writes {
				l.Write([]byte(w))
			}
			got, cut := l.Text()
			if cut != tt.cut {
				t.Errorf("cut = %v, want %v", cut, tt.cut)
			}
			if tt.want != "" && got != tt.want {
				t.Errorf("Text = %q, want %q", got, tt.want)
			}
			if len(got) > maxStepLog || !utf8.ValidString(got) {
				t.Errorf("Text is %d bytes, valid UTF-8 %v", len(got), utf8.ValidString(got))
			}
			for _, s := range tt.has {
				if !strings.Contains(got, s) {
					t.Errorf("Text lacks %q", s)
				}
			}
			for _, s := range tt.lacks {
				if strings.Contains(got, s) {
					t.Errorf("Text holds %q", s)
				}
			}
		})
	}
}

func TestStepLogTrimsOnlyPastTwiceTheBound(t *testing.T) {
	l := &stepLog{}
	l.Write(make([]byte, maxStepLogHead))
	l.Write([]byte(strings.Repeat("a", 2*maxStepLog)))
	if l.dropped != 0 || len(l.tail) != 2*maxStepLog {
		t.Fatalf("dropped %d, tail %d: trimmed at twice the bound", l.dropped, len(l.tail))
	}
	l.Write([]byte("b"))
	if l.dropped != maxStepLog+1 || len(l.tail) != maxStepLog {
		t.Errorf("dropped %d, tail %d after passing twice the bound", l.dropped, len(l.tail))
	}
}
