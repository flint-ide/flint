package main

// Experiment (SPIKE_DRAW=atlas): Gio has no glyph cache. Every frame its GPU
// renderer re-rasterizes every glyph path (gpu/gpu.go: packStencils and
// stencilClips run for all path ops of the frame), which on llvmpipe is most
// of the frame. This mode keeps text out of Gio's path renderer: glyphs of
// the editor's own face (Go Mono, i.e. all ASCII code) are rasterized once on
// the CPU from the font outlines (go-text + x/image/vector), composited into
// one RGBA image per line (cached by line text and token kinds), and drawn
// as a paint.ImageOp, which Gio keeps as a GPU texture while it is used.
// Glyphs from fallback faces (CJK, emoji, Arabic) still go through Gio's
// paths. This is what "own the text renderer" costs in Gio.

import (
	"bytes"
	"image"
	"image/color"
	"image/draw"
	"math"

	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	gtfont "github.com/go-text/typesetting/font"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/vector"
)

const subpix = 4

type glyphKey struct {
	gid uint32
	sub uint8
}

type glyphMask struct {
	mask *image.Alpha
	off  image.Point // top-left relative to the integer dot
}

type lineKey struct {
	sl    *shapedLine
	kinds string
	plain bool
}

type lineImage struct {
	op     paint.ImageOp
	x0     int // image left edge relative to the line's x
	w      int
	frame  int
	others []int // glyph indices not in the image (fallback faces)
}

type glyphCache struct {
	face    *gtfont.Face
	faceIdx uint64
	scale   float32
	glyphs  map[glyphKey]glyphMask
	lines   map[lineKey]*lineImage
	frame   int
	ok      bool
	// stats
	Rasterized, Composed int
}

func newGlyphCache(ls *lineShaper, px float32) *glyphCache {
	gc := &glyphCache{glyphs: map[glyphKey]glyphMask{}, lines: map[lineKey]*lineImage{}}
	face, err := gtfont.ParseTTF(bytes.NewReader(gomono.TTF))
	if err != nil {
		return gc
	}
	gs := ls.shapeSegment("M")
	if len(gs) == 0 {
		return gc
	}
	gc.face = face
	gc.faceIdx = uint64(gs[0].ID) >> 48
	gc.scale = px / float32(face.Upem())
	gc.ok = true
	return gc
}

func (gc *glyphCache) mine(g text.Glyph) bool {
	return gc.ok && uint64(g.ID)>>48 == gc.faceIdx
}

func (gc *glyphCache) glyph(gid uint32, sub uint8) glyphMask {
	k := glyphKey{gid, sub}
	if m, ok := gc.glyphs[k]; ok {
		return m
	}
	gc.Rasterized++
	data, ok := gc.face.GlyphDataOutline(gtfont.GID(gid))
	if !ok || len(data.Segments) == 0 {
		gc.glyphs[k] = glyphMask{}
		return glyphMask{}
	}
	dx := float32(sub) / subpix
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for _, s := range data.Segments {
		for _, a := range s.ArgsSlice() {
			x, y := a.X*gc.scale+dx, -a.Y*gc.scale
			minX, maxX = min(minX, x), max(maxX, x)
			minY, maxY = min(minY, y), max(maxY, y)
		}
	}
	ox, oy := int(math.Floor(float64(minX))), int(math.Floor(float64(minY)))
	w, h := int(math.Ceil(float64(maxX)))-ox, int(math.Ceil(float64(maxY)))-oy
	if w <= 0 || h <= 0 {
		gc.glyphs[k] = glyphMask{}
		return glyphMask{}
	}
	r := vector.NewRasterizer(w, h)
	pt := func(a gtfont.SegmentPoint) (float32, float32) {
		return a.X*gc.scale + dx - float32(ox), -a.Y*gc.scale - float32(oy)
	}
	started := false
	for _, s := range data.Segments {
		switch s.Op {
		case 0: // move
			if started {
				r.ClosePath()
			}
			started = true
			r.MoveTo(pt(s.Args[0]))
		case 1: // line
			r.LineTo(pt(s.Args[0]))
		case 2: // quad
			x1, y1 := pt(s.Args[0])
			x2, y2 := pt(s.Args[1])
			r.QuadTo(x1, y1, x2, y2)
		case 3: // cube
			x1, y1 := pt(s.Args[0])
			x2, y2 := pt(s.Args[1])
			x3, y3 := pt(s.Args[2])
			r.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	r.ClosePath()
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	m := glyphMask{mask: mask, off: image.Pt(ox, oy)}
	gc.glyphs[k] = m
	return m
}

// line returns the cached image of a line's own-face glyphs, colored by
// kinds; baseline at y = ascent within an image of height h.
func (gc *glyphCache) line(sl *shapedLine, kinds []Kind, ascent, h int, plainColor *color.NRGBA) *lineImage {
	kb := make([]byte, len(kinds))
	for i, k := range kinds {
		kb[i] = byte(k)
	}
	key := lineKey{sl, string(kb), plainColor != nil}
	if li, ok := gc.lines[key]; ok {
		li.frame = gc.frame
		return li
	}
	if len(gc.lines) > 1500 {
		for k, v := range gc.lines {
			if gc.frame-v.frame > 2 {
				delete(gc.lines, k)
			}
		}
	}
	gc.Composed++
	li := &lineImage{frame: gc.frame}
	x0 := 0
	w := int(math.Ceil(float64(sl.width))) + 4
	img := image.NewRGBA(image.Rect(0, 0, max(w, 1), h))
	for i, g := range sl.glyphs {
		if !gc.mine(g) {
			li.others = append(li.others, i)
			continue
		}
		x := float32(g.X) / 64
		ix := int(math.Floor(float64(x)))
		sub := uint8((x - float32(ix)) * subpix)
		m := gc.glyph(uint32(g.ID&0xffffffff), sub)
		if m.mask == nil {
			continue
		}
		c := kindColor[KPlain]
		if plainColor != nil {
			c = *plainColor
		} else if i < len(kinds) {
			c = kindColor[kinds[i]]
		}
		p := image.Pt(ix+m.off.X-x0, ascent+m.off.Y)
		draw.DrawMask(img, image.Rectangle{Min: p, Max: p.Add(m.mask.Rect.Size())}, image.NewUniform(c), image.Point{}, m.mask, image.Point{}, draw.Over)
	}
	li.op = paint.NewImageOp(img)
	li.op.Filter = paint.FilterNearest // no mipmaps (opengl.go:1262 would generate them per line)
	li.x0, li.w = x0, w
	gc.lines[key] = li
	return li
}

func (e *Editor) drawLineAtlas(ops *op.Ops, sl *shapedLine, kinds []Kind, x, y, base float32, plain *color.NRGBA) {
	if e.gc == nil {
		e.gc = newGlyphCache(e.ls, e.px)
	}
	asc := int(base - y + 0.5)
	li := e.gc.line(sl, kinds, asc, int(e.lineH), plain)
	ix, iy := int(math.Round(float64(x))), int(math.Round(float64(y)))
	t := op.Offset(image.Pt(ix+li.x0, iy)).Push(ops)
	li.op.Add(ops)
	paint.PaintOp{}.Add(ops)
	t.Pop()
	e.Stats.Groups++
	// Fallback-face glyphs through Gio's paths.
	for _, i := range li.others {
		c := kindColor[KPlain]
		if i < len(kinds) {
			c = kindColor[kinds[i]]
		}
		e.drawGlyphs(ops, sl.glyphs[i:i+1], x, base, c, true)
	}
}
