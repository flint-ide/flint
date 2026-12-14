package markdown

import (
	"errors"
	"fmt"
	"image"
	"image/color"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/gesture"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/io/pointer"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"

	"flint/nativeui/theme"
)

// zooms are the zoom steps of ImageView.tsx.
var zooms = []float32{0.1, 0.25, 0.5, 0.75, 1, 1.5, 2, 3, 4, 6, 8}

// FormatSize formats a byte count as ImageView.tsx does ("512 B",
// "1.5 KB", "2.0 MB").
func FormatSize(bytes int64) string {
	switch {
	case bytes < 1024:
		return fmt.Sprintf("%d B", bytes)
	case bytes < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(bytes)/1024)
	}
	return fmt.Sprintf("%.1f MB", float64(bytes)/1024/1024)
}

// nextZoom is the zoom step above (dir > 0) or below cur; cur when there is
// none (ImageView.tsx step()).
func nextZoom(cur float32, dir int) float32 {
	if dir > 0 {
		for _, z := range zooms {
			if z > cur+1e-6 {
				return z
			}
		}
		return cur
	}
	for i := len(zooms) - 1; i >= 0; i-- {
		if zooms[i] < cur-1e-6 {
			return zooms[i]
		}
	}
	return cur
}

// fitScale is the "Fit" scale: the whole image in the stage, never enlarged
// (a 16 dp margin around it).
func fitScale(stageW, stageH, w, h, margin float32) float32 {
	if w <= 0 || h <= 0 {
		return 1
	}
	return min(1, min((stageW-2*margin)/w, (stageH-2*margin)/h))
}

type ivState uint8

const (
	ivLoading ivState = iota
	ivReady
	ivError
	ivTooLarge
)

type ivResult struct {
	gen      int
	img      image.Image
	size     int64
	tooLarge bool
	err      error
}

// ImageView shows one image file: fit to the window or zoomed (Ctrl+= /
// Ctrl+- / Ctrl+0, Ctrl+wheel, the toolbar), on a checkerboard; dragging or
// the wheel pans a zoomed image. Port of ImageView.tsx.
//
// Formats: PNG, JPEG, GIF (first frame), WebP, BMP, ICO. SVG is not drawn
// (see DecodeImage); an SVG file shows a notice and the Source button.
type ImageView struct {
	// Path is the image file (absolute). Set it with SetPath.
	path string
	// Active makes Ctrl+= / Ctrl+- / Ctrl+0 work window-wide (the tab is
	// the visible one); otherwise only while the view has focus.
	Active bool
	// OnToggleSource, when set, is called by the toolbar's "Source" button of
	// an SVG file (store.ToggleSVGSource in the web UI).
	OnToggleSource func()
	// Invalidate asks for a frame from other goroutines (window.Invalidate).
	Invalidate func()

	mu      sync.Mutex
	result  *ivResult
	gen     int
	wg      sync.WaitGroup
	state   ivState
	err     string
	size    int64
	img     image.Image
	w, h    int
	op      paint.ImageOp
	opMade  bool
	zoom    float32 // 0 = fit
	offX    float32
	offY    float32
	dragPos f32.Point
	dragCur bool
	drag    gesture.Drag

	btnOut, btnIn, btnFit, btn11, btnSrc gesture.Click
	checker                              *image.RGBA
	checkerOp                            paint.ImageOp
	checkerKey                           image.Point
	lastStage                            image.Point
	dp                                   float32
	shapes                               *shaperCache
	shapesKey                            string
}

// NewImageView returns a view of the image at path, loading it in the
// background.
func NewImageView(path string, invalidate func()) *ImageView {
	iv := &ImageView{Invalidate: invalidate}
	iv.SetPath(path)
	return iv
}

// Path is the file shown.
func (iv *ImageView) Path() string { return iv.path }

// SetPath shows another file (and resets the zoom).
func (iv *ImageView) SetPath(path string) {
	iv.path = path
	iv.zoom, iv.offX, iv.offY = 0, 0, 0
	iv.Reload()
}

