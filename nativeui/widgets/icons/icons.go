// Package icons is Flint's icon set for native (Gio) widgets: the Lucide icons
// the web UI draws, as data, painted with Gio clip paths.
//
// The set is the one of the web UI. Flint's named icons are those of
// frontend/src/components/ui/icons.ts (files, search, branch, fork, updown,
// database, pencil, checkbox, ship, cloud, helm, terminal, sum, board,
// workflow, agents, puzzle, dot, star, plus, alert, sparkles; their names are a
// contract with extensions, protocol.md "icon"), drawn like Icon.tsx draws
// them: stroke width 1.6 on Lucide's 24 x 24 grid, round caps and joins, and
// "dot" also filled. The other names are the keys of WunderUI's DEFAULT_ICONS
// that the kit's controls and screens use (chevronDown, check, close, spinner,
// …). The drawing data was extracted from lucide-react 1.87.0 by gen.mjs into
// data.go. Lucide (https://lucide.dev) is ISC licensed, Copyright (c) 2026
// Lucide Icons and Contributors; the icons derived from Feather are MIT
// licensed, Copyright (c) 2013-present Cole Bemis (frontend/node_modules/
// lucide-react/LICENSE has both texts).
package icons

import (
	"image"
	"image/color"
	"sort"
	"sync"

	"gioui.org/f32"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/unit"
)

// Grid is the side of the square the icon data is drawn on.
const Grid = 24

// DefaultStroke is the stroke width on the 24 x 24 grid that Icon.tsx uses
// ("Lucide's default stroke (2) is heavy in a dense IDE; 1.6 stays crisp from
// 12 to 18px").
const DefaultStroke = 1.6

// Icon is a parsed icon. Get returns shared ones; they are read-only.
type Icon struct {
	name   string
	lucide string
	shapes [][]Segment
	filled bool
}

var (
	mu    sync.Mutex
	cache = map[string]*Icon{}
)

// Get returns the icon of a name (see Names), parsed once. ok is false for an
// unknown name, as protocol.md says a panel then shows "puzzle" and an item no
// icon; Or does that.
func Get(name string) (ic *Icon, ok bool) {
	mu.Lock()
	defer mu.Unlock()
	if ic, ok := cache[name]; ok {
		return ic, true
	}
	d, ok := data[name]
	if !ok {
		return nil, false
	}
	ic = &Icon{name: name, lucide: d.lucide, filled: name == "dot"}
	for _, p := range d.paths {
		segs, err := ParsePath(p)
		if err != nil {
			panic(err) // the data is generated and tested
		}
		ic.shapes = append(ic.shapes, segs)
	}
	cache[name] = ic
	return ic, true
}

// Or returns the named icon, or the "puzzle" icon (the web UI's fallback for
// a name Flint doesn't know) when there is none.
func Or(name string) *Icon {
	if ic, ok := Get(name); ok {
		return ic
	}
	ic, _ := Get("puzzle")
	return ic
}

// Names lists the icon names, sorted.
func Names() []string {
	out := make([]string, 0, len(data))
	for n := range data {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Name is the icon's name.
func (ic *Icon) Name() string { return ic.name }

// Lucide is the name of the Lucide icon the data comes from.
func (ic *Icon) Lucide() string { return ic.lucide }

// Shapes are the icon's sub-path groups (one per SVG element) on the 24 x 24 grid.
func (ic *Icon) Shapes() [][]Segment { return ic.shapes }

// Style says how to draw an icon.
type Style struct {
	// Size is the side of the icon (default 18 dp, Icon.tsx's default).
	Size unit.Dp
	// Color is the stroke (and fill) colour.
	Color color.NRGBA
	// Stroke is the stroke width on the 24 x 24 grid (default DefaultStroke).
	Stroke float32
}

// Layout draws the icon at the origin and returns a square of Size.
func (ic *Icon) Layout(gtx layout.Context, st Style) layout.Dimensions {
	size := st.Size
	if size == 0 {
		size = 18
	}
	px := gtx.Dp(size)
	if px <= 0 {
		return layout.Dimensions{}
	}
	stroke := st.Stroke
	if stroke == 0 {
		stroke = DefaultStroke
	}
	scale := float32(px) / Grid
	for _, shape := range ic.shapes {
		if ic.filled {
			func() {
				defer clip.Outline{Path: buildPath(gtx.Ops, shape, scale)}.Op().Push(gtx.Ops).Pop()
				paint.ColorOp{Color: st.Color}.Add(gtx.Ops)
				paint.PaintOp{}.Add(gtx.Ops)
			}()
		}
		func() {
			defer clip.Stroke{Path: buildPath(gtx.Ops, shape, scale), Width: stroke * scale}.Op().Push(gtx.Ops).Pop()
			paint.ColorOp{Color: st.Color}.Add(gtx.Ops)
			paint.PaintOp{}.Add(gtx.Ops)
		}()
	}
	return layout.Dimensions{Size: gtx.Constraints.Constrain(image.Pt(px, px))}
}

// buildPath records segs scaled by scale.
func buildPath(o *op.Ops, segs []Segment, scale float32) clip.PathSpec {
	var p clip.Path
	p.Begin(o)
	sc := func(q f32.Point) f32.Point { return q.Mul(scale) }
	for _, s := range segs {
		switch s.Op {
		case MoveTo:
			p.MoveTo(sc(s.P[0]))
		case LineTo:
			p.LineTo(sc(s.P[0]))
		case QuadTo:
			p.QuadTo(sc(s.P[0]), sc(s.P[1]))
		case CubeTo:
			p.CubeTo(sc(s.P[0]), sc(s.P[1]), sc(s.P[2]))
		case Close:
			p.Close()
		}
	}
	return p.End()
}
