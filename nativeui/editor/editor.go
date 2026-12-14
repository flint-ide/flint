// Package editor is the native (Gio) code editor widget: a virtualized view
// of a buffer.Doc with Flint's theme colours, its own glyph cache, multiple
// cursors, mouse selection, keyboard editing, clipboard, scrolling, IME
// (Gio's key.EditEvent protocol) and pluggable syntax highlighting
// (package syntax).
//
// Gio is immediate mode: Layout runs every frame, handles the input events
// queued for the widget, then records drawing operations for the visible
// lines only. Between frames the widget keeps its own state and caches
// (shaped lines, highlight spans, glyph masks, line images).
//
// The text model is package buffer; highlighting is package syntax. This
// package started as the phase-0 spike spikes/gio/editor (see its
// REPORT.md for the measurements behind the design).
package editor

import (
	"image"
	"image/color"
	"math"
	"strconv"
	"time"

	"gioui.org/f32"
	giofont "gioui.org/font"
	"gioui.org/font/opentype"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/io/semantic"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"golang.org/x/image/font/gofont/gomono"

	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// Defaults for Config fields left zero.
const (
	// DefaultTabWidth is the tab stop distance in cells.
	DefaultTabWidth = 4
	// DefaultLineHeight is the line height as a multiple of the font size:
	// Flint's editor default (settings.Default in internal/settings).
	DefaultLineHeight = 1.55
	// DefaultFontSize is used when the theme has no MonoSize (dp; Flint's
	// default editor font size is 13 px).
	DefaultFontSize = 13
)

// Config configures a new Editor.
type Config struct {
	// Theme gives the colours (theme variables) and the font size
	// (MonoSize). Required.
	Theme *theme.Theme
	// Face is the monospace font. Its glyphs are drawn through the glyph
	// cache; other faces the shaper falls back to (emoji, CJK) are drawn by
	// Gio. If Face.Face is nil, Go Mono is used.
	//
	// TODO: Theme.MonoFont lists family names; loading a face by family
	// name (system font lookup) is the host's job and isn't done yet.
	Face giofont.FontFace
	// Shaper shapes text. It must contain Face, must not be used on another
	// goroutine while the editor lays out, and is best shared by the
	// editors of one window. If nil, the editor makes its own with Face and
	// the system fonts (for fallback).
	Shaper *text.Shaper
	// Glyphs is the glyph cache for Face, shareable by every editor that
	// uses the same face. If nil, the editor makes its own.
	Glyphs *GlyphCache
	// Highlighter styles the text; nil means none.
	Highlighter syntax.Highlighter
	// TabWidth is the tab stop distance in cells; 0 means DefaultTabWidth.
	TabWidth int
	// LineHeight is the line height as a multiple of the font size; 0 means
	// DefaultLineHeight.
	LineHeight float32
}

// GoMono returns the Go Mono face (golang.org/x/image/font/gofont/gomono),
// the default Config.Face.
func GoMono() giofont.FontFace {
	f, err := opentype.Parse(gomono.TTF)
	if err != nil {
		panic("editor: parsing Go Mono: " + err.Error()) // embedded font; cannot fail
	}
	return giofont.FontFace{Font: f.Font(), Face: f}
}

// Editor is a code editor widget. Use it from one goroutine (the window's).
type Editor struct {
	// ReadOnly refuses edits; selection, navigation and copy still work.
	ReadOnly bool

	th       *theme.Theme
	doc      *buffer.Doc
	hl       syntax.Highlighter
	sh       *text.Shaper
	face     giofont.FontFace
	images   lineImages
	ls       *lineShaper
	tabWidth int
	lineMul  float32

	// Metrics in physical pixels, rebuilt when the size or scale changes.
	pxPerDp     float32
	px          float32
	ppem        int32
	lineH       float32
	ascent      float32
	descent     float32
	padX        float32
	gutterW     float32
	sbW         float32
	palette     []color.NRGBA // by syntax.Kind
	paletteFrom *theme.Theme

	scrollX, scrollY float32
	size             image.Point
	textW            float32 // width of the text area
	widest           float32 // widest visible line, for horizontal scrolling

	focused    bool
	wantFocus  bool
	blinkStart time.Time
	resetBlink bool
	reveal     bool
	changed    bool

	ptr   pointerState
	sb    scrollbar
	ime   imeState
	kinds []uint8 // scratch: a token kind per glyph

	// pathsDrawn, if set (tests), is called for every run drawPaths draws
	// with the run's glyphs and the screen x of its origin: Gio's Shape and
	// Bitmaps draw a glyph at origin + (g.X - gs[0].X).
	pathsDrawn func(gs []text.Glyph, x float32)

	// Hooks connect the editor to the rest of the app (language server,
	// git, debugger, AI); all are optional. See features.go.
	Hooks Hooks

	full     image.Point // the whole widget; size is the text view above the panel
	cols     gutterCols
	folds    foldState
	search   searchState
	vim      vimState
	diags    diagState
	deco     decoState
	comp     completionState
	hov      hoverState
	sig      sigState
	gut      gutterState
	ghost    ghostState
	match    bracketState
	popups   []popupArea
	popTag   [3]bool // pointer tags of the tooltips, by kind
	filters  []event.Filter
	vimFiles bool
	// HoverRenderer draws hover text (Markdown); nil draws it as plain
	// text. See overlay.go.
	HoverRenderer HoverRenderer
}

// New returns an editor with an empty document.
func New(cfg Config) *Editor {
	e := &Editor{th: cfg.Theme, face: cfg.Face, sh: cfg.Shaper, hl: cfg.Highlighter,
		tabWidth: cfg.TabWidth, lineMul: cfg.LineHeight}
	if e.th == nil {
		e.th = &theme.Theme{}
	}
	if e.face.Face == nil {
		e.face = GoMono()
	}
	if e.sh == nil {
		e.sh = text.NewShaper(text.WithCollection([]giofont.FontFace{e.face}))
	}
	e.images.gc = cfg.Glyphs
	if e.images.gc == nil {
		e.images.gc = NewGlyphCache(e.face, 0)
	}
	if e.hl == nil {
		e.hl = syntax.None{}
	}
	if e.tabWidth <= 0 {
		e.tabWidth = DefaultTabWidth
	}
	if e.lineMul <= 0 {
		e.lineMul = DefaultLineHeight
	}
	e.doc = buffer.NewDoc("")
	e.hl.Reset(e.doc.Buffer())
	e.ime.reset()
	e.gut.paused, e.gut.hoverLine, e.hov.gutter = -1, -1, -1
	e.vim.regs = map[rune]vimReg{}
	return e
}

// Doc returns the document: its buffer, cursors and history. After changing
// it directly (rather than through the editor's methods), call Refresh.
func (e *Editor) Doc() *buffer.Doc { return e.doc }

// Refresh re-reads the whole document, as after SetText but keeping cursors
// and history: use it after changing Doc directly.
func (e *Editor) Refresh() {
	e.folds = foldState{}
	e.hl.Reset(e.doc.Buffer())
	e.ime.version++
	e.changed = true
}

// SetText replaces the text, puts the cursor at the start, clears the undo
// history and scrolls to the top.
func (e *Editor) SetText(s string) {
	e.doc.SetText(s)
	e.folds = foldState{}
	e.closeCompletion()
	e.closeHover()
	e.ghost.clear()
	e.sig.help = nil
	e.hl.Reset(e.doc.Buffer())
	e.scrollX, e.scrollY = 0, 0
	e.ime.reset()
	e.ime.version++
	e.changed = true
}

// Text returns the text with "\n" line breaks (Doc().Buffer().WriteTo
// writes it with the file's own line ending).
func (e *Editor) Text() string { return e.doc.Buffer().Text() }

// SetHighlighter replaces the highlighter (nil for none).
func (e *Editor) SetHighlighter(h syntax.Highlighter) {
	if h == nil {
		h = syntax.None{}
	}
	e.hl = h
	e.hl.Reset(e.doc.Buffer())
}

// SetTheme replaces the theme; the next frame is drawn with it. Changes made
// to the theme in place (shell.SetTheme) are noticed too.
func (e *Editor) SetTheme(th *theme.Theme) {
	if th != nil {
		e.th = th
	}
}

// paletteStale reports whether a syntax colour of the theme changed in place
// since the palette was made (Settings ▸ Appearance switching the theme).
func (e *Editor) paletteStale() bool {
	for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
		if e.palette[k] != e.th.Color(k.ThemeVar()) {
			return true
		}
	}
	return false
}

