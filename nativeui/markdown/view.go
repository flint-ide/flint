package markdown

import (
	"image"
	"math"
	"net/url"
	"strings"
	"sync"
	"time"

	"gioui.org/gesture"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"

	"flint/nativeui/editor/syntax"
	"flint/nativeui/theme"
)

// LinkKind says where a clicked link goes.
type LinkKind uint8

const (
	// LinkExternal is an http, https or mailto link: the host opens it in
	// the browser (BrowserOpenURL in the web UI).
	LinkExternal LinkKind = iota + 1
	// LinkFile is a relative link to a file inside one of the open folders:
	// the host opens it in the editor (Link.Path is absolute).
	LinkFile
)

// Link is what OnLink gets.
type Link struct {
	Kind LinkKind
	Href string // as written in the Markdown
	Path string // LinkFile: the absolute path
}

// Padding is the space around the content, in dp.
type Padding struct{ Left, Top, Right, Bottom unit.Dp }

// Options configure a View.
type Options struct {
	// Path is the Markdown file being shown, which relative links and images
	// resolve against ("" for text that isn't a file: chat messages, pull
	// request descriptions; then only http, https and mailto links and
	// data: images work).
	Path string
	// Roots are the open folders: relative images are only read, and
	// relative links only reported, inside them.
	Roots []string
	// Compact is the .gh-md look of the web UI (13 px text, tight margins):
	// descriptions, comments, chat messages. The default is the file
	// preview (14 px, 28/40/60 px padding).
	Compact bool
	// Embedded sizes the view to its content and leaves scrolling to the
	// parent (chat messages, comments in a list); otherwise the view fills
	// the constraints and scrolls.
	Embedded bool
	// Size is the body font size (default 14 Sp, 13 compact).
	Size unit.Sp
	// Padding overrides the content padding (default: 40/28/40/60 dp for the
	// preview, none when Compact).
	Padding *Padding
	// OnLink is called when a link is clicked (not for "#anchor" links,
	// which scroll the view).
	OnLink func(Link)
	// Highlight returns the highlighter of a fence language ("go"), or nil
	// to draw the block plain. Default: DefaultHighlight.
	Highlight func(lang string) syntax.Highlighter
	// Fetch gets a remote image once the user has allowed remote images
	// (View.LoadRemote); default: an HTTP GET with a 20 s timeout and the
	// 25 MiB cap. Remote images are never fetched before that.
	Fetch func(url string) ([]byte, error)
	// Invalidate asks for a new frame (window.Invalidate): called from other
	// goroutines when an image has loaded.
	Invalidate func()
}

type sceneKey struct {
	th       *theme.Theme
	sh       *text.Shaper
	fonts    string
	width    int
	dp, sp   float32
	compact  bool
	size     unit.Sp
	padding  Padding
	gen, ign int
}

// View is a Markdown document drawn with Gio. Not safe for concurrent use:
// call it from the UI goroutine (loads of images run in the background and
// report through Options.Invalidate).
type View struct {
	opt Options
	src string
	doc *Doc
	gen int // bumps when the document or the options change

	images      map[string]*imageEntry
	imgGen      int
	mu          sync.Mutex
	results     []loadResult
	wg          sync.WaitGroup
	allowRemote bool

	shapes    *shaperCache
	shapesKey string
	sc        *scene
	key       sceneKey

	size    image.Point // the viewport of the last frame
	scrollY float32
	hscroll map[int]float32
	sel     selection
	ptr     pointerState
	hover   hit
	hoverOK bool
	sb      scrollbar
	banner  gesture.Click
	bannerH int
	gotoReq *gotoReq
	dp      float32
	lineH   float32
	focused bool
}

type gotoReq struct {
	id      string
	line    int
	byLine  bool
	applied bool
}

// New returns an empty view.
func New(opt Options) *View {
	if opt.Highlight == nil {
		opt.Highlight = DefaultHighlight
	}
	return &View{opt: opt, images: map[string]*imageEntry{}, hscroll: map[int]float32{}, doc: &Doc{}}
}

// SetSource sets the Markdown text. The same text again does nothing, so it
// is cheap to call every frame; a new text is parsed at once and keeps the
// scroll position, selection and loaded images.
func (v *View) SetSource(src string) {
	if src == v.src && v.sc != nil {
		return
	}
	v.src = src
	v.doc = Parse(src)
	v.gen++
	v.sel = selection{}
}

// SetPath sets the file the text belongs to and the open folders (see
// Options). Changing the file forgets the loaded images.
func (v *View) SetPath(path string, roots []string) {
	if path != v.opt.Path {
		v.images = map[string]*imageEntry{}
		v.imgGen++
		v.allowRemote = false
	}
	v.opt.Path, v.opt.Roots = path, roots
	v.gen++
}

