// Package fileicons draws the web UI's file, folder and tab icons
// (frontend/src/components/icons/FileIcon.tsx): an outlined page with a
// folded corner and a solid language badge, two-tone folders tinted by
// name, a few glyphs (images, lock files, git, text) and the icons of the
// tabs that aren't files (terminal, chat, run, debug, …). They are drawn on
// FileIcon.tsx's 16 x 16 grid with its path data and colours.
package fileicons

import (
	"image"
	"image/color"
	"math"
	"path"
	"strconv"
	"strings"
	"sync"

	"gioui.org/f32"
	"gioui.org/font"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget"

	"flint/nativeui/widgets/icons"
)

// Grid is the side of the square the icons are drawn on.
const Grid = 16

// Style says how to draw an icon.
type Style struct {
	// Size is the side of the icon (default 16 dp, as on the web).
	Size unit.Dp
	// Dark picks the page's fill: --file-page of the web UI's dark
	// (#25272c) or light (#ffffff) palette.
	Dark bool
	// Muted is the settings gear's colour (--fg-muted).
	Muted color.NRGBA
	// Shaper draws the badges' labels; nil draws the badge without one.
	Shaper *text.Shaper
}

type badge struct {
	label string
	bg    color.NRGBA
	fg    color.NRGBA // zero: white
}

var dark = rgb(0x1b1c1f)

func b(label string, bg uint32) badge { return badge{label: label, bg: rgb(bg)} }
func bd(label string, bg uint32) badge {
	return badge{label: label, bg: rgb(bg), fg: dark}
}

var byExt = map[string]badge{
	"go": b("GO", 0x00a7d0), "ts": b("TS", 0x3178c6), "tsx": b("TSX", 0x2f74c0),
	"mts": b("TS", 0x3178c6), "cts": b("TS", 0x3178c6),
	"js": bd("JS", 0xe8cd2c), "jsx": bd("JSX", 0xd9bf22), "mjs": bd("JS", 0xe8cd2c), "cjs": bd("JS", 0xe8cd2c),
	"json": bd("{}", 0xc9a227), "jsonc": bd("{}", 0xc9a227),
	"yaml": b("YML", 0xc4452e), "yml": b("YML", 0xc4452e), "toml": b("TML", 0x9c5a32),
	"md": b("MD", 0x4a8fc0), "mdx": b("MDX", 0x4a8fc0), "sql": b("SQL", 0xd98a12),
	"py": b("PY", 0x3572a5), "pyi": b("PY", 0x3572a5), "rs": b("RS", 0xc45a2c),
	"html": b("<>", 0xe1532f), "xml": b("<>", 0xd0742f), "css": b("CSS", 0x6e4cb8), "scss": b("SC", 0xc6538c),
	"sh": b("$_", 0x3f9a3b), "bash": b("$_", 0x3f9a3b), "zsh": b("$_", 0x3f9a3b),
	"mk": b("MK", 0x6c7a89), "env": bd("ENV", 0xb8941a), "proto": b("PB", 0x3d7fc1),
	"csv": b("CSV", 0x2a8a52), "tsv": b("TSV", 0x2a8a52), "java": b("J", 0xb4651e), "kt": b("KT", 0x7f52ff),
	"c": b("C", 0x5a6c84), "h": b("H", 0x5a6c84), "cpp": b("C++", 0xd0436f), "rb": b("RB", 0xc22f2a),
	"php": b("PHP", 0x6f73b0), "swift": b("SW", 0xe8553a), "tf": b("TF", 0x7444c4), "hcl": b("HCL", 0x7444c4),
	"graphql": b("GQL", 0xd6339c), "http": b("API", 0x2a8a7a), "rest": b("API", 0x2a8a7a),
	"vue": b("VUE", 0x3a9b6f), "svelte": b("SV", 0xe8552f), "dart": b("DT", 0x2a8ac2), "lua": b("LUA", 0x33338c),
}