// Changed reports whether the text changed since the last call.
func (e *Editor) Changed() bool {
	c := e.changed
	e.changed = false
	return c
}

// Focus asks for the keyboard focus at the next frame.
func (e *Editor) Focus() { e.wantFocus = true }

// Focused reports whether the editor had the keyboard focus in the last
// frame.
func (e *Editor) Focused() bool { return e.focused }

// LineHeight returns the line height in pixels (0 before the first frame).
func (e *Editor) LineHeight() float32 { return e.lineH }

// ScrollY returns the vertical scroll offset in pixels.
func (e *Editor) ScrollY() float32 { return e.scrollY }

// ScrollTo scrolls so that y (in pixels from the top of the document) is at
// the top of the view, within limits.
func (e *Editor) ScrollTo(y float32) { e.scrollY = min(max(0, y), e.maxScrollY()) }

// ScrollBy scrolls by dy pixels.
func (e *Editor) ScrollBy(dy float32) { e.ScrollTo(e.scrollY + dy) }

// ScrollToLine scrolls so that line l is at the top.
func (e *Editor) ScrollToLine(l int) { e.ScrollTo(float32(e.folds.row(l)) * e.lineH) }

// RevealCursor scrolls the primary cursor into view at the next frame.
func (e *Editor) RevealCursor() { e.reveal = true }