// SetOnLink replaces the link callback.
func (v *View) SetOnLink(fn func(Link)) { v.opt.OnLink = fn }

// Reload forgets every loaded image so they are read again (the files
// changed).
func (v *View) Reload() {
	v.images = map[string]*imageEntry{}
	v.imgGen++
}

// LoadRemote allows remote images, loading the blocked ones (the banner's
// button). It stays allowed until SetPath changes the file.
func (v *View) LoadRemote() {
	v.allowRemote = true
	for _, e := range v.images {
		if e.state == imgBlocked {
			v.startLoad(e)
		}
	}
	v.imgGen++
}

// RemoteBlocked is the number of remote images shown as blocked.
func (v *View) RemoteBlocked() int {
	n := 0
	for _, e := range v.images {
		if e.state == imgBlocked {
			n++
		}
	}
	return n
}

// WaitImages waits for the image loads started so far (tests, screenshots);
// the next Layout picks the results up.
func (v *View) WaitImages() { v.wg.Wait() }

// Doc returns the parsed document.
func (v *View) Doc() *Doc { return v.doc }

// SelectedText returns the selected text ("" when nothing is selected).
func (v *View) SelectedText() string {
	if v.sc == nil {
		return ""
	}
	return v.sc.selectedText(v.sel)
}

// Text returns the text of the whole document as copying it would give.
func (v *View) Text() string {
	if v.sc == nil {
		return ""
	}
	return v.sc.plainText()
}

// SelectAll selects everything.
func (v *View) SelectAll() {
	if v.sc == nil || len(v.sc.texts) == 0 {
		return
	}
	last := len(v.sc.texts) - 1
	v.sel = selection{has: true, anchor: pos{0, 0}, head: pos{last, len(v.sc.texts[last].text)}}
}

// ClearSelection drops the selection.
func (v *View) ClearSelection() { v.sel = selection{} }

// HoveredLink is the link under the pointer ("" when none), for a status
// bar.
func (v *View) HoveredLink() string {
	if v.hoverOK {
		return v.hover.link
	}
	return ""
}

// ScrollTo scrolls to y px from the top of the content.
func (v *View) ScrollTo(y float32) { v.scrollY = y; v.clampScroll() }

// ScrollY is the scroll offset in px.
func (v *View) ScrollY() float32 { return v.scrollY }

// ContentHeight is the height of the laid-out content in px (0 before the
// first Layout).
func (v *View) ContentHeight() float32 {
	if v.sc == nil {
		return 0
	}
	return v.sc.h
}

// ScrollToAnchor scrolls to the heading with the given id ("#id" links);
// the scroll happens in the next Layout. It reports whether the document has
// such a heading.
func (v *View) ScrollToAnchor(id string) bool {
	for _, h := range v.doc.Headings {
		if h.ID == id {
			v.gotoReq = &gotoReq{id: id}
			return true
		}
	}
	return false
}

// ScrollToSourceLine scrolls to the section the editor shows at source line
// (1-based): to the last heading at or above it, or to the top. It is the
// split mode's "keep the preview in step" of MarkdownPreview.tsx; call it
// when the editor's top line or the source changes.
func (v *View) ScrollToSourceLine(line int) {
	v.gotoReq = &gotoReq{line: line, byLine: true}
}

func (v *View) clampScroll() {
	if v.sc == nil {
		v.scrollY = max(v.scrollY, 0)
		return
	}
	maxY := float32(0)
	if v.sc != nil && !v.opt.Embedded {
		maxY = max(0, v.sc.h-float32(v.size.Y-v.bannerH))
	}
	v.scrollY = min(max(v.scrollY, 0), maxY)
}

func (v *View) padding() Padding {
	if v.opt.Padding != nil {
		return *v.opt.Padding
	}
	if v.opt.Compact {
		return Padding{}
	}
	return Padding{Left: 40, Top: 28, Right: 40, Bottom: 60}
}

func (v *View) bodySize() unit.Sp {
	if v.opt.Size > 0 {
		return v.opt.Size
	}
	if v.opt.Compact {
		return 13
	}
	return 14
}

const bannerHeightDp = 36

