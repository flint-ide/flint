package coverage

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const source = `package a

func Half(n int) int {
	if n > 10 {
		return n / 2
	}
	// a comment
	return n
}

func Never() { println("x") }
`

// The blocks `go tool cover` writes for source when only Half(1) runs.
const profile = `mode: set
example.com/m/a/a.go:3.22,4.12 1 1
example.com/m/a/a.go:4.12,6.3 1 0
example.com/m/a/a.go:8.2,8.10 1 1
example.com/m/a/a.go:11.14,11.31 1 0
`

func load(t *testing.T, profile string, started time.Time) (*Report, string, error) {
	t.Helper()
	root := t.TempDir()
	file := filepath.Join(root, "a", "a.go")
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(source), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(root, "cover.out")
	if err := os.WriteFile(out, []byte(profile), 0o644); err != nil {
		t.Fatal(err)
	}
	r, err := LoadGo(out, root, started, func(p string) string {
		if rel, ok := strings.CutPrefix(p, "example.com/m/"); ok {
			return filepath.Join(root, rel)
		}
		return ""
	})
	return r, file, err
}

func later() time.Time { return time.Now().Add(time.Minute) }

func TestLoad(t *testing.T) {
	r, file, err := load(t, profile, later())
	if err != nil {
		t.Fatal(err)
	}
	if want := []File{{Path: file, Statements: 4, Covered: 2}}; !slices.Equal(r.Files(), want) {
		t.Errorf("files = %v, want %v", r.Files(), want)
	}
	// Line 3 is only a brace of the block, line 4 not part of the body it opens.
	want := []Mark{{4, Covered}, {5, Uncovered}, {8, Covered}, {11, Uncovered}}
	if got := r.Marks(file, source); !slices.Equal(got, want) {
		t.Errorf("marks = %v, want %v", got, want)
	}
	if got := r.Marks(file+"x", source); len(got) != 0 {
		t.Errorf("marks of a file without coverage = %v", got)
	}
}

func TestLoadMergesTestBinaries(t *testing.T) {
	r, file, err := load(t, profile+strings.TrimPrefix(strings.ReplaceAll(profile, " 0\n", " 3\n"), "mode: set\n"), later())
	if err != nil {
		t.Fatal(err)
	}
	if want := []File{{Path: file, Statements: 4, Covered: 4}}; !slices.Equal(r.Files(), want) {
		t.Errorf("files = %v, want %v", r.Files(), want)
	}
}

func TestLoadLeavesOut(t *testing.T) {
	for name, line := range map[string]string{
		"an unknown package":    "example.org/other/b.go:1.1,2.2 1 1\n",
		"a file outside root":   "example.com/m/../../b.go:1.1,2.2 1 1\n",
		"a file without a body": "example.com/m/a/a.go:3.22,3.22 0 0\n",
	} {
		t.Run(name, func(t *testing.T) {
			r, _, err := load(t, "mode: set\n"+line, later())
			if err != nil {
				t.Fatal(err)
			}
			if len(r.Files()) != 0 {
				t.Errorf("files = %v", r.Files())
			}
		})
	}
}

func TestLoadRefuses(t *testing.T) {
	for name, text := range map[string]string{
		"empty text": "hello\n", "a broken line": "mode: set\nexample.com/m/a/a.go 1\n",
	} {
		if _, _, err := load(t, text, later()); err == nil {
			t.Errorf("%s: no error", name)
		}
	}
}

// A file saved while the tests ran may not be what they saw.
func TestFileChangedDuringTheRunHasNoLines(t *testing.T) {
	r, file, err := load(t, profile, time.Now().Add(-time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if len(r.Files()) != 1 {
		t.Errorf("files = %v, want the totals", r.Files())
	}
	if got := r.Marks(file, source); len(got) != 0 {
		t.Errorf("marks = %v", got)
	}
}

func TestMarksFollowEdits(t *testing.T) {
	r, file, err := load(t, profile, later())
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		content string
		want    []Mark
	}{
		"lines added above": {strings.Replace(source, "package a\n", "package a\n\nvar X = 1\nvar Y = 2\n", 1),
			[]Mark{{7, Covered}, {8, Uncovered}, {11, Covered}, {14, Uncovered}}},
		"an uncovered line edited": {strings.Replace(source, "n / 2", "n / 3", 1),
			[]Mark{{4, Covered}, {8, Covered}, {11, Uncovered}}},
		"lines removed": {strings.Replace(source, "\t// a comment\n", "", 1),
			[]Mark{{4, Covered}, {5, Uncovered}, {7, Covered}, {10, Uncovered}}},
		"CRLF":      {strings.ReplaceAll(source, "\n", "\r\n"), []Mark{{4, Covered}, {5, Uncovered}, {8, Covered}, {11, Uncovered}}},
		"all gone":  {"", []Mark{}},
		"rewritten": {"package b\n\nfunc Other() {}\n", []Mark{}},
	} {
		if got := r.Marks(file, c.content); !slices.Equal(got, c.want) {
			t.Errorf("%s: marks = %v, want %v", name, got, c.want)
		}
	}
}

func TestLineMarksPartial(t *testing.T) {
	// `if a() { b() }` on one line: the condition ran, the body did not.
	line := "\tif a() { b() }"
	got := blockMarks(line, []block{{1, 2, 1, 9, 1, true}, {1, 9, 1, 16, 1, false}})
	if want := []Mark{{1, Partial}}; !slices.Equal(got, want) {
		t.Errorf("marks = %v, want %v", got, want)
	}
	// Positions past the text are clamped.
	if got := blockMarks("x", []block{{1, 9, 7, 9, 1, true}, {0, 0, 0, 0, 1, true}}); len(got) != 0 {
		t.Errorf("marks = %v", got)
	}
}

func TestMarksThroughASymbolicLink(t *testing.T) {
	r, file, err := load(t, profile, later())
	if err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(file), link); err != nil {
		t.Skip(err)
	}
	if got := r.Marks(filepath.Join(link, "a.go"), source); len(got) != 4 {
		t.Errorf("marks = %v", got)
	}
}