func (e *Editor) maxScrollY() float32 {
	// Half a screen of scrolling past the end, as the spike had.
	return max(0, float32(e.doc.Buffer().LineCount()-e.folds.hidden())*e.lineH-float32(e.size.Y)/2)
}

func (e *Editor) maxScrollX() float32 { return max(0, e.widest+4*e.ls.cellW-e.textW) }

// lineTop is the screen y of line l's top (a folded line's: its fold's).
func (e *Editor) lineTop(l int) float32 { return float32(e.folds.row(l))*e.lineH - e.scrollY }

// textX is the screen x of the text's left edge (line x = 0).
func (e *Editor) textX() float32 { return float32(int(e.gutterW+e.padX)) - e.scrollX }

// baseline is the baseline's offset from the top of a line box.
func (e *Editor) baseline() float32 {
	return float32(int((e.lineH-e.ascent-e.descent)/2 + e.ascent + 0.5))
}

func (e *Editor) fontSize() float32 {
	if e.th.MonoSize > 0 {
		return e.th.MonoSize
	}
	return DefaultFontSize
}

// metrics rebuilds the shaper parameters and metrics when the font size or
// the screen scale changed, and the palette when the theme did.
func (e *Editor) metrics(gtx layout.Context) {
	scale := gtx.Metric.PxPerDp
	if scale <= 0 {
		scale = 1
	}
	if px := e.fontSize() * scale; e.ls == nil || px != e.px || scale != e.pxPerDp {
		e.px, e.pxPerDp = px, scale
		e.ls = newLineShaper(e.sh, e.face.Font, px, e.tabWidth)
		e.ppem = int32(e.ls.params.PxPerEm)
		e.ascent, e.descent = px*0.8, px*0.2
		if gs := e.ls.shapeSegment("Mg"); len(gs) > 0 {
			e.ascent = float32(gs[0].Ascent) / 64
			e.descent = float32(gs[0].Descent) / 64
		}
		e.lineH = float32(math.Round(float64(max(px*e.lineMul, e.ascent+e.descent))))
		e.padX = float32(math.Round(float64(8 * scale)))
		e.sbW = float32(math.Round(float64(10 * scale)))
		e.images.clear()
		// The glyph cache draws the glyphs of the shaper's face only if it
		// is the configured face, checked by its glyph for 'M'.
		e.images.faceIdx = -1
		if gs := e.ls.shapeSegment("M"); len(gs) == 1 {
			if gid, ok := e.images.gc.nominal('M'); ok && gid == gidOf(gs[0].ID) {
				e.images.faceIdx = faceOf(gs[0].ID)
			}
		}
		e.ime.sentValid = false
	}
	if e.paletteFrom != e.th || e.palette == nil || e.paletteStale() {
		e.palette = make([]color.NRGBA, syntax.NumKinds)
		for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
			e.palette[k] = e.th.Color(k.ThemeVar())
		}
		e.paletteFrom = e.th
		e.images.clear()
	}
	e.layoutGutter()
	e.textW = max(0, float32(e.size.X)-e.gutterW-e.padX-e.sbW)
}

func fillRect(ops *op.Ops, r image.Rectangle, c color.NRGBA) {
	st := clip.Rect(r).Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
}