// Layout lays the view out in the constraints and draws it. th and sh are
// the window's theme and text shaper (one per window).
func (v *View) Layout(gtx layout.Context, th *theme.Theme, sh *text.Shaper) layout.Dimensions {
	if v.drainResults() {
		v.imgGen++
	}
	dp := gtx.Metric.PxPerDp
	if dp == 0 {
		dp = 1
	}
	v.dp = dp
	fonts := strings.Join(th.UIFont, ",") + "|" + strings.Join(th.MonoFont, ",")
	if v.shapes == nil || v.shapes.sh != sh || v.shapesKey != fonts {
		v.shapes = newShaperCache(sh, th.UIFont, th.MonoFont)
		v.shapesKey = fonts
	}

	size := gtx.Constraints.Max
	v.bannerH = 0
	if !v.opt.Embedded && v.RemoteBlocked() > 0 {
		v.bannerH = int(bannerHeightDp * dp)
	}
	pad := v.padding()
	key := sceneKey{th: th, sh: sh, fonts: fonts, width: size.X, dp: dp, sp: gtx.Metric.PxPerSp, compact: v.opt.Compact,
		size: v.bodySize(), padding: pad, gen: v.gen, ign: v.imgGen}
	if v.sc == nil || key != v.key {
		v.rebuild(th, key)
	}
	v.lineH = v.sc.baseLine

	if v.opt.Embedded {
		h := int(math.Ceil(float64(v.sc.h)))
		h = min(max(h, gtx.Constraints.Min.Y), gtx.Constraints.Max.Y)
		v.size = image.Pt(size.X, h)
	} else {
		v.size = size
	}
	v.applyGoto(dp)
	v.clampScroll()

	dims := layout.Dimensions{Size: v.size}
	if v.opt.Embedded {
		v.layoutContent(gtx, th, sh, image.Rectangle{Max: v.size})
		return dims
	}
	// Banner above, content below.
	if v.bannerH > 0 {
		v.layoutBanner(gtx, th, sh)
	}
	off := op.Offset(image.Pt(0, v.bannerH)).Push(gtx.Ops)
	v.layoutContent(gtx, th, sh, image.Rect(0, 0, v.size.X, v.size.Y-v.bannerH))
	off.Pop()
	return dims
}

func (v *View) rebuild(th *theme.Theme, key sceneKey) {
	dp := key.dp
	pad := key.padding
	pl, pt, pr, pb := float32(pad.Left)*dp, float32(pad.Top)*dp, float32(pad.Right)*dp, float32(pad.Bottom)*dp
	width := float32(key.width) - pl - pr
	if width < 20*dp {
		width = 20 * dp
	}
	p := &layoutParams{
		th: th, sc: v.shapes, width: width, padding: [4]float32{pl, pt, pr, pb},
		compact: v.opt.Compact, dp: dp, base: float32(key.size) * key.sp,
		img: v.image, highlight: v.opt.Highlight,
	}
	v.sc = buildScene(v.doc, p)
	v.sc.baseLine = p.base * lineMulOf(v.opt.Compact)
	v.key = key
	// The selection refers to blocks of the old scene.
	if !v.sel.empty() {
		a, b := v.sel.ordered()
		if b.blk >= len(v.sc.texts) || a.blk >= len(v.sc.texts) || b.off > len(v.sc.texts[b.blk].text) {
			v.sel = selection{}
		}
	}
}

func lineMulOf(compact bool) float32 {
	if compact {
		return 1.55
	}
	return 1.65
}

func (v *View) applyGoto(dp float32) {
	g := v.gotoReq
	if g == nil || v.sc == nil {
		return
	}
	v.gotoReq = nil
	switch {
	case g.byLine:
		k := headingAt(v.doc.Headings, g.line)
		if k < 0 {
			v.scrollY = 0
		} else {
			v.scrollY = v.sc.headingY[k] - 8*dp
		}
	default:
		if y, ok := v.sc.anchors[g.id]; ok {
			v.scrollY = y
		}
	}
}

// activate handles a click on a link.
func (v *View) activate(href string) {
	if strings.HasPrefix(href, "#") {
		id, err := url.PathUnescape(href[1:])
		if err == nil && v.ScrollToAnchor(id) {
			v.applyGoto(v.dp) // this frame, we are in its event handling
		}
		return
	}
	if v.opt.OnLink == nil {
		return
	}
	l := strings.ToLower(href)
	if strings.HasPrefix(l, "http://") || strings.HasPrefix(l, "https://") || strings.HasPrefix(l, "mailto:") {
		v.opt.OnLink(Link{Kind: LinkExternal, Href: href})
		return
	}
	if v.opt.Path == "" {
		return
	}
	abs := ResolveRelative(v.opt.Path, href)
	if abs == "" {
		return
	}
	for _, r := range v.opt.Roots {
		if Inside(abs, r) {
			v.opt.OnLink(Link{Kind: LinkFile, Href: href, Path: abs})
			return
		}
	}
}

const doubleClickDuration = 300 * time.Millisecond
