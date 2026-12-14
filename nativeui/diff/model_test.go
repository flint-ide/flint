package diff

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"flint/internal/git"
	"flint/internal/textdiff"
	"flint/internal/workspace"
)

func hunk(fromA, toA, fromB, toB int) textdiff.Hunk {
	return textdiff.Hunk{FromA: fromA, ToA: toA, FromB: fromB, ToB: toB}
}

// Ported from frontend/src/lib/diff.test.ts (foldsFor).
func TestFoldsFor(t *testing.T) {
	opts := CollapseOptions{Margin: 3, MinSize: 6}
	for _, tt := range []struct {
		name  string
		hunks []textdiff.Hunk
		lines int
		want  []Fold
	}{
		{"margins around a change", []textdiff.Hunk{hunk(15, 16, 15, 16)}, 30, []Fold{{0, 0, 12}, {19, 19, 11}}},
		{"side B shifted by an insertion", []textdiff.Hunk{hunk(2, 2, 2, 5)}, 20, []Fold{{5, 8, 15}}},
		{"short stretches stay", []textdiff.Hunk{hunk(3, 4, 3, 4)}, 8, nil},
		{"identical file folds entirely", nil, 10, []Fold{{0, 0, 10}}},
	} {
		if got := FoldsFor(tt.hunks, tt.lines, opts); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("%s: got %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

func numbered(n int, edit map[int]string) string {
	var ls []string
	for i := range n {
		if s, ok := edit[i]; ok {
			if s != "" {
				ls = append(ls, s)
			}
			continue
		}
		ls = append(ls, fmt.Sprintf("line %d", i))
	}
	return strings.Join(ls, "\n")
}

func TestRowsSideBySide(t *testing.T) {
	// Line 2 changed, line 5 deleted, two lines inserted after 7.
	a := "a\nb\nc\nd\ne\nf\ng\nh"
	b := "a\nb\nC\nd\ne\ng\nh\nx\ny"
	m := Compare(a, b, CollapseOptions{Margin: 3, MinSize: 100})
	var got []string
	for _, r := range m.Rows(SideBySide) {
		got = append(got, fmt.Sprintf("%d:%d/%d", r.Kind, r.A, r.B))
	}
	want := []string{"0:0/0", "0:1/1", "1:2/2", "0:3/3", "0:4/4", "1:5/-1", "0:6/5", "0:7/6", "1:-1/7", "1:-1/8"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("rows %v\nwant %v", got, want)
	}
	if s := m.HunkStarts(SideBySide); !reflect.DeepEqual(s, []int{2, 5, 8}) {
		t.Errorf("starts %v", s)
	}
	// Unified: deleted line, then inserted line.
	var uni []string
	for _, r := range m.Rows(Unified) {
		uni = append(uni, fmt.Sprintf("%d/%d", r.A, r.B))
	}
	if want := []string{"0/0", "1/1", "2/-1", "-1/2", "3/3", "4/4", "5/-1", "6/5", "7/6", "-1/7", "-1/8"}; !reflect.DeepEqual(uni, want) {
		t.Errorf("unified %v\nwant %v", uni, want)
	}
	if got := m.RowOfLine(Unified, SideB, 6); got != 8 {
		t.Errorf("RowOfLine = %d", got)
	}
	if st := m.Stat(); st.Added != 3 || st.Deleted != 2 {
		t.Errorf("stat %+v", st)
	}
}

func TestRowsFoldAndExpand(t *testing.T) {
	a := numbered(40, nil)
	b := numbered(40, map[int]string{20: "changed"})
	m := Compare(a, b, DefaultCollapse)
	if len(m.Folds) != 2 {
		t.Fatalf("folds %+v", m.Folds)
	}
	rows := m.Rows(SideBySide)
	// fold(0..16) + 3 + change + 3 + fold(24..39)
	if len(rows) != 1+3+1+3+1 || rows[0].Kind != RowFold || rows[8].Kind != RowFold || rows[4].Kind != RowChanged {
		t.Fatalf("rows %+v", rows)
	}
	if got := m.RowOfLine(SideBySide, SideA, 10); got != 0 {
		t.Errorf("a folded line maps to its fold row, got %d", got)
	}
	m.Expand(rows[0].Fold)
	rows = m.Rows(SideBySide)
	if len(rows) != 17+3+1+3+1 || rows[0].Kind != RowContext || rows[16].A != 16 {
		t.Fatalf("after expanding: %d rows", len(rows))
	}
	m.ExpandAll()
	if len(m.Rows(SideBySide)) != 40 {
		t.Errorf("all expanded: %d rows", len(m.Rows(SideBySide)))
	}
}

func TestInlineRanges(t *testing.T) {
	m := Compare("x := foo(a)\nkeep", "x := bar(a, b)\nkeep", DefaultCollapse)
	if len(m.Hunks) != 1 || len(m.Hunks[0].Inline) == 0 {
		t.Fatalf("hunks %+v", m.Hunks)
	}
	text := func(side Side, line int) []string {
		src := m.A
		if side == SideB {
			src = m.B
		}
		var out []string
		for _, r := range m.Inline(side, line) {
			out = append(out, src[line][r.From:r.To])
		}
		return out
	}
	if got := text(SideA, 0); !reflect.DeepEqual(got, []string{"foo"}) {
		t.Errorf("A: %q", got)
	}
	if got := text(SideB, 0); !reflect.DeepEqual(got, []string{"bar", ", b"}) {
		t.Errorf("B: %q", got)
	}
}

func TestUTF16Pos(t *testing.T) {
	// "é" is one UTF-16 unit and two bytes; "😀" two units and four bytes.
	ls := []string{"é😀x", "yz"}
	for _, tt := range []struct{ off, line, col int }{
		{0, 0, 0}, {1, 0, 2}, {3, 0, 6}, {4, 0, 7}, {5, 1, 0}, {6, 1, 1}, {99, 1, 2},
	} {
		if l, c := utf16Pos(ls, tt.off); l != tt.line || c != tt.col {
			t.Errorf("utf16Pos(%d) = %d,%d want %d,%d", tt.off, l, c, tt.line, tt.col)
		}
	}
	// A range across a line break splits into per-line pieces.
	m := &Model{inline: [2]map[int][]ByteRange{{}, {}}}
	m.addInline(SideA, []string{"abc", "de"}, 10, 1, 5)
	if got := m.Inline(SideA, 10); !reflect.DeepEqual(got, []ByteRange{{1, 3}}) {
		t.Errorf("line 10: %v", got)
	}
	if got := m.Inline(SideA, 11); !reflect.DeepEqual(got, []ByteRange{{0, 1}}) {
		t.Errorf("line 11: %v", got)
	}
}

func TestNextHunk(t *testing.T) {
	starts := []int{2, 10, 30}
	for _, tt := range []struct{ row, dir, want int }{
		{0, 1, 0}, {2, 1, 1}, {30, 1, 0}, {31, -1, 2}, {10, -1, 0}, {1, -1, 2},
	} {
		if got := NextHunk(starts, tt.row, tt.dir); got != tt.want {
			t.Errorf("NextHunk(%d, %d) = %d, want %d", tt.row, tt.dir, got, tt.want)
		}
	}
	if NextHunk(nil, 0, 1) != -1 {
		t.Error("no hunks")
	}
}

// fakeDiff serves revisions from a map keyed "rev:path", and working files.
type fakeDiff struct {
	revs    map[string]git.Revision
	working map[string]workspace.FileContent
	calls   []string
}

func (f *fakeDiff) FileAt(dir, rev, path string) (git.Revision, error) {
	f.calls = append(f.calls, dir+" "+rev+" "+path)
	if r, ok := f.revs[rev+":"+path]; ok {
		return r, nil
	}
	if rev == "bad" {
		return git.Revision{}, errors.New("bad revision")
	}
	return git.Revision{}, nil
}

func (f *fakeDiff) ReadFile(path string) (workspace.FileContent, error) {
	if c, ok := f.working[path]; ok {
		return c, nil
	}
	return workspace.FileContent{}, errors.New("no such file")
}

func TestLoad(t *testing.T) {
	f := &fakeDiff{
		revs:    map[string]git.Revision{"HEAD:/r/a.go": {Exists: true, Content: "x\r\ny"}, "abc^:/r/old.go": {Exists: true, Content: "o"}, "abc:/r/a.go": {Exists: true, Content: "n"}},
		working: map[string]workspace.FileContent{"/r/a.go": {Content: "x\ny\nz"}, "/r/big": {TooLarge: true}},
	}
	s, err := Load(f, Request{RepoRoot: "/r", Path: "/r/a.go"})
	if err != nil || s.Base != "x\ny" || s.Current != "x\ny\nz" || s.Note != "" {
		t.Fatalf("working tree: %+v %v", s, err)
	}
	s, err = Load(f, Request{RepoRoot: "/r", Path: "/r/a.go", BasePath: "/r/old.go", BaseRev: "abc^", Rev: "abc"})
	if err != nil || s.Base != "o" || s.Current != "n" {
		t.Fatalf("revisions: %+v %v (calls %v)", s, err, f.calls)
	}
	if s, _ := Load(f, Request{RepoRoot: "/r", Path: "/r/big"}); s.Note != BinaryNote {
		t.Errorf("too large: %+v", s)
	}
	if s, err := Load(f, Request{RepoRoot: "/r", Path: "/r/gone.go"}); err != nil || s.Current != "" {
		t.Errorf("deleted in the working tree reads as empty: %+v %v", s, err)
	}
	if _, err := Load(f, Request{RepoRoot: "/r", Path: "/r/a.go", BaseRev: "bad"}); err == nil {
		t.Error("an error from the backend must come through")
	}
}

func TestRequests(t *testing.T) {
	c := git.FileCommit{Commit: git.Commit{Hash: "0123456789abcdef"}, Path: "new.go", OrigPath: "old.go", Kind: git.Renamed}
	r := CommitRequest("/repo", c)
	want := Request{RepoRoot: "/repo", Path: "/repo/new.go", BasePath: "/repo/old.go", BaseRev: "0123456789abcdef^", Rev: "0123456789abcdef", BaseLabel: "0123456^", Label: "0123456"}
	if r != want {
		t.Errorf("CommitRequest = %+v", r)
	}
	r = CompareWithCurrentRequest("/repo", "0123456789abcdef", "old.go", "/repo/new.go")
	if r.BaseRev != "0123456789abcdef" || r.Rev != "" || r.BasePath != "/repo/old.go" || r.Label != "Working tree" || r.BaseLabel != "0123456" {
		t.Errorf("CompareWithCurrentRequest = %+v", r)
	}
	if b, c := (Request{}).Labels(); b != "HEAD" || c != "Working tree" {
		t.Errorf("labels %q %q", b, c)
	}
	if b, c := (Request{BaseRev: ":1", Rev: "abcdef0123"}).Labels(); b != ":1" || c != "abcdef0" {
		t.Errorf("labels %q %q", b, c)
	}
	if got := (Request{RepoRoot: "/repo", Path: "/repo/a/b.go"}).Rel(); got != "a/b.go" {
		t.Errorf("Rel %q", got)
	}
	if got := (Request{RepoRoot: "/repo", Path: "/repository/x"}).Rel(); got != "/repository/x" {
		t.Errorf("Rel outside %q", got)
	}
	if CommitCount(1) != "1 commit" || CommitCount(3) != "3 commits" || CommitCount(HistoryLimit) != "500+ commits" {
		t.Error("CommitCount")
	}
	if KindLetter(git.Modified) != "" || KindLetter(git.Added) != "A" || KindLetter(git.Renamed) != "R" {
		t.Error("KindLetter")
	}
	if FormatDateTime(0) != "" || len(FormatDateTime(1700000000)) != len("2006-01-02 15:04") {
		t.Error("FormatDateTime")
	}
	if !ChangedOnDisk(fmt.Errorf("wrapped: %w", git.ErrChangedOnDisk)) || ChangedOnDisk(errors.New("other")) || ChangedOnDisk(nil) {
		t.Error("ChangedOnDisk")
	}
}

func TestColours(t *testing.T) {
	bg := rgba(20, 21, 24, 255)
	c := rgba(248, 113, 113, 26)
	if got := over(bg, c); got != rgba(43, 30, 33, 255) {
		t.Errorf("over = %v", got)
	}
	// Linear-light blending with tint's alpha comes back near the sRGB result.
	tc := tint(c, bg)
	if tc.A >= c.A {
		t.Errorf("tint must lower the alpha over a dark background: %v", tc)
	}
}