func rectF(x0, y0, x1, y1 float32) image.Rectangle {
	return image.Rect(int(x0+0.5), int(y0+0.5), int(x1+0.5), int(y1+0.5))
}

// Layout handles this frame's events and draws the visible part of the
// document, filling gtx.Constraints.Max.
func (e *Editor) Layout(gtx layout.Context) layout.Dimensions {
	e.full = gtx.Constraints.Max
	e.size = e.full
	e.metrics(gtx)
	e.size.Y = max(0, e.full.Y-e.panelHeight())
	e.images.frame++
	if e.wantFocus {
		e.wantFocus = false
		gtx.Execute(key.FocusCmd{Tag: e})
	}
	e.handlePanel(gtx)
	e.handleScrollbar(gtx)
	e.handleOverlayPointer(gtx)
	e.handlePointer(gtx)
	e.handleKeys(gtx)
	// A key may have opened or closed the panel: lay it out this frame, so
	// its field takes the focus before the next key.
	e.size.Y = max(0, e.full.Y-e.panelHeight())
	if e.resetBlink {
		e.blinkStart, e.resetBlink = gtx.Now, false
	}
	if e.reveal {
		e.unfoldAt(e.doc.PrimaryCursor().Head.Line)
		e.revealHead()
		e.reveal = false
	}
	e.ScrollTo(e.scrollY)
	e.scrollX = min(max(0, e.scrollX), e.maxScrollX())
	e.afterInput(gtx)

	ops := gtx.Ops
	defer clip.Rect(image.Rectangle{Max: e.full}).Push(ops).Pop()
	paint.Fill(ops, e.th.Color("--bg-editor"))

	// Input areas: the text (and gutter), and the scrollbar beside it.
	sbRect := image.Rect(e.size.X-int(e.sbW), 0, e.size.X, e.size.Y)
	area := clip.Rect(image.Rect(0, 0, sbRect.Min.X, e.size.Y)).Push(ops)
	event.Op(ops, e)
	pointer.CursorText.Add(ops)
	semantic.Editor.Add(ops)
	area.Pop()

	buf := e.doc.Buffer()
	first := e.folds.lineOfRow(max(0, int(e.scrollY/e.lineH)))
	last := min(buf.LineCount()-1, e.folds.lineOfRow(e.folds.row(first)+int(float32(e.size.Y)/e.lineH)+1))
	e.hl.Update(last)

	e.drawBackgrounds(ops, first, last)
	e.widest = 0
	e.deco.drawn = e.deco.drawn[:0]
	viewClip := clip.Rect(image.Rect(0, 0, e.size.X, e.size.Y)).Push(ops)
	textClip := clip.Rect(image.Rect(int(e.gutterW), 0, sbRect.Min.X, e.size.Y)).Push(ops)
	for l := first; l <= last; l = e.folds.next(l) {
		sl := e.ls.line(buf.Line(l))
		e.widest = max(e.widest, sl.width)
		y := e.lineTop(l)
		e.drawText(ops, sl, e.hl.Spans(l), e.textX(), y)
		e.drawLineExtras(ops, l, sl, y)
	}
	e.drawSquiggles(ops, first, last)
	e.drawCarets(gtx, first, last)
	textClip.Pop()
	e.drawGutter(ops, first, last)
	e.drawScrollbar(ops, sbRect)
	e.drawOverlays(gtx)
	viewClip.Pop()
	e.layoutPanel(gtx)
	e.updateIME(gtx)
	return layout.Dimensions{Size: e.full}
}