// Reload reads the file again (it changed on disk: onFileChanged in the
// web UI); the zoom stays.
func (iv *ImageView) Reload() {
	iv.mu.Lock()
	iv.gen++
	gen := iv.gen
	iv.mu.Unlock()
	if iv.img == nil {
		iv.state = ivLoading
	}
	path := iv.path
	iv.wg.Add(1)
	go func() {
		defer iv.wg.Done()
		res := &ivResult{gen: gen}
		real, err := openedPath(path)
		if err == nil {
			var data []byte
			data, res.tooLarge, err = readFileCapped(real)
			if info, serr := os.Stat(real); serr == nil {
				res.size = info.Size()
			}
			if err == nil && !res.tooLarge {
				res.img, err = DecodeImage(data, path)
			}
		}
		res.err = err
		iv.mu.Lock()
		if gen == iv.gen {
			iv.result = res
		}
		iv.mu.Unlock()
		if iv.Invalidate != nil {
			iv.Invalidate()
		}
	}()
}

// openedPath checks an image the user opened: an absolute path to a regular
// file with an image extension (internal/preview.ReadOpenedImage).
func openedPath(path string) (string, error) {
	if !IsImage(path) {
		return "", fmt.Errorf("not an image: %s", filepath.Base(path))
	}
	if !filepath.IsAbs(path) {
		return "", fmt.Errorf("path %q is not absolute", path)
	}
	return filepath.EvalSymlinks(path)
}

// Wait waits for the load started so far (tests, screenshots).
func (iv *ImageView) Wait() { iv.wg.Wait() }

// Zoom returns the zoom (0: fit).
func (iv *ImageView) Zoom() float32 { return iv.zoom }

// SetZoom sets the zoom (0: fit).
func (iv *ImageView) SetZoom(z float32) { iv.zoom = z; iv.offX, iv.offY = 0, 0 }

// Size returns the image's pixel size (0, 0 until it has loaded).
func (iv *ImageView) Size() image.Point {
	if iv.state != ivReady {
		return image.Point{}
	}
	return image.Pt(iv.w, iv.h)
}

// Err is the load error shown in place of the image ("" when none).
func (iv *ImageView) Err() string { return iv.err }

// ZoomIn and ZoomOut step the zoom; ZoomFit goes back to fit, ZoomActual to
// 1:1. They use the stage of the last Layout for the fit scale.
func (iv *ImageView) ZoomIn()     { iv.step(1) }
func (iv *ImageView) ZoomOut()    { iv.step(-1) }
func (iv *ImageView) ZoomFit()    { iv.zoom, iv.offX, iv.offY = 0, 0, 0 }
func (iv *ImageView) ZoomActual() { iv.zoom, iv.offX, iv.offY = 1, 0, 0 }

func (iv *ImageView) stageSize() (w, h float32) {
	dp := iv.dp
	if dp == 0 {
		dp = 1
	}
	return float32(iv.lastStage.X) / dp, float32(iv.lastStage.Y) / dp
}

func (iv *ImageView) scale() float32 {
	if iv.zoom != 0 {
		return iv.zoom
	}
	sw, sh := iv.stageSize()
	return fitScale(sw, sh, float32(iv.w), float32(iv.h), 16)
}

func (iv *ImageView) step(dir int) {
	cur := iv.scale()
	iv.zoom = nextZoom(cur, dir)
	iv.offX, iv.offY = 0, 0
}

func (iv *ImageView) drain() {
	iv.mu.Lock()
	r := iv.result
	iv.result = nil
	iv.mu.Unlock()
	if r == nil {
		return
	}
	switch {
	case r.err != nil:
		iv.state, iv.err, iv.img = ivError, r.err.Error(), nil
		if errors.Is(r.err, ErrUnsupported) && strings.EqualFold(filepath.Ext(iv.path), ".svg") {
			iv.err = "SVG preview isn't available in the native UI yet. Use Source to edit the file."
		}
		iv.size = r.size
	case r.tooLarge:
		iv.state, iv.size, iv.img, iv.err = ivTooLarge, r.size, nil, ""
	default:
		b := r.img.Bounds()
		iv.state, iv.err, iv.size = ivReady, "", r.size
		iv.img, iv.w, iv.h, iv.opMade = r.img, b.Dx(), b.Dy(), false
	}
}

func (iv *ImageView) isSVG() bool { return strings.EqualFold(filepath.Ext(iv.path), ".svg") }

const ivToolbarDp = 30

