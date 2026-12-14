package icons

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"strings"
	"testing"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/unit"
)

func pts(segs []Segment) string {
	var b strings.Builder
	for _, s := range segs {
		n := map[Op]int{MoveTo: 1, LineTo: 1, QuadTo: 2, CubeTo: 3, Close: 0}[s.Op]
		b.WriteString(map[Op]string{MoveTo: "M", LineTo: "L", QuadTo: "Q", CubeTo: "C", Close: "Z"}[s.Op])
		for i := 0; i < n; i++ {
			b.WriteString(" " + trim(s.P[i].X) + "," + trim(s.P[i].Y))
		}
		b.WriteString(";")
	}
	return b.String()
}

func trim(f float32) string {
	v := math.Round(float64(f)*1000) / 1000
	if v == 0 {
		v = 0 // no "-0"
	}
	return strconv.FormatFloat(v, 'f', -1, 64)
}

func TestParseCommands(t *testing.T) {
	cases := []struct{ d, want string }{
		{"M1 2L3 4", "M 1,2;L 3,4;"},
		{"m1 2 3 4", "M 1,2;L 4,6;"},           // relative; the implicit pair is a lineto
		{"M1,2 3,4 5,6", "M 1,2;L 3,4;L 5,6;"}, // implicit repeats
		{"M0 0H5V5h-5z", "M 0,0;L 5,0;L 5,5;L 0,5;Z;"},
		{"M0 0l1 1l1 1", "M 0,0;L 1,1;L 2,2;"},
		{"M-.5.5", "M -0.5,0.5;"}, // compact numbers
		{"M1.5.5", "M 1.5,0.5;"},  // a second dot starts a new number
		{"M1e1 2E-1", "M 10,0.2;"},
		{"M0 0C1 1 2 2 3 3", "M 0,0;C 1,1 2,2 3,3;"},
		{"M0 0Q1 1 2 0T4 0", "M 0,0;Q 1,1 2,0;Q 3,-1 4,0;"}, // T reflects the control point
		{"M0 0C0 1 1 1 1 0S2 -1 2 0", "M 0,0;C 0,1 1,1 1,0;C 1,-1 2,-1 2,0;"},
		{"M0 0 5 5zl1 0", "M 0,0;L 5,5;Z;M 0,0;L 1,0;"}, // relative to the sub-path start after z
	}
	for _, c := range cases {
		got, err := ParsePath(c.d)
		if err != nil {
			t.Errorf("%q: %v", c.d, err)
			continue
		}
		if s := pts(got); s != c.want {
			t.Errorf("%q:\n got %s\nwant %s", c.d, s, c.want)
		}
	}
}

func TestParseErrors(t *testing.T) {
	for _, d := range []string{"M1", "M0 0X", "M0 0 L1", "5 5", "M0 0 A1 1 0 2 0 1 1"} {
		if segs, err := ParsePath(d); err == nil {
			t.Errorf("%q: no error (%v)", d, segs)
		}
	}
	if _, err := ParsePath(""); err != nil {
		t.Errorf("empty path: %v", err)
	}
}

// A compact arc: flags that touch their neighbours.
func TestParseCompactArc(t *testing.T) {
	a, err := ParsePath("M0 0a2 2 0 0 1 2 2")
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParsePath("M0 0a2 2 0 012 2")
	if err != nil {
		t.Fatal(err)
	}
	if pts(a) != pts(b) {
		t.Errorf("%s != %s", pts(a), pts(b))
	}
}

// arcPoint evaluates a cubic at t.
func cubicAt(p0 f32.Point, s Segment, t float64) (float64, float64) {
	u := 1 - t
	x := u*u*u*float64(p0.X) + 3*u*u*t*float64(s.P[0].X) + 3*u*t*t*float64(s.P[1].X) + t*t*t*float64(s.P[2].X)
	y := u*u*u*float64(p0.Y) + 3*u*u*t*float64(s.P[0].Y) + 3*u*t*t*float64(s.P[1].Y) + t*t*t*float64(s.P[2].Y)
	return x, y
}

func TestArcStaysOnTheCircle(t *testing.T) {
	// A half circle, radius 3, centre (3, 0): from (0,0) to (6,0).
	for _, sweep := range []string{"0", "1"} {
		segs, err := ParsePath("M0 0A3 3 0 0 " + sweep + " 6 0")
		if err != nil {
			t.Fatal(err)
		}
		cx, cy := 3.0, 0.0
		prev := segs[0].P[0]
		n := 0
		for _, s := range segs[1:] {
			if s.Op != CubeTo {
				t.Fatalf("op %v", s.Op)
			}
			for i := 0; i <= 10; i++ {
				x, y := cubicAt(prev, s, float64(i)/10)
				if r := math.Hypot(x-cx, y-cy); math.Abs(r-3) > 0.01 {
					t.Errorf("sweep %s: radius %.4f at %.2f,%.2f", sweep, r, x, y)
				}
				if (sweep == "1") != (y < 0) && i > 0 && i < 10 {
					// sweep=1 is clockwise on screen (y down): through negative y.
					t.Errorf("sweep %s goes the wrong way at %.2f,%.2f", sweep, x, y)
				}
			}
			prev = s.P[2]
			n++
		}
		if n != 2 {
			t.Errorf("a half circle should be 2 quarter curves, got %d", n)
		}
		if prev != f32.Pt(6, 0) {
			t.Errorf("ends at %v", prev)
		}
	}
}