// drawBackgrounds draws the active line, selections and the IME composition
// underline.
func (e *Editor) drawBackgrounds(ops *op.Ops, first, last int) {
	buf := e.doc.Buffer()
	cs := e.doc.Cursors()
	prim := e.doc.PrimaryCursor()
	right := float32(e.size.X) - e.sbW
	tx := e.textX()
	for l := first; l <= last; l = e.folds.next(l) {
		y := e.lineTop(l)
		if l == prim.Head.Line && prim.Empty() {
			fillRect(ops, rectF(e.gutterW, y, right, y+e.lineH), e.th.Color("--active-line"))
		}
		if l == e.gut.paused {
			e.drawPausedLine(ops, y, right)
		}
	}
	e.drawHighlights(ops, first, last)
	e.drawMatches(ops, first, last)
	textClip := clip.Rect(image.Rect(int(e.gutterW), 0, int(right), e.size.Y)).Push(ops)
	defer textClip.Pop()
	sel := e.th.Color("--selection")
	for _, c := range cs {
		if c.Empty() {
			continue
		}
		f, t := c.Range()
		for l := max(f.Line, first); l <= min(t.Line, last); l++ {
			if e.folds.hiddenLine(l) {
				continue
			}
			sl := e.ls.line(buf.Line(l))
			y := e.lineTop(l)
			a, b := float32(0), sl.width
			if l == f.Line {
				a = sl.x(f.Col)
			}
			if l == t.Line {
				b = sl.x(t.Col)
			} else {
				b += e.ls.cellW / 2 // the line break
			}
			fillRect(ops, rectF(tx+min(a, b), y, tx+max(a, b), y+e.lineH), sel)
		}
	}
	if from, to, ok := e.compositionRange(); ok {
		acc := e.th.Color("--accent")
		for l := max(from.Line, first); l <= min(to.Line, last); l++ {
			if e.folds.hiddenLine(l) {
				continue
			}
			sl := e.ls.line(buf.Line(l))
			a, b := float32(0), sl.width
			if l == from.Line {
				a = sl.x(from.Col)
			}
			if l == to.Line {
				b = sl.x(to.Col)
			}
			base := e.lineTop(l) + e.baseline()
			th := max(1, float32(math.Round(float64(e.pxPerDp))))
			fillRect(ops, rectF(tx+min(a, b), base+e.descent-th, tx+max(a, b), base+e.descent), acc)
		}
	}
}

// drawText draws one line with its top-left corner at (x, y): own-face
// glyphs from line images, fallback glyphs as Gio paths.
//
// TODO: the web editor draws comments in italics (editorSetup.ts); that
// needs an italic face in the glyph cache and is not done.
func (e *Editor) drawText(ops *op.Ops, sl *shapedLine, spans []syntax.Span, x, y float32) {
	if len(sl.glyphs) == 0 {
		return
	}
	// A token kind per glyph, from its cluster's first byte.
	kinds := e.kinds[:0]
	for range sl.glyphs {
		kinds = append(kinds, 0)
	}
	e.kinds = kinds
	si := 0
	for _, c := range sl.clusters {
		for si < len(spans) && int(spans[si].End) <= c.b0 {
			si++
		}
		k := uint8(syntax.Plain)
		if si < len(spans) && int(spans[si].Start) <= c.b0 {
			k = uint8(spans[si].Kind)
		}
		for g := c.g0; g < c.g1; g++ {
			kinds[g] = k
		}
	}
	e.drawGlyphRuns(ops, sl, kinds, x, y, color.NRGBA{})
}

// drawGlyphRuns draws sl at (x, y); kinds (palette indices) or, if nil, one
// colour.
func (e *Editor) drawGlyphRuns(ops *op.Ops, sl *shapedLine, kinds []uint8, x, y float32, one color.NRGBA) {
	colorOf := func(i int) color.NRGBA {
		if kinds == nil {
			return one
		}
		if int(kinds[i]) < len(e.palette) {
			return e.palette[kinds[i]]
		}
		return e.palette[syntax.Plain]
	}
	base := y + e.baseline()
	if e.images.faceIdx >= 0 {
		// Visible tiles only: the text area spans [gutterW, size.X-sbW) on
		// screen, which is [gutterW-x, size.X-sbW-x) in line coordinates.
		lo := int(max(0, e.gutterW-x) / tileW)
		hi := int(max(0, float32(e.size.X)-x) / tileW)
		hi = min(hi, int(sl.width/tileW))
		for t := lo; t <= hi; t++ {
			img := e.images.image(sl, kinds, e.palette, one, t, int(e.baseline()), int(e.lineH), e.ppem)
			drawImage(ops, img.op, x+float32(t*tileW), y)
		}
	}
	// Glyphs of other faces (or all, without the glyph cache) as paths, one
	// per run of the same colour.
	start := -1
	flush := func(end int) {
		if start >= 0 {
			e.drawPaths(ops, sl.glyphs[start:end], x, base, colorOf(start))
			start = -1
		}
	}
	for i, g := range sl.glyphs {
		if e.images.mine(g) {
			flush(i)
			continue
		}
		if start >= 0 && colorOf(i) != colorOf(start) {
			flush(i)
		}
		if start < 0 {
			start = i
		}
	}
	flush(len(sl.glyphs))
}