// Layout draws the view in the constraints.
func (iv *ImageView) Layout(gtx layout.Context, th *theme.Theme, sh *text.Shaper) layout.Dimensions {
	iv.drain()
	dp := gtx.Metric.PxPerDp
	if dp == 0 {
		dp = 1
	}
	iv.dp = dp
	fonts := strings.Join(th.UIFont, ",")
	if iv.shapes == nil || iv.shapes.sh != sh || iv.shapesKey != fonts {
		iv.shapes = newShaperCache(sh, th.UIFont, th.MonoFont)
		iv.shapesKey = fonts
	}
	ops := gtx.Ops
	size := gtx.Constraints.Max
	full := image.Rectangle{Max: size}
	defer clip.Rect(full).Push(ops).Pop()
	fillRect(ops, th.Color("--bg-editor"), full)

	tbH := int(ivToolbarDp * dp)
	stage := image.Rect(0, tbH, size.X, size.Y)
	iv.lastStage = stage.Size()
	iv.keys(gtx)

	// Stage content.
	switch iv.state {
	case ivLoading:
		iv.placeholder(gtx, th, sh, stage, "Loading…", th.Color("--fg-muted"))
	case ivError:
		iv.placeholder(gtx, th, sh, stage, iv.err, th.Color("--danger"))
	case ivTooLarge:
		iv.placeholder(gtx, th, sh, stage, fmt.Sprintf("Image too large to preview (%s).", FormatSize(iv.size)), th.Color("--fg-muted"))
	default:
		iv.layoutStage(gtx, th, stage)
	}
	if iv.state == ivReady || (iv.state == ivError && iv.isSVG() && iv.OnToggleSource != nil) {
		iv.toolbar(gtx, th, sh, size.X, tbH)
	}
	return layout.Dimensions{Size: size}
}

func (iv *ImageView) placeholder(gtx layout.Context, th *theme.Theme, sh *text.Shaper, stage image.Rectangle, msg string, col color.NRGBA) {
	px := 14 * gtx.Metric.PxPerSp
	s := iv.shapes.shape(fontKey{}, px, msg)
	x := float32(stage.Min.X) + (float32(stage.Dx())-s.w)/2
	y := float32(stage.Min.Y) + float32(stage.Dy())/2 + (s.asc-s.dsc)/2
	drawShaped(gtx.Ops, sh, s, float32(rnd(x)), float32(rnd(y)), col)
}

func (iv *ImageView) keys(gtx layout.Context) {
	mods := key.ModShortcut
	var filters []event.Filter
	if iv.Active {
		for _, n := range []key.Name{"=", "+", "-", "0"} {
			filters = append(filters, key.Filter{Name: n, Required: mods, Optional: key.ModShift})
		}
	}
	filters = append(filters, key.FocusFilter{Target: iv})
	for _, n := range []key.Name{"=", "+", "-", "0"} {
		filters = append(filters, key.Filter{Focus: iv, Name: n, Required: mods, Optional: key.ModShift})
	}
	for {
		ev, ok := gtx.Event(filters...)
		if !ok {
			break
		}
		e, ok := ev.(key.Event)
		if !ok || e.State != key.Press || !e.Modifiers.Contain(mods) {
			continue
		}
		switch e.Name {
		case "=", "+":
			iv.step(1)
		case "-":
			iv.step(-1)
		case "0":
			iv.ZoomFit()
		}
	}
}