func TestArcRadiusScaledUp(t *testing.T) {
	// Radii too small for the chord are scaled up: a half circle of radius 5.
	segs, err := ParsePath("M0 0A1 1 0 0 1 10 0")
	if err != nil {
		t.Fatal(err)
	}
	x, y := cubicAt(segs[0].P[0], segs[1], 1)
	_ = y
	if x != 5 {
		t.Errorf("first curve ends at x=%v, want the quarter point 5", x)
	}
}

func TestArcWithZeroRadiusIsALine(t *testing.T) {
	segs, _ := ParsePath("M0 0A0 4 0 0 1 3 3")
	if got := pts(segs); got != "M 0,0;L 3,3;" {
		t.Error(got)
	}
}

func TestEveryIconParsesAndStaysOnTheGrid(t *testing.T) {
	for _, name := range Names() {
		ic, ok := Get(name)
		if !ok {
			t.Fatalf("%s: Get failed", name)
		}
		if len(ic.Shapes()) == 0 {
			t.Errorf("%s: no shapes", name)
		}
		for _, shape := range ic.Shapes() {
			if shape[0].Op != MoveTo {
				t.Errorf("%s: a shape doesn't start with a MoveTo", name)
			}
			for _, s := range shape {
				n := map[Op]int{MoveTo: 1, LineTo: 1, QuadTo: 2, CubeTo: 3}[s.Op]
				for i := 0; i < n; i++ {
					p := s.P[i]
					// Lucide keeps every icon inside the 24 grid (control points may stray a little).
					if p.X < -2 || p.X > 26 || p.Y < -2 || p.Y > 26 || p.X != p.X || p.Y != p.Y {
						t.Errorf("%s: point %v off the grid", name, p)
					}
				}
			}
		}
	}
}

// The names of the web UI's icons.ts (ICONS, kept in gen.mjs) must all be there:
// extension manifests name them (site/extensions/protocol.md).
func TestFlintNamedIcons(t *testing.T) {
	flint := map[string]string{
		"files": "files", "search": "search", "branch": "git-branch", "fork": "git-fork", "updown": "arrow-down-up",
		"database": "database", "pencil": "pencil", "checkbox": "square-check", "ship": "ship", "cloud": "cloud",
		"helm": "ship-wheel", "terminal": "square-terminal", "sum": "sigma", "board": "square-kanban",
		"workflow": "workflow", "agents": "sparkles", "puzzle": "puzzle", "dot": "circle-small", "star": "star",
		"plus": "plus", "alert": "triangle-alert", "sparkles": "sparkles",
	}
	for name, lucide := range flint {
		ic, ok := Get(name)
		if !ok {
			t.Errorf("missing Flint icon %q", name)
			continue
		}
		if ic.Lucide() != lucide {
			t.Errorf("%s draws %s, icons.ts maps it to %s", name, ic.Lucide(), lucide)
		}
	}
}

func TestOrFallsBackToPuzzle(t *testing.T) {
	if _, ok := Get("no-such-icon"); ok {
		t.Fatal("unknown icon found")
	}
	if got := Or("no-such-icon").Name(); got != "puzzle" {
		t.Errorf("fallback = %s", got)
	}
}

func TestLayoutSizeAndOps(t *testing.T) {
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Exact(image.Pt(100, 100)), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}}
	gtx.Constraints = layout.Constraints{Max: image.Pt(100, 100)}
	for _, name := range []string{"check", "dot", "branch", "spinner"} {
		d := Or(name).Layout(gtx, Style{Size: 16, Color: color.NRGBA{A: 255}})
		if d.Size != image.Pt(32, 32) {
			t.Errorf("%s: size %v, want 32x32 px for 16 dp at 2 px/dp", name, d.Size)
		}
	}
	// Constrained: the icon never exceeds the maximum.
	gtx.Constraints = layout.Constraints{Max: image.Pt(10, 10)}
	if d := Or("check").Layout(gtx, Style{Size: 16}); d.Size != image.Pt(10, 10) {
		t.Errorf("constrained size %v", d.Size)
	}
	// A zero size draws at the default 18 dp.
	gtx.Constraints = layout.Constraints{Max: image.Pt(100, 100)}
	if d := Or("check").Layout(gtx, Style{}); d.Size != image.Pt(36, 36) {
		t.Errorf("default size %v", d.Size)
	}
}

func BenchmarkLayout(b *testing.B) {
	var ops op.Ops
	gtx := layout.Context{Ops: &ops, Constraints: layout.Constraints{Max: image.Pt(100, 100)}, Metric: unit.Metric{PxPerDp: 1, PxPerSp: 1}}
	ic := Or("branch")
	for i := 0; i < b.N; i++ {
		ops.Reset()
		ic.Layout(gtx, Style{Size: 16})
	}
}