var byName = map[string]badge{
	"go.mod": b("MOD", 0x00a7d0), "go.sum": b("SUM", 0x4e7e8c), "go.work": b("WRK", 0x00a7d0),
	"package.json": b("NPM", 0xc4302b), "package-lock.json": b("NPM", 0x7b2a27), "tsconfig.json": b("TS", 0x3178c6),
	"Cargo.toml": b("RS", 0xc45a2c), "Makefile": b("MK", 0x6c7a89), "makefile": b("MK", 0x6c7a89), "GNUmakefile": b("MK", 0x6c7a89),
	"Dockerfile": b("DOC", 0x1f8ce0), "docker-compose.yml": b("DOC", 0x1f8ce0), "docker-compose.yaml": b("DOC", 0x1f8ce0),
	"compose.yaml": b("DOC", 0x1f8ce0), "README.md": b("i", 0x4a8fc0), "CLAUDE.md": b("AI", 0xd97757), "AGENTS.md": b("AI", 0xd97757),
	"LICENSE": b("©", 0xa8892a), ".env": bd("ENV", 0xb8941a), ".npmrc": b("NPM", 0x7b2a27), ".editorconfig": b("EC", 0x5f6b78),
}

type glyph uint8

const (
	noGlyph glyph = iota
	glyphImage
	glyphLock
	glyphGit
	glyphText
)

var glyphExt = map[string]glyph{
	"png": glyphImage, "jpg": glyphImage, "jpeg": glyphImage, "gif": glyphImage, "webp": glyphImage, "ico": glyphImage,
	"svg": glyphImage, "bmp": glyphImage, "lock": glyphLock, "txt": glyphText, "log": glyphText,
}

var glyphName = map[string]glyph{
	".gitignore": glyphGit, ".gitattributes": glyphGit, ".gitmodules": glyphGit, ".gitkeep": glyphGit,
	"yarn.lock": glyphLock, "pnpm-lock.yaml": glyphLock, "Cargo.lock": glyphLock, "poetry.lock": glyphLock, "bun.lockb": glyphLock,
}

// lookup is FileIcon.tsx's lookup: a name's badge or glyph, neither for a
// plain page.
func lookup(name string) (badge, bool, glyph) {
	if g, ok := glyphName[name]; ok {
		return badge{}, false, g
	}
	if bg, ok := byName[name]; ok {
		return bg, true, noGlyph
	}
	if strings.HasPrefix(name, ".env") {
		return byName[".env"], true, noGlyph
	}
	if strings.HasPrefix(name, "Dockerfile") {
		return byName["Dockerfile"], true, noGlyph
	}
	dot := strings.LastIndexByte(name, '.')
	if dot < 0 {
		return badge{}, false, noGlyph
	}
	ext := strings.ToLower(name[dot+1:])
	if g, ok := glyphExt[ext]; ok {
		return badge{}, false, g
	}
	bg, ok := byExt[ext]
	return bg, ok, noGlyph
}

// Page outline with folded corner; the badge sits over its lower-left part.
const (
	pageD = "M4 1.5h5.3l3.2 3.2v8.8a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V2.5a1 1 0 0 1 1-1z"
	foldD = "M9.2 1.6v2.6a.6.6 0 0 0 .6.6h2.6"
)

var pageStroke = rgb(0x868c97)

// File draws the icon of a file name (its base name is used).
func File(gtx layout.Context, st Style, name string) layout.Dimensions {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	return draw(gtx, st, func(c *canvas) {
		bg, ok, g := lookup(name)
		switch {
		case ok:
			c.badge(bg)
		case g != noGlyph:
			c.glyph(g)
		default:
			c.page(true)
		}
	})
}

// folderTints are FileIcon.tsx's tints by name (back, front), like
// IntelliJ's source, test and resource roots.
var folderTints = map[string][2]uint32{
	"src": {0x3b6fb0, 0x5b90d6}, "test": {0x2f7d4f, 0x4caf72}, "tests": {0x2f7d4f, 0x4caf72}, "__tests__": {0x2f7d4f, 0x4caf72},
	"docs": {0x6b4fa8, 0x9479d0}, ".github": {0x4b5563, 0x6b7280}, ".git": {0xa8452f, 0xd06247},
	"node_modules": {0x4a5a3c, 0x6b7f57}, "dist": {0x5b5f66, 0x7b8089}, "build": {0x5b5f66, 0x7b8089},
	"vendor": {0x5b5f66, 0x7b8089}, "internal": {0x2c7a85, 0x45a2ae}, "cmd": {0x2c7a85, 0x45a2ae},
}