func (iv *ImageView) layoutStage(gtx layout.Context, th *theme.Theme, stage image.Rectangle) {
	ops := gtx.Ops
	dp := iv.dp
	pad := 16 * dp
	s := iv.scale()
	iw, ih := float32(iv.w)*s*dp, float32(iv.h)*s*dp
	sw, sh := float32(stage.Dx()), float32(stage.Dy())
	cw, ch := iw+2*pad, ih+2*pad

	// Input: wheel, drag, focus.
	for {
		ev, ok := gtx.Event(pointer.Filter{Target: iv, Kinds: pointer.Scroll | pointer.Press, ScrollX: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}, ScrollY: pointer.ScrollRange{Min: -1 << 30, Max: 1 << 30}})
		if !ok {
			break
		}
		e, ok := ev.(pointer.Event)
		if !ok {
			continue
		}
		switch e.Kind {
		case pointer.Press:
			gtx.Execute(key.FocusCmd{Tag: iv})
		case pointer.Scroll:
			if e.Modifiers.Contain(key.ModShortcut) {
				if e.Scroll.Y < 0 {
					iv.step(1)
				} else if e.Scroll.Y > 0 {
					iv.step(-1)
				}
				continue
			}
			dx, dy := e.Scroll.X, e.Scroll.Y
			if e.Modifiers.Contain(key.ModShift) && dx == 0 {
				dx, dy = dy, 0
			}
			if abs32(dy) > 0 && abs32(dy) < 20*dp {
				dy = sign32(dy) * 60 * dp
			}
			if abs32(dx) > 0 && abs32(dx) < 20*dp {
				dx = sign32(dx) * 60 * dp
			}
			iv.offX += dx
			iv.offY += dy
		}
	}
	for {
		d, ok := iv.drag.Update(gtx.Metric, gtx.Source, gesture.Both)
		if !ok {
			break
		}
		switch d.Kind {
		case pointer.Press:
			iv.dragPos, iv.dragCur = d.Position, true
		case pointer.Drag:
			if iv.dragCur {
				iv.offX -= d.Position.X - iv.dragPos.X
				iv.offY -= d.Position.Y - iv.dragPos.Y
				iv.dragPos = d.Position
			}
		case pointer.Release, pointer.Cancel:
			iv.dragCur = false
		}
	}
	iv.offX = min(max(iv.offX, 0), max(0, cw-sw))
	iv.offY = min(max(iv.offY, 0), max(0, ch-sh))

	ix, iy := (sw-iw)/2, (sh-ih)/2
	if cw > sw {
		ix = pad - iv.offX
	}
	if ch > sh {
		iy = pad - iv.offY
	}
	defer clip.Rect(stage).Push(ops).Pop()
	defer op.Offset(stage.Min).Push(ops).Pop()
	local := image.Rectangle{Max: stage.Size()}
	a := clip.Rect(local).Push(ops)
	event.Op(ops, iv)
	iv.drag.Add(ops)
	if cw > sw || ch > sh {
		pointer.CursorGrab.Add(ops)
	}
	a.Pop()

	imgR := image.Rect(rnd(ix), rnd(iy), rnd(ix+iw), rnd(iy+ih))
	vis := imgR.Intersect(local)
	if vis.Empty() {
		return
	}
	// Checkerboard under the image (CSS .image-checker: white with #d8d8d8
	// 8 px squares), then the image.
	iv.paintChecker(ops, vis, imgR.Min, local.Size())
	t := op.Affine(f32.AffineId().Offset(f32.Pt(float32(imgR.Min.X), float32(imgR.Min.Y))).Scale(f32.Pt(float32(imgR.Min.X), float32(imgR.Min.Y)), f32.Pt(float32(imgR.Dx())/float32(iv.w), float32(imgR.Dy())/float32(iv.h)))).Push(ops)
	if !iv.opMade {
		iv.op = paint.NewImageOp(iv.img)
		iv.opMade = true
	}
	iv.op.Add(ops)
	paint.PaintOp{}.Add(ops)
	t.Pop()
}

// paintChecker paints the checkerboard over vis, with its squares aligned to
// the image's top left corner.
func (iv *ImageView) paintChecker(ops *op.Ops, vis image.Rectangle, origin, stage image.Point) {
	sq := max(1, int(8*iv.dp))
	period := 2 * sq
	// A tile image big enough to cover the stage at any phase, so it is
	// made once per stage size, not while panning.
	need := image.Pt(stage.X+period, stage.Y+period)
	if iv.checker == nil || iv.checkerKey != need {
		img := image.NewRGBA(image.Rectangle{Max: need})
		light, dark := color.RGBA{255, 255, 255, 255}, color.RGBA{0xd8, 0xd8, 0xd8, 255}
		// Two row patterns, copied down.
		for y := 0; y < need.Y; y++ {
			row := img.Pix[y*img.Stride : y*img.Stride+need.X*4]
			if y > 0 && y%sq != 0 {
				copy(row, img.Pix[(y-1)*img.Stride:(y-1)*img.Stride+need.X*4])
				continue
			}
			if y >= period {
				copy(row, img.Pix[(y-period)*img.Stride:(y-period)*img.Stride+need.X*4])
				continue
			}
			for x := 0; x < need.X; x++ {
				c := light
				if (x/sq+y/sq)%2 == 1 {
					c = dark
				}
				copy(row[x*4:], []byte{c.R, c.G, c.B, c.A})
			}
		}
		iv.checker, iv.checkerKey = img, need
		iv.checkerOp = paint.NewImageOp(img)
		iv.checkerOp.Filter = paint.FilterNearest
	}
	// Phase: where the pattern's origin falls relative to vis.Min.
	px := ((vis.Min.X-origin.X)%period + period) % period
	py := ((vis.Min.Y-origin.Y)%period + period) % period
	defer clip.Rect(vis).Push(ops).Pop()
	t := op.Offset(image.Pt(vis.Min.X-px, vis.Min.Y-py)).Push(ops)
	iv.checkerOp.Add(ops)
	paint.PaintOp{}.Add(ops)
	t.Pop()
}

