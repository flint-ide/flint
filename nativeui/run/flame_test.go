package run

import (
	"reflect"
	"testing"
)

func sampleRoot() *Frame {
	return &Frame{Name: "root", Total: 100, Children: []Frame{
		{Name: "flint/internal/x.(*T).Run", Total: 60, Self: 10, Children: []Frame{{Name: "runtime.mallocgc", Total: 50, Self: 50}}},
		{Name: "main.b", Total: 39, Self: 39},
		{Name: "main.tiny", Total: 1, Self: 1},
	}}
}

func TestLayoutFlameAndHitTest(t *testing.T) {
	root := sampleRoot()
	rects := LayoutFlame(root, nil, 100)
	if len(rects) != 5 || LayoutDepth(rects) != 3 {
		t.Fatalf("rects %d depth %d", len(rects), LayoutDepth(rects))
	}
	if r := rects[3]; r.Frame.Name != "main.b" || r.X != 60 || r.W != 39 || r.Depth != 1 {
		t.Fatalf("main.b %+v", r)
	}
	// Narrower than MinFrameWidth: left out.
	if got := LayoutFlame(root, nil, 40); len(got) != 4 {
		t.Fatalf("tiny frame laid out: %d", len(got))
	}
	zoom := LayoutFlame(root, []int{0}, 100)
	if !zoom[0].Ancestor || zoom[0].W != 100 || zoom[1].Frame.Name != "flint/internal/x.(*T).Run" || zoom[1].W != 100 || zoom[2].W < 83.3 || zoom[2].W > 83.4 {
		t.Fatalf("zoom %+v", zoom)
	}
	if got := LayoutFlame(root, []int{7}, 100); got[0].Ancestor {
		t.Fatal("a stale zoom path is kept")
	}
	hit, ok := HitTest(rects, 70, 20, FlameRow)
	if !ok || hit.Frame.Name != "main.b" || !reflect.DeepEqual(hit.Path, []int{1}) {
		t.Fatalf("hit %+v %v", hit, ok)
	}
	if _, ok := HitTest(rects, 70, -1, FlameRow); ok {
		t.Fatal("hit above")
	}
}

func TestSearchAndValues(t *testing.T) {
	root := sampleRoot()
	s := SearchFrames(root, " MAIN.")
	if len(s.Matched) != 2 || s.Total != 40 {
		t.Fatalf("search %+v", s)
	}
	nested := &Frame{Name: "a", Total: 10, Children: []Frame{{Name: "a", Total: 4}}}
	if got := SearchFrames(nested, "a"); got.Total != 10 {
		t.Fatalf("nested total %d", got.Total)
	}
	for _, c := range []struct {
		v    int64
		unit string
		want string
	}{
		{1_500_000_000, "nanoseconds", "1.5 s"}, {2_340_000, "nanoseconds", "2.34 ms"}, {999, "nanoseconds", "999 ns"},
		{1536, "bytes", "1.5 KB"}, {100, "bytes", "100 B"}, {12345, "count", "12.3k"}, {200, "count", "200"},
	} {
		if got := FormatValue(c.v, c.unit); got != c.want {
			t.Errorf("FormatValue(%d, %s) = %q, want %q", c.v, c.unit, got, c.want)
		}
	}
	if Percent(1, 3) != "33.3%" || Percent(1, 300) != "0.33%" || Percent(0, 0) != "0%" {
		t.Error("percent")
	}
	if ShortName("flint/internal/x.(*T).Run") != "x.(*T).Run" || PackageOf("flint/internal/x.(*T).Run") != "flint/internal/x" {
		t.Error("names")
	}
	if FitLabel("abcdef", 4) != "abc…" || FitLabel("ab", 4) != "ab" || FitLabel("ab", 1) != "" {
		t.Error("fit label")
	}
	if !IsRuntimeFrame("runtime.mallocgc") || IsRuntimeFrame("main.a") {
		t.Error("runtime frame")
	}
	if FrameColor("main.a", DarkFlame) != FrameColor("main.b", DarkFlame) {
		t.Error("one colour per package")
	}
	if FrameAlpha(true, false, false) != 0.3 || FrameAlpha(false, false, true) != 0.55 {
		t.Error("alpha")
	}
}

func TestSortTop(t *testing.T) {
	rows := []TopEntry{{Name: "b", Flat: 1, Cum: 9}, {Name: "a", Flat: 5, Cum: 5}, {Name: "c", Flat: 5, Cum: 6}}
	name := func(rs []TopEntry) (out []string) {
		for _, r := range rs {
			out = append(out, r.Name)
		}
		return out
	}
	if got := name(SortTop(rows, "flat")); !reflect.DeepEqual(got, []string{"c", "a", "b"}) {
		t.Fatalf("flat %v", got)
	}
	if got := name(SortTop(rows, "cum")); !reflect.DeepEqual(got, []string{"b", "c", "a"}) {
		t.Fatalf("cum %v", got)
	}
	if got := name(SortTop(rows, "name")); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("name %v", got)
	}
}