// Folder draws the icon of a folder name, open or closed.
func Folder(gtx layout.Context, st Style, name string, open bool) layout.Dimensions {
	name = path.Base(strings.ReplaceAll(name, "\\", "/"))
	tint, ok := folderTints[name]
	if !ok {
		tint = [2]uint32{0x5f7493, 0x8299bb}
		if strings.HasPrefix(name, ".") {
			tint = [2]uint32{0x4b5563, 0x6b7280}
		}
	}
	return draw(gtx, st, func(c *canvas) {
		c.fill("M1.5 3.6a1.1 1.1 0 0 1 1.1-1.1h3.3c.3 0 .6.1.8.4l1 1.1h5.7a1.1 1.1 0 0 1 1.1 1.1v7.3a1.1 1.1 0 0 1-1.1 1.1H2.6a1.1 1.1 0 0 1-1.1-1.1z", rgb(tint[0]))
		if open {
			c.fill("M3.4 6.6h11.3c.5 0 .8.5.6.9l-2 4.9a1 1 0 0 1-.9.6H2.2c-.5 0-.8-.5-.6-.9l1.9-4.9a1 1 0 0 1 .9-.6z", rgb(tint[1]))
		} else {
			c.fill("M1.5 6.1h13v6.3a1.1 1.1 0 0 1-1.1 1.1H2.6a1.1 1.1 0 0 1-1.1-1.1z", rgb(tint[1]))
		}
	})
}

// Kinds are the tab kinds Kind draws (FileIcon.tsx's TabKindIcon).
var Kinds = []string{"settings", "profile", "http", "debug", "run", "terminal", "chat", "pr", "diff", "history", "sql", "markdown", "text"}

