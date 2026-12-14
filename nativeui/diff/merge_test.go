package diff

import (
	"reflect"
	"strings"
	"testing"

	"flint/nativeui/editor/buffer"
)

// Ported from frontend/src/lib/mergeConflicts.test.ts, with 0-based lines.

var merged = strings.Join([]string{"a", "<<<<<<< HEAD", "ours", "=======", "theirs", ">>>>>>> feature", "b",
	"<<<<<<< HEAD", "x", "||||||| base", "o", "=======", ">>>>>>> feature", "z"}, "\n")

func lines(s string) MergeLines { return MergeLines(strings.Split(s, "\n")) }

// apply applies ReplaceEdit's edit to text through a buffer.
func apply(t *testing.T, text string, c Conflict, ls []string) string {
	t.Helper()
	b := buffer.New(text)
	if _, err := b.Apply([]buffer.Edit{c.ReplaceEdit(lines(text), ls)}); err != nil {
		t.Fatal(err)
	}
	return b.Text()
}

func TestMarkerKind(t *testing.T) {
	for s, want := range map[string]byte{
		"<<<<<<< HEAD": '<', "<<<<<<<": '<', "||||||| merged common ancestors": '|', "=======": '=', "=======\r": '=',
		">>>>>>> abc123 (Fix it)": '>', "======= x": 0, "<<<<<<<< HEAD": 0, "<<<<<<<HEAD": 0, "====": 0,
	} {
		if got := MarkerKind(s); got != want {
			t.Errorf("MarkerKind(%q) = %q, want %q", s, got, want)
		}
	}
}

func TestFindConflicts(t *testing.T) {
	got := FindConflicts(lines(merged))
	want := []Conflict{{Open: 1, Base: -1, Sep: 3, Close: 5}, {Open: 7, Base: 9, Sep: 11, Close: 12}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	for _, s := range []string{"Title\n=======\n\ntext", "<<<<<<< HEAD\nx\n=======\ny"} {
		if cs := FindConflicts(lines(s)); len(cs) != 0 {
			t.Errorf("%q: found %+v", s, cs)
		}
	}
	restart := "<<<<<<< HEAD\nstray\n<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> b"
	if got := FindConflicts(lines(restart)); !reflect.DeepEqual(got, []Conflict{{Open: 2, Base: -1, Sep: 4, Close: 6}}) {
		t.Errorf("restart: %+v", got)
	}
}

func TestResolve(t *testing.T) {
	cs := FindConflicts(lines(merged))
	first, second := cs[0].Text(lines(merged)), cs[1].Text(lines(merged))
	if !reflect.DeepEqual(first, ConflictText{Current: []string{"ours"}, Incoming: []string{"theirs"}}) {
		t.Errorf("first: %+v", first)
	}
	if !reflect.DeepEqual(second, ConflictText{Current: []string{"x"}, Base: []string{"o"}, Incoming: []string{}}) {
		t.Errorf("second: %+v", second)
	}
	for how, want := range map[Resolution][]string{
		AcceptCurrent: {"ours"}, AcceptIncoming: {"theirs"},
		AcceptBoth: {"ours", "theirs"}, AcceptBothIncomingFirst: {"theirs", "ours"},
	} {
		if got := first.Resolved(how); !reflect.DeepEqual(got, want) {
			t.Errorf("Resolved(%d) = %q, want %q", how, got, want)
		}
	}
	if got, want := apply(t, merged, cs[0], []string{"ours", "theirs"}),
		strings.Replace(merged, "<<<<<<< HEAD\nours\n=======\ntheirs\n>>>>>>> feature\n", "ours\ntheirs\n", 1); got != want {
		t.Errorf("replace: got %q, want %q", got, want)
	}
	c := Conflict{Open: 1, Base: -1, Sep: 2, Close: 3}
	if got := apply(t, "a\n<<<<<<< H\n=======\n>>>>>>> f\nb", c, nil); got != "a\nb" {
		t.Errorf("empty resolution: %q", got)
	}
	if got := apply(t, "a\n<<<<<<< H\n=======\n>>>>>>> f", c, nil); got != "a" {
		t.Errorf("empty resolution at the end: %q", got)
	}
	if got := apply(t, "a\n<<<<<<< H\nx\n=======\n>>>>>>> f", Conflict{Open: 1, Base: -1, Sep: 3, Close: 4}, []string{"x"}); got != "a\nx" {
		t.Errorf("last block: %q", got)
	}
}

func TestConflictNavigation(t *testing.T) {
	cs := FindConflicts(lines(merged))
	for _, tt := range []struct{ line, want int }{{0, -1}, {3, 0}, {12, 1}} {
		if got := ConflictAt(cs, tt.line); got != tt.want {
			t.Errorf("ConflictAt(%d) = %d, want %d", tt.line, got, tt.want)
		}
	}
	for _, tt := range []struct{ line, dir, want int }{{0, 1, 0}, {1, 1, 1}, {8, 1, 0}, {13, -1, 1}, {8, -1, 0}, {2, -1, 1}} {
		if got := NextConflict(cs, tt.line, tt.dir); got != tt.want {
			t.Errorf("NextConflict(%d, %d) = %d, want %d", tt.line, tt.dir, got, tt.want)
		}
	}
	if NextConflict(nil, 3, 1) != -1 || TargetConflict(nil, 0) != -1 {
		t.Error("no conflicts")
	}
	if TargetConflict(cs, 3) != 0 || TargetConflict(cs, 6) != 1 || TargetConflict(cs, 13) != 0 {
		t.Error("TargetConflict")
	}
	if ConflictCount(0, -1) != "No conflicts left" || ConflictCount(2, 1) != "Conflict 2 of 2" || ConflictCount(1, -1) != "1 conflict" || ConflictCount(3, -1) != "3 conflicts" {
		t.Error("ConflictCount")
	}
}

func TestMinimalChange(t *testing.T) {
	for _, tt := range []struct {
		a, b     string
		from, to int
		ins      string
	}{
		{"hello world", "hello brave world", 6, 6, "brave "},
		{"abc", "ac", 1, 2, ""},
		{"aé", "aè", 1, 3, "è"}, // é and è share their first byte: whole runes only
		{"xx", "xxx", 2, 2, "x"},
	} {
		from, to, ins, ok := MinimalChange(tt.a, tt.b)
		if !ok || from != tt.from || to != tt.to || ins != tt.ins {
			t.Errorf("MinimalChange(%q, %q) = %d %d %q %v", tt.a, tt.b, from, to, ins, ok)
		}
		if got := tt.a[:from] + ins + tt.a[to:]; got != tt.b {
			t.Errorf("applied: %q", got)
		}
	}
	if _, _, _, ok := MinimalChange("same", "same"); ok {
		t.Error("equal texts")
	}
	if p := PosAt("ab\ncd\ne", 4); p != (buffer.Pos{Line: 1, Col: 1}) {
		t.Errorf("PosAt: %+v", p)
	}
}