// drawPaths draws glyphs through Gio's text paths; bitmap glyphs (colour
// emoji) through the shaper's bitmap op. x is the line's start: Gio's Shape
// and Bitmaps place gs[0] at the origin and the others relative to it
// (g.X - gs[0].X; text/gotext.go), so the run is moved to gs[0].X.
func (e *Editor) drawPaths(ops *op.Ops, gs []text.Glyph, x, base float32, c color.NRGBA) {
	x += float32(gs[0].X) / 64
	if e.pathsDrawn != nil {
		e.pathsDrawn(gs, x)
	}
	t := op.Affine(f32.AffineId().Offset(f32.Pt(x, base))).Push(ops)
	st := clip.Outline{Path: e.sh.Shape(gs)}.Op().Push(ops)
	paint.ColorOp{Color: c}.Add(ops)
	paint.PaintOp{}.Add(ops)
	st.Pop()
	e.sh.Bitmaps(gs).Add(ops)
	t.Pop()
}

// drawLineNumbers draws the line numbers, right-aligned in their column.
func (e *Editor) drawLineNumbers(ops *op.Ops, first, last int) {
	prim := e.doc.PrimaryCursor().Head.Line
	faint, muted := e.th.Color("--fg-faint"), e.th.Color("--fg-muted")
	right := e.cols.numX + e.cols.numW
	for l := first; l <= last; l = e.folds.next(l) {
		sl := e.ls.line(strconv.Itoa(l + 1))
		c := faint
		if l == prim {
			c = muted
		}
		y := e.lineTop(l)
		x := float32(math.Round(float64(right - e.ls.cellW - sl.width)))
		e.drawGlyphRuns(ops, sl, nil, x, y, c)
	}
}

// Cursor blinking, as Gio's widget.Editor does it: on for half a second, off
// for half a second, and steady after 10 seconds without input.
const (
	blinkPeriod      = time.Second
	maxBlinkDuration = 10 * time.Second
)

func (e *Editor) drawCarets(gtx layout.Context, first, last int) {
	if !e.focused {
		return
	}
	dt := gtx.Now.Sub(e.blinkStart)
	if dt < maxBlinkDuration {
		gtx.Execute(op.InvalidateCmd{At: gtx.Now.Add(blinkPeriod/2 - dt%(blinkPeriod/2))})
		if dt%blinkPeriod >= blinkPeriod/2 {
			return
		}
	}
	buf := e.doc.Buffer()
	w := max(1, float32(math.Round(float64(2*e.pxPerDp))))
	acc := e.th.Color("--accent")
	for _, c := range e.doc.Cursors() {
		l := c.Head.Line
		if l < first || l > last || e.folds.hiddenLine(l) {
			continue
		}
		y := e.lineTop(l)
		sl := e.ls.line(buf.Line(l))
		x := e.textX() + sl.x(c.Head.Col)
		if e.vimBlockCaret() {
			// Vim's normal and visual modes draw a block over the character.
			x1 := e.textX() + sl.x(buffer.NextGraphemeIn(buf.Line(l), c.Head.Col))
			if x1 <= x {
				x1 = x + e.ls.cellW
			}
			b := acc
			b.A = 0x70
			fillRect(gtx.Ops, rectF(x, y, x1, y+e.lineH), b)
			continue
		}
		fillRect(gtx.Ops, rectF(x, y, x+w, y+e.lineH), acc)
	}
}

// revealHead scrolls the primary cursor into view.
func (e *Editor) revealHead() {
	if e.size.Y == 0 || e.lineH == 0 {
		return
	}
	h := e.doc.PrimaryCursor().Head
	y := float32(e.folds.row(h.Line)) * e.lineH
	if y < e.scrollY {
		e.scrollY = y
	} else if y+e.lineH > e.scrollY+float32(e.size.Y) {
		e.scrollY = y + e.lineH - float32(e.size.Y)
	}
	x := e.ls.line(e.doc.Buffer().Line(h.Line)).x(h.Col)
	margin := 4 * e.ls.cellW
	if x < e.scrollX+margin {
		e.scrollX = max(0, x-margin)
	} else if x > e.scrollX+e.textW-margin {
		e.scrollX = x - e.textW + margin
		e.widest = max(e.widest, x) // so the clamp below Layout's events keeps it
	}
}