// Kind draws the icon of a tab that isn't a file: settings, profile, http,
// debug, run, terminal, chat, pr, diff, history, sql, markdown; any other
// kind is a text page.
func Kind(gtx layout.Context, st Style, kind string) layout.Dimensions {
	switch kind {
	case "sql":
		return File(gtx, st, "x.sql")
	case "markdown":
		return File(gtx, st, "x.md")
	}
	return draw(gtx, st, func(c *canvas) {
		switch kind {
		case "settings":
			// A dashed ring (stroke 2.6, dashes of 2.16) for the teeth, a
			// ring and a hub.
			const r, dash = 5.5, 2.16
			step := dash / r
			for a := 0.0; a < 2*math.Pi-1e-6; a += 2 * step {
				c.stroke(arc(8, 8, r, a, a+step), st.Muted, 2.6)
			}
			c.stroke(circle(8, 8, 4), st.Muted, 1.5)
			c.fill(circle(8, 8, 1.3), st.Muted)
		case "profile":
			c.fill(rrect(1.5, 2.5, 13, 3, 0.8), rgb(0x9a4a1c))
			c.fill(rrect(1.5, 6.5, 9, 3, 0.8), rgb(0xc2671c))
			c.fill(rrect(11, 6.5, 3.5, 3, 0.8), rgb(0x58657d))
			c.fill(rrect(1.5, 10.5, 5.5, 3, 0.8), rgb(0xf59e0b))
		case "http":
			c.fill(rrect(1.5, 2.5, 13, 11, 2.2), rgb(0x1d2a2a))
			c.stroke(rrect(1.5, 2.5, 13, 11, 2.2), rgb(0x4fb8a8), 1)
			c.stroke("M4 6.2h7.2M9.4 4.6l1.8 1.6-1.8 1.6M12 9.8H4.8M6.6 8.2L4.8 9.8l1.8 1.6", rgb(0x7fe0cf), 1.1)
		case "debug":
			c.fill(ellipse(8, 9.2, 3.6, 4.3), rgb(0x3b2a1d))
			c.stroke(ellipse(8, 9.2, 3.6, 4.3), rgb(0xf0a35e), 1)
			c.stroke("M8 5v8.4M4.4 9.2H2.3M13.7 9.2h-2.1M5 6.4L3.2 4.9M11 6.4l1.8-1.5M5 12l-1.8 1.4M11 12l1.8 1.4M6.3 4.9a1.7 1.7 0 0 1 3.4 0", rgb(0xf0a35e), 1.1)
		case "run":
			c.fill("M4.5 2.8v10.4l8.6-5.2z", rgb(0x5fbf7f))
			c.stroke("M4.5 2.8v10.4l8.6-5.2z", rgb(0x86efac), 0.9)
		case "terminal":
			c.fill(rrect(1.5, 2.5, 13, 11, 2.2), rgb(0x1d2a22))
			c.stroke(rrect(1.5, 2.5, 13, 11, 2.2), rgb(0x5fbf7f), 1)
			c.stroke("M4.3 6.2l2.3 1.8-2.3 1.8", rgb(0x86efac), 1.3)
			c.stroke("M8 10.4h3.6", rgb(0x86efac), 1.3)
		case "chat":
			c.fill("M8 1.3l1.7 4.9 5 1.8-5 1.8L8 14.7l-1.7-4.9-5-1.8 5-1.8z", rgb(0xf59e0b))
		case "pr":
			// Two commits joined by a merge arrow, like GitHub's pull
			// request icon.
			p := rgb(0xa78bfa)
			c.stroke(circle(4.2, 3.6, 1.7), p, 1.2)
			c.stroke(circle(4.2, 12.4, 1.7), p, 1.2)
			c.stroke(circle(11.8, 12.4, 1.7), p, 1.2)
			c.stroke("M4.2 5.3v5.4M11.8 10.7V6.2a1.6 1.6 0 0 0-1.6-1.6H7.4M8.8 3.2L7.4 4.6l1.4 1.4", p, 1.2)
		case "diff":
			c.page(true)
			c.fill(rrect(0.5, 7.5, 9.5, 7, 1.6), rgb(0x4a7fd4))
			c.stroke("M3 10.9h3.4M4.7 9.2v3.4", white, 1.1)
			c.stroke("M7.2 12.6h1.6", white, 1.1)
		case "history":
			c.fill(circle(8, 8, 6.2), rgb(0x2a3446))
			c.stroke(circle(8, 8, 6.2), rgb(0x82aaff), 1)
			c.stroke("M8 4.6V8l2.4 1.6", rgb(0xc7d7ff), 1.3)
		default:
			c.glyph(glyphText)
		}
	})
}

// Tools are the title bar's run toolbar icons (RunWidget.tsx's PlayIcon,
// RerunIcon, StopIcon and DebugIcon) and the widgets' caret (Lucide's
// chevron-down, the kit's ChevronDown, from its 24 grid to this one).
var Tools = []string{"play", "rerun", "stop", "debug", "caret"}

// Tool draws one of Tools. col is the stop square's and the caret's colour
// (currentColor on the web); play and rerun take --run of the web palette
// (#5fbf7f dark, #2f9e55 light), debug its fixed orange.
func Tool(gtx layout.Context, st Style, name string, col color.NRGBA) layout.Dimensions {
	run := rgb(0x2f9e55)
	if st.Dark {
		run = rgb(0x5fbf7f)
	}
	return draw(gtx, st, func(c *canvas) {
		switch name {
		case "play":
			c.fill("M4.5 2.8v10.4l8.6-5.2z", run)
		case "rerun":
			c.stroke("M13 8a5 5 0 1 1-1.5-3.6", run, 1.6)
			c.stroke("M12.6 1.8v3.3H9.3", run, 1.6)
		case "stop":
			c.fill(rrect(3.5, 3.5, 9, 9, 1.5), col)
		case "debug":
			o := rgb(0xf0a35e)
			c.stroke(ellipse(8, 9.2, 3.6, 4.3), o, 1.4)
			c.stroke("M8 5.5v7.6M4.4 9.2H2.3M13.7 9.2h-2.1M5 6.4L3.2 4.9M11 6.4l1.8-1.5M5 12l-1.8 1.4M11 12l1.8 1.4", o, 1.2)
		case "caret":
			c.stroke("M4 6l4 4 4-4", col, 1.33)
		}
	})
}

