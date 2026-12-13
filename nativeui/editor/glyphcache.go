package editor

// Own glyph rendering. Gio has no cache of rasterized glyphs: every frame its
// GPU renderer encodes, packs and rasterizes every text path again
// (gpu/gpu.go, packStencils and stencilClips), which on a software renderer
// (llvmpipe) was most of the frame in the phase-0 spike (typing p95 39–50 ms
// with Gio's own text, 6–9 ms with this cache). So glyphs of the editor's
// monospace face are rasterized once on the CPU from the font outlines
// (go-text outlines, x/image/vector), composited into one RGBA image per line
// (per tile of a long line), and drawn as a paint.ImageOp with FilterNearest
// (the default linear filter makes Gio generate mipmaps for every new line
// texture: gpu/internal/opengl/opengl.go). Glyphs from fallback faces (CJK,
// emoji, Arabic) still go through Gio's paths.
//
// GlyphCache (the masks) is shared between editors and safe for concurrent
// use; the line images are per editor.

import (
	"image"
	"image/color"
	"image/draw"
	"math"
	"sort"
	"sync"

	giofont "gioui.org/font"
	"gioui.org/op"
	"gioui.org/op/paint"
	"gioui.org/text"
	gtfont "github.com/go-text/typesetting/font"
	ot "github.com/go-text/typesetting/font/opentype"
	"golang.org/x/image/vector"
)

// TODO: antialiasing is grayscale without hinting, and colour (COLR or
// bitmap) glyphs of the main face are not drawn by the cache (fallback emoji
// faces go through Gio, which draws them). Masks are composited in sRGB
// values, not linear light.

// subpix is the number of horizontal subpixel positions a glyph is
// rasterized at.
const subpix = 4

type maskKey struct {
	gid  uint32
	ppem int32 // pixels per em in 26.6 fixed point
	sub  uint8
}

type glyphMask struct {
	mask *image.Alpha // nil for a glyph without ink
	off  image.Point  // top-left relative to the integer pen position on the baseline
}

// GlyphCache rasterizes and keeps the glyphs of one font face, at any size.
// Masks are immutable once made, so editors on different goroutines (several
// windows) can share one cache. The zero value is not usable; see
// NewGlyphCache.
type GlyphCache struct {
	mu    sync.Mutex
	face  *gtfont.Face // go-text faces are not safe for concurrent use: guarded by mu
	upem  float32
	cur   map[maskKey]glyphMask
	old   map[maskKey]glyphMask
	limit int
	// rasterized counts glyphs rasterized (statistics, tests).
	rasterized int
}

// DefaultGlyphLimit is the number of glyph masks a GlyphCache keeps per
// generation (it keeps two): about 2 MB of masks at 13 px.
const DefaultGlyphLimit = 8192

// NewGlyphCache returns a cache for face, keeping up to limit masks per
// generation (0 means DefaultGlyphLimit).
func NewGlyphCache(face giofont.FontFace, limit int) *GlyphCache {
	if limit <= 0 {
		limit = DefaultGlyphLimit
	}
	gc := &GlyphCache{cur: map[maskKey]glyphMask{}, limit: limit}
	if face.Face != nil {
		gc.face = face.Face.Face()
		if gc.face != nil {
			gc.upem = float32(gc.face.Upem())
		}
	}
	return gc
}

// nominal returns the face's glyph id for r.
func (gc *GlyphCache) nominal(r rune) (uint32, bool) {
	if gc.face == nil {
		return 0, false
	}
	gc.mu.Lock()
	defer gc.mu.Unlock()
	g, ok := gc.face.NominalGlyph(r)
	return uint32(g), ok
}

func (gc *GlyphCache) glyph(k maskKey) glyphMask {
	gc.mu.Lock()
	defer gc.mu.Unlock()
	if m, ok := gc.cur[k]; ok {
		return m
	}
	m, ok := gc.old[k]
	if !ok {
		m = gc.rasterize(k)
	}
	if len(gc.cur) >= gc.limit {
		gc.old, gc.cur = gc.cur, make(map[maskKey]glyphMask, gc.limit)
	}
	gc.cur[k] = m
	return m
}

func (gc *GlyphCache) rasterize(k maskKey) glyphMask {
	gc.rasterized++
	data, ok := gc.face.GlyphDataOutline(gtfont.GID(k.gid))
	if !ok || len(data.Segments) == 0 || gc.upem == 0 {
		return glyphMask{}
	}
	scale := float32(k.ppem) / 64 / gc.upem
	dx := float32(k.sub) / subpix
	minX, minY := float32(math.MaxFloat32), float32(math.MaxFloat32)
	maxX, maxY := float32(-math.MaxFloat32), float32(-math.MaxFloat32)
	for i := range data.Segments {
		for _, a := range data.Segments[i].ArgsSlice() {
			x, y := a.X*scale+dx, -a.Y*scale
			minX, maxX = min(minX, x), max(maxX, x)
			minY, maxY = min(minY, y), max(maxY, y)
		}
	}
	ox, oy := int(math.Floor(float64(minX))), int(math.Floor(float64(minY)))
	w, h := int(math.Ceil(float64(maxX)))-ox, int(math.Ceil(float64(maxY)))-oy
	if w <= 0 || h <= 0 {
		return glyphMask{}
	}
	r := vector.NewRasterizer(w, h)
	pt := func(a ot.SegmentPoint) (float32, float32) {
		return a.X*scale + dx - float32(ox), -a.Y*scale - float32(oy)
	}
	started := false
	for _, s := range data.Segments {
		switch s.Op {
		case ot.SegmentOpMoveTo:
			if started {
				r.ClosePath()
			}
			started = true
			r.MoveTo(pt(s.Args[0]))
		case ot.SegmentOpLineTo:
			r.LineTo(pt(s.Args[0]))
		case ot.SegmentOpQuadTo:
			x1, y1 := pt(s.Args[0])
			x2, y2 := pt(s.Args[1])
			r.QuadTo(x1, y1, x2, y2)
		case ot.SegmentOpCubeTo:
			x1, y1 := pt(s.Args[0])
			x2, y2 := pt(s.Args[1])
			x3, y3 := pt(s.Args[2])
			r.CubeTo(x1, y1, x2, y2, x3, y3)
		}
	}
	r.ClosePath()
	mask := image.NewAlpha(image.Rect(0, 0, w, h))
	r.Draw(mask, mask.Bounds(), image.Opaque, image.Point{})
	return glyphMask{mask: mask, off: image.Pt(ox, oy)}
}