// toolbar draws the buttons and the status text.
func (iv *ImageView) toolbar(gtx layout.Context, th *theme.Theme, sh *text.Shaper, w, h int) {
	ops := gtx.Ops
	dp := iv.dp
	fillRect(ops, th.Color("--bg-editor"), image.Rect(0, 0, w, h))
	fillRect(ops, th.Color("--border"), image.Rect(0, h-max(1, int(dp)), w, h))
	px := 12.5 * gtx.Metric.PxPerSp
	x := int(8 * dp)
	bh := int(24 * dp)
	by := (h - bh) / 2
	fg, muted := th.Color("--fg"), th.Color("--fg-muted")

	button := func(c *gesture.Click, width int, draw func(r image.Rectangle), onClick func()) {
		r := image.Rect(x, by, x+width, by+bh)
		for {
			e, ok := c.Update(gtx.Source)
			if !ok {
				break
			}
			if e.Kind == gesture.KindClick {
				onClick()
			}
		}
		if c.Hovered() {
			fillRR(ops, th.Color("--bg-hover"), r, rnd(4*dp), rnd(4*dp), rnd(4*dp), rnd(4*dp))
		}
		draw(r)
		st := clip.Rect(r).Push(ops)
		pointer.CursorPointer.Add(ops)
		c.Add(ops)
		st.Pop()
		x += width + int(2*dp)
	}
	label := func(s string) func(r image.Rectangle) {
		return func(r image.Rectangle) {
			t := iv.shapes.shape(fontKey{}, px, s)
			drawShaped(ops, sh, t, float32(r.Min.X)+(float32(r.Dx())-t.w)/2, float32(rnd(float32(r.Min.Y)+float32(r.Dy())/2+(t.asc-t.dsc)/2)), fg)
		}
	}
	icon := func(plus bool) func(r image.Rectangle) {
		return func(r image.Rectangle) {
			cx, cy := (r.Min.X+r.Max.X)/2, (r.Min.Y+r.Max.Y)/2
			l, th2 := int(5*dp), max(1, int(1.5*dp))
			fillRect(ops, fg, image.Rect(cx-l, cy-th2/2, cx+l, cy-th2/2+th2))
			if plus {
				fillRect(ops, fg, image.Rect(cx-th2/2, cy-l, cx-th2/2+th2, cy+l))
			}
		}
	}
	sq := int(26 * dp)
	if iv.state == ivReady {
		button(&iv.btnOut, sq, icon(false), iv.ZoomOutFn())
		fitLabel := "Fit"
		if iv.zoom != 0 {
			fitLabel = fmt.Sprintf("%d%%", int(iv.scale()*100+0.5))
		}
		button(&iv.btnFit, int(52*dp), label(fitLabel), iv.ZoomFit)
		button(&iv.btnIn, sq, icon(true), iv.ZoomInFn())
		button(&iv.btn11, int(34*dp), label("1:1"), iv.ZoomActual)
	}
	if iv.isSVG() && iv.OnToggleSource != nil {
		button(&iv.btnSrc, int(60*dp), label("Source"), iv.OnToggleSource)
	}
	if iv.state == ivReady {
		status := fmt.Sprintf("%d × %d · %s", iv.w, iv.h, FormatSize(iv.size))
		t := iv.shapes.shape(fontKey{}, px, status)
		drawShaped(ops, sh, t, float32(x)+8*dp, float32(rnd(float32(h)/2+(t.asc-t.dsc)/2)), muted)
	}
}

// ZoomInFn and ZoomOutFn are ZoomIn and ZoomOut as func values.
func (iv *ImageView) ZoomInFn() func()  { return iv.ZoomIn }
func (iv *ImageView) ZoomOutFn() func() { return iv.ZoomOut }