// canvas draws on the 16 x 16 grid scaled to the icon's size.
type canvas struct {
	gtx   layout.Context
	st    Style
	scale float32
}

func draw(gtx layout.Context, st Style, f func(*canvas)) layout.Dimensions {
	size := st.Size
	if size == 0 {
		size = 16
	}
	px := gtx.Dp(size)
	if px <= 0 {
		return layout.Dimensions{}
	}
	defer clip.Rect{Max: image.Pt(px, px)}.Push(gtx.Ops).Pop()
	f(&canvas{gtx: gtx, st: st, scale: float32(px) / Grid})
	return layout.Dimensions{Size: image.Pt(px, px)}
}

func (c *canvas) fill(d string, col color.NRGBA) {
	defer clip.Outline{Path: c.path(d)}.Op().Push(c.gtx.Ops).Pop()
	paint.ColorOp{Color: col}.Add(c.gtx.Ops)
	paint.PaintOp{}.Add(c.gtx.Ops)
}

func (c *canvas) stroke(d string, col color.NRGBA, width float32) {
	defer clip.Stroke{Path: c.path(d), Width: width * c.scale}.Op().Push(c.gtx.Ops).Pop()
	paint.ColorOp{Color: col}.Add(c.gtx.Ops)
	paint.PaintOp{}.Add(c.gtx.Ops)
}

func (c *canvas) page(withFold bool) {
	fill := rgb(0xffffff)
	if c.st.Dark {
		fill = rgb(0x25272c)
	}
	c.fill(pageD, fill)
	c.stroke(pageD, pageStroke, 1)
	if withFold {
		c.stroke(foldD, pageStroke, 1)
	}
}

func (c *canvas) badge(bg badge) {
	c.page(true)
	chars := len([]rune(bg.label))
	w := float32(12.5)
	switch {
	case chars <= 1:
		w = 7
	case chars == 2:
		w = 9.5
	}
	fontSize := float32(5.6)
	if chars >= 3 {
		fontSize = 4.6
	}
	c.fill(rrect(0.5, 7.5, float64(w), 7, 1.6), bg.bg)
	if c.st.Shaper == nil {
		return
	}
	fg := bg.fg
	if fg == (color.NRGBA{}) {
		fg = white
	}
	// The label, centred on the badge, on the baseline y = 12.9.
	gtx := c.gtx
	sizePx := fontSize * c.scale
	gtx.Constraints = layout.Exact(image.Pt(int(math.Round(float64(w*c.scale))), int(math.Ceil(float64(sizePx*2)))))
	rec := op.Record(gtx.Ops)
	paint.ColorOp{Color: fg}.Add(gtx.Ops)
	col := rec.Stop()
	m := op.Record(gtx.Ops)
	lb := widget.Label{Alignment: text.Middle, MaxLines: 1}
	d := lb.Layout(gtx, c.st.Shaper, font.Font{Weight: font.ExtraBold}, unit.Sp(sizePx/gtx.Metric.PxPerSp), bg.label, col)
	call := m.Stop()
	top := 12.9*c.scale - float32(d.Size.Y-d.Baseline)
	defer op.Offset(image.Pt(int(math.Round(float64(0.5*c.scale))), int(math.Round(float64(top))))).Push(gtx.Ops).Pop()
	call.Add(gtx.Ops)
}