// faceOf returns the face index Gio's shaper encoded in a glyph id. Gio packs
// a GlyphID as face index (top 16 bits), ppem (16 bits) and glyph id (low 32
// bits): newGlyphID in text/shaper.go. The layout is unexported, so the
// editor checks it once against the font (Editor.metrics) and falls back to
// Gio's paths if it does not hold.
// TODO: ask upstream for an exported way to tell a glyph's face.
func faceOf(id text.GlyphID) int { return int(uint64(id) >> 48) }

func gidOf(id text.GlyphID) uint32 { return uint32(uint64(id) & (1<<32 - 1)) }

// tileW is the widest line image; longer lines are cut into tiles, and only
// visible tiles are made (GPU textures have a maximum size).
const tileW = 1024

// lineImagesBudget bounds the memory of an editor's line images.
const lineImagesBudget = 32 << 20

type lineKey struct {
	sl     *shapedLine
	kinds  string // one byte per glyph; empty for a single colour
	color  color.NRGBA
	tile   int
	ascent int
	height int
	ppem   int32
}

type lineImage struct {
	op    paint.ImageOp
	frame int
	bytes int
}

// lineImages is an editor's cache of composited line images.
type lineImages struct {
	gc      *GlyphCache
	faceIdx int // the shaper's index of the cache's face; -1 if unusable
	m       map[lineKey]*lineImage
	bytes   int
	frame   int
	// composed counts images made (statistics, tests).
	composed int
}

func (li *lineImages) mine(g text.Glyph) bool {
	return li.faceIdx >= 0 && faceOf(g.ID) == li.faceIdx
}

// evict drops images not used in the last two frames, least recently used
// first, until the cache is within budget.
func (li *lineImages) evict() {
	if li.bytes <= lineImagesBudget {
		return
	}
	type kv struct {
		k lineKey
		v *lineImage
	}
	var old []kv
	for k, v := range li.m {
		if li.frame-v.frame > 1 {
			old = append(old, kv{k, v})
		}
	}
	sort.Slice(old, func(i, j int) bool { return old[i].v.frame < old[j].v.frame })
	for _, e := range old {
		if li.bytes <= lineImagesBudget*3/4 {
			break
		}
		delete(li.m, e.k)
		li.bytes -= e.v.bytes
	}
}

// image returns the image of tile t of sl's own-face glyphs, baseline at
// ascent. kinds gives each glyph's colour as an index into palette; one
// colour is used for every glyph when kinds is nil.
func (li *lineImages) image(sl *shapedLine, kinds []uint8, palette []color.NRGBA, one color.NRGBA, tile, ascent, height int, ppem int32) *lineImage {
	key := lineKey{sl: sl, color: one, tile: tile, ascent: ascent, height: height, ppem: ppem}
	if kinds != nil {
		key.kinds = string(kinds)
	}
	if img, ok := li.m[key]; ok {
		img.frame = li.frame
		return img
	}
	li.composed++
	out := &lineImage{frame: li.frame}
	x0 := tile * tileW
	w := min(int(math.Ceil(float64(sl.width)))+4-x0, tileW+4)
	img := image.NewRGBA(image.Rect(0, 0, max(w, 1), max(height, 1)))
	for i, g := range sl.glyphs {
		if !li.mine(g) {
			continue
		}
		x := float32(g.X) / 64
		ix := int(math.Floor(float64(x)))
		sub := uint8((x - float32(ix)) * subpix)
		m := li.gc.glyph(maskKey{gid: gidOf(g.ID), ppem: ppem, sub: sub})
		if m.mask == nil {
			continue
		}
		p := image.Pt(ix+m.off.X-x0, ascent+m.off.Y)
		r := image.Rectangle{Min: p, Max: p.Add(m.mask.Rect.Size())}
		if !r.Overlaps(img.Rect) {
			continue
		}
		c := one
		if kinds != nil && i < len(kinds) && int(kinds[i]) < len(palette) {
			c = palette[kinds[i]]
		}
		draw.DrawMask(img, r, image.NewUniform(c), image.Point{}, m.mask, image.Point{}, draw.Over)
	}
	out.op = paint.NewImageOp(img)
	out.op.Filter = paint.FilterNearest
	out.bytes = len(img.Pix)
	if li.m == nil {
		li.m = map[lineKey]*lineImage{}
	}
	li.m[key] = out
	li.bytes += out.bytes
	li.evict()
	return out
}

// clear drops every image (theme, font or scale changed).
func (li *lineImages) clear() {
	clear(li.m)
	li.bytes = 0
}

// drawImage draws img with its top-left corner at (x, y), rounded to pixels.
func drawImage(ops *op.Ops, img paint.ImageOp, x, y float32) {
	t := op.Offset(image.Pt(int(math.Round(float64(x))), int(math.Round(float64(y))))).Push(ops)
	img.Add(ops)
	paint.PaintOp{}.Add(ops)
	t.Pop()
}