func (c *canvas) glyph(g glyph) {
	switch g {
	case glyphImage:
		c.fill(rrect(1.5, 2.5, 13, 11, 2), rgb(0x2a2440))
		c.stroke(rrect(1.5, 2.5, 13, 11, 2), rgb(0xa78bfa), 1)
		c.fill(circle(5.3, 6, 1.3), rgb(0xc4b5fd))
		c.stroke("M2.5 12.2l3.4-3.6 2.3 2.3 2.1-2.4 3.2 3.7", rgb(0xa78bfa), 1)
	case glyphLock:
		c.page(true)
		c.fill(rrect(1, 8.5, 8, 6, 1.3), rgb(0x8a8f99))
		c.stroke("M3 8.5V7.2a2 2 0 0 1 4 0v1.3", rgb(0x8a8f99), 1.2)
	case glyphGit:
		c.fill("M8 1.2l6.8 6.8L8 14.8 1.2 8z", rgb(0xe8553a))
		c.fill(circle(6.4, 5.6, 1.1), white)
		c.fill(circle(6.4, 10.4, 1.1), white)
		c.fill(circle(10, 8, 1.1), white)
		c.stroke("M6.4 5.6v4.8M6.4 6.2l3.2 1.6", white, 0.9)
	case glyphText:
		c.page(true)
		c.stroke("M5 7.5h5M5 9.5h5M5 11.5h3.5", pageStroke, 1)
	}
}

var (
	pathMu    sync.Mutex
	pathCache = map[string][]icons.Segment{}
)

// path records the path data d scaled to the icon.
func (c *canvas) path(d string) clip.PathSpec {
	pathMu.Lock()
	segs, ok := pathCache[d]
	if !ok {
		var err error
		segs, err = icons.ParsePath(d)
		if err != nil {
			panic(err) // the data is constant and tested
		}
		pathCache[d] = segs
	}
	pathMu.Unlock()
	var p clip.Path
	p.Begin(c.gtx.Ops)
	sc := func(q f32.Point) f32.Point { return q.Mul(c.scale) }
	for _, s := range segs {
		switch s.Op {
		case icons.MoveTo:
			p.MoveTo(sc(s.P[0]))
		case icons.LineTo:
			p.LineTo(sc(s.P[0]))
		case icons.QuadTo:
			p.QuadTo(sc(s.P[0]), sc(s.P[1]))
		case icons.CubeTo:
			p.CubeTo(sc(s.P[0]), sc(s.P[1]), sc(s.P[2]))
		case icons.Close:
			p.Close()
		}
	}
	return p.End()
}

// The SVG shapes FileIcon.tsx uses besides paths, as path data.

func num(f float64) string { return strconv.FormatFloat(f, 'f', -1, 64) }

func rrect(x, y, w, h, r float64) string {
	return "M" + num(x+r) + " " + num(y) + "h" + num(w-2*r) +
		"a" + num(r) + " " + num(r) + " 0 0 1 " + num(r) + " " + num(r) + "v" + num(h-2*r) +
		"a" + num(r) + " " + num(r) + " 0 0 1 " + num(-r) + " " + num(r) + "h" + num(-(w - 2*r)) +
		"a" + num(r) + " " + num(r) + " 0 0 1 " + num(-r) + " " + num(-r) + "v" + num(-(h - 2*r)) +
		"a" + num(r) + " " + num(r) + " 0 0 1 " + num(r) + " " + num(-r) + "z"
}

func ellipse(cx, cy, rx, ry float64) string {
	return "M" + num(cx-rx) + " " + num(cy) +
		"a" + num(rx) + " " + num(ry) + " 0 1 0 " + num(2*rx) + " 0" +
		"a" + num(rx) + " " + num(ry) + " 0 1 0 " + num(-2*rx) + " 0z"
}

func circle(cx, cy, r float64) string { return ellipse(cx, cy, r, r) }

// arc is the circle's arc from angle a0 to a1 (radians, clockwise from
// the right).
func arc(cx, cy, r, a0, a1 float64) string {
	x0, y0 := cx+r*math.Cos(a0), cy+r*math.Sin(a0)
	x1, y1 := cx+r*math.Cos(a1), cy+r*math.Sin(a1)
	return "M" + num(x0) + " " + num(y0) + "A" + num(r) + " " + num(r) + " 0 0 1 " + num(x1) + " " + num(y1)
}

var white = rgb(0xffffff)

func rgb(v uint32) color.NRGBA {
	return color.NRGBA{R: uint8(v >> 16), G: uint8(v >> 8), B: uint8(v), A: 0xff}
}
