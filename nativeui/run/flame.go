package run

// Flame graph math without drawing, ported from ui/src/flame.ts (the web
// UI's FlameGraph): the icicle layout zoomed into a frame, hit testing,
// search, value formatting and colours. The call tree is aggregated and
// trimmed in Go (internal/profiling).

import (
	"fmt"
	"image/color"
	"math"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
)

// Report is a profile prepared for the flame graph: internal/profiling's
// Report, mirrored because that package needs github.com/google/pprof,
// which this module doesn't depend on (the adapter converts).
type Report struct {
	Path        string
	SampleTypes []string
	SampleType  string
	// Unit of the values: "nanoseconds", "bytes", "count", …
	Unit       string
	Total      int64
	DurationNs int64
	Root       Frame
	Top        []TopEntry
	Frames     int
	Trimmed    int
}

// Frame is a frame of the call tree (profiling.Frame); Total includes the
// children.
type Frame struct {
	Name     string
	File     string
	Line     int
	Self     int64
	Total    int64
	Children []Frame
}

// TopEntry is a function of the top table (profiling.TopEntry).
type TopEntry struct {
	Name      string
	File      string
	Line      int
	Flat, Cum int64
}

// FrameRect is a frame placed on the graph (dp; rows are depths).
type FrameRect struct {
	Frame *Frame
	Path  []int
	Depth int
	X, W  float32
	// Ancestor: an ancestor of the zoomed frame, drawn full width, dimmed.
	Ancestor bool
}

// MinFrameWidth: narrower frames (dp) are not laid out, nor their children.
const MinFrameWidth = 0.5

// FlameRow is a frame's row height (dp), flameDraw.ts FLAME_ROW.
const FlameRow = 18

// FrameAt is the frame at path, nil when the path no longer exists.
func FrameAt(root *Frame, path []int) *Frame {
	f := root
	for _, i := range path {
		if i < 0 || i >= len(f.Children) {
			return nil
		}
		f = &f.Children[i]
	}
	return f
}

// LayoutFlame lays out the tree zoomed into focus (layoutFlame).
func LayoutFlame(root *Frame, focus []int, width float32) []FrameRect {
	target := focus
	if FrameAt(root, focus) == nil {
		target = nil
	}
	var rects []FrameRect
	f := root
	for d := range target {
		rects = append(rects, FrameRect{Frame: f, Path: slices.Clone(target[:d]), Depth: d, W: width, Ancestor: true})
		f = &f.Children[target[d]]
	}
	if width <= 0 || f.Total <= 0 {
		return rects
	}
	scale := width / float32(f.Total)
	var place func(fr *Frame, path []int, depth int, x, w float32)
	place = func(fr *Frame, path []int, depth int, x, w float32) {
		rects = append(rects, FrameRect{Frame: fr, Path: path, Depth: depth, X: x, W: w})
		cx := x
		for i := range fr.Children {
			c := &fr.Children[i]
			cw := float32(c.Total) * scale
			if cw >= MinFrameWidth {
				place(c, append(slices.Clone(path), i), depth+1, cx, cw)
			}
			cx += cw
		}
	}
	place(f, slices.Clone(target), len(target), 0, width)
	return rects
}

// LayoutDepth is the number of rows a layout needs.
func LayoutDepth(rects []FrameRect) int {
	m := -1
	for _, r := range rects {
		m = max(m, r.Depth)
	}
	return m + 1
}

// HitTest is the frame under a point (dp), rows rowHeight tall.
func HitTest(rects []FrameRect, x, y, rowHeight float32) (FrameRect, bool) {
	if y < 0 {
		return FrameRect{}, false
	}
	depth := int(y / rowHeight)
	for _, r := range rects {
		if r.Depth == depth && x >= r.X && x < r.X+r.W {
			return r, true
		}
	}
	return FrameRect{}, false
}

// Search is a search over the frames' names.
type Search struct {
	Matched map[*Frame]bool
	// Total counts matched frames once where matches nest.
	Total int64
}

// SearchFrames finds frames whose name contains query, ignoring case.
func SearchFrames(root *Frame, query string) Search {
	s := Search{Matched: map[*Frame]bool{}}
	q := strings.ToLower(strings.TrimSpace(query))
	if q == "" || root == nil {
		return s
	}
	var walk func(f *Frame, in bool)
	walk = func(f *Frame, in bool) {
		hit := strings.Contains(strings.ToLower(f.Name), q)
		if hit {
			s.Matched[f] = true
			if !in {
				s.Total += f.Total
			}
		}
		for i := range f.Children {
			walk(&f.Children[i], in || hit)
		}
	}
	walk(root, false)
	return s
}

// FormatValue formats a sample value in the profile's unit.
func FormatValue(v int64, unit string) string {
	x := float64(v)
	abs := math.Abs(x)
	switch unit {
	case "nanoseconds":
		switch {
		case abs >= 1e9:
			return trim3(x/1e9) + " s"
		case abs >= 1e6:
			return trim3(x/1e6) + " ms"
		case abs >= 1e3:
			return trim3(x/1e3) + " µs"
		}
		return fmt.Sprintf("%d ns", v)
	case "bytes":
		units := []string{"B", "KB", "MB", "GB", "TB"}
		i := 0
		for math.Abs(x) >= 1024 && i < len(units)-1 {
			x /= 1024
			i++
		}
		if i == 0 {
			return fmt.Sprintf("%d B", v)
		}
		return trim3(x) + " " + units[i]
	}
	switch {
	case abs >= 1e9:
		return trim3(x/1e9) + "G"
	case abs >= 1e6:
		return trim3(x/1e6) + "M"
	case abs >= 1e4:
		return trim3(x/1e3) + "k"
	}
	return strconv.FormatInt(v, 10)
}

// trim3 keeps up to 3 significant digits: 1.23, 12.3, 123.
func trim3(x float64) string {
	abs := math.Abs(x)
	digits := 2
	if abs >= 100 {
		digits = 0
	} else if abs >= 10 {
		digits = 1
	}
	s := strconv.FormatFloat(x, 'f', digits, 64)
	if digits > 0 {
		s = strings.TrimRight(strings.TrimRight(s, "0"), ".")
	}
	return s
}

// Percent is v as a share of total.
func Percent(v, total int64) string {
	if total <= 0 {
		return "0%"
	}
	p := float64(v) / float64(total) * 100
	if p >= 10 || p == 0 {
		return strconv.FormatFloat(p, 'f', 1, 64) + "%"
	}
	return strconv.FormatFloat(p, 'f', 2, 64) + "%"
}

// ShortName drops a Go function name's import path.
func ShortName(name string) string {
	head := name
	if i := strings.IndexByte(name, '('); i >= 0 {
		head = name[:i]
	}
	if i := strings.LastIndexByte(head, '/'); i >= 0 {
		return name[i+1:]
	}
	return name
}

// PackageOf is the package part of a Go function name.
func PackageOf(name string) string {
	short := ShortName(name)
	prefix := name[:len(name)-len(short)]
	if i := strings.IndexByte(short, '.'); i >= 0 {
		return prefix + short[:i]
	}
	return prefix + short
}

// FitLabel shortens text to at most chars characters, ending in "…".
func FitLabel(text string, chars int) string {
	if chars <= 1 {
		return ""
	}
	r := []rune(text)
	if len(r) <= chars {
		return text
	}
	return string(r[:chars-1]) + "…"
}

// Hash01 is a stable 0..1 value of a string (FNV-1a over UTF-16 units, as
// charCodeAt).
func Hash01(s string) float64 {
	h := uint32(0x811c9dc5)
	for _, u := range utf16Units(s) {
		h ^= uint32(u)
		h *= 0x01000193
	}
	return float64(h) / float64(0xffffffff)
}

func utf16Units(s string) []uint16 {
	var out []uint16
	for _, r := range s {
		if r >= 0x10000 {
			r -= 0x10000
			out = append(out, uint16(0xd800+(r>>10)), uint16(0xdc00+(r&0x3ff)))
		} else {
			out = append(out, uint16(r))
		}
	}
	return out
}

// MixColor mixes two colours; t = 0 gives a, 1 gives b.
func MixColor(a, b color.NRGBA, t float64) color.NRGBA {
	k := min(1, max(0, t))
	mix := func(x, y uint8) uint8 { return uint8(math.Round(float64(x) + (float64(y)-float64(x))*k)) }
	return color.NRGBA{R: mix(a.R, b.R), G: mix(a.G, b.G), B: mix(a.B, b.B), A: 0xff}
}

// FlamePalette is the flame graph's colours (style.css --flame-*).
type FlamePalette struct {
	From, To, RuntimeFrom, RuntimeTo, Match, Text color.NRGBA
}

// The --flame-* variables of frontend/src/style.css (dark :root and
// light). They are not theme variables (settings.ThemeVariables), so the
// theme package doesn't have them; they are copied here value for value.
var (
	DarkFlame  = FlamePalette{hexColor("#8f3a1a"), hexColor("#a8741a"), hexColor("#34435a"), hexColor("#4a5a74"), hexColor("#7c5cc4"), hexColor("#f4f4f5")}
	LightFlame = FlamePalette{hexColor("#f0a27a"), hexColor("#f3cd7f"), hexColor("#a9bedb"), hexColor("#c7d5e9"), hexColor("#b69cf0"), hexColor("#1f2328")}
)

func hexColor(s string) color.NRGBA {
	n, _ := strconv.ParseUint(strings.TrimPrefix(s, "#"), 16, 32)
	return color.NRGBA{R: uint8(n >> 16), G: uint8(n >> 8), B: uint8(n), A: 0xff}
}

var runtimeRE = regexp.MustCompile(`^(?:(?:runtime|syscall|reflect|sync)[./]|internal/)`)

// IsRuntimeFrame: Go runtime and system frames, in their own colour.
func IsRuntimeFrame(name string) bool { return runtimeRE.MatchString(name) }

// FrameColor is a frame's fill: one colour per package.
func FrameColor(name string, p FlamePalette) color.NRGBA {
	t := Hash01(PackageOf(name))
	if IsRuntimeFrame(name) {
		return MixColor(p.RuntimeFrom, p.RuntimeTo, t)
	}
	return MixColor(p.From, p.To, t)
}

// FrameAlpha: non-matches fade while searching, ancestors are dimmed.
func FrameAlpha(searching, matched, ancestor bool) float32 {
	if searching && !matched {
		return 0.3
	}
	if ancestor {
		return 0.55
	}
	return 1
}

// TopSort is the top table's order: "flat", "cum" or "name".
type TopSort string

// SortTop sorts the top table (descending values, ascending names).
func SortTop(rows []TopEntry, key TopSort) []TopEntry {
	out := slices.Clone(rows)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		switch key {
		case "name":
			return a.Name < b.Name
		case "cum":
			if a.Cum != b.Cum {
				return a.Cum > b.Cum
			}
			if a.Flat != b.Flat {
				return a.Flat > b.Flat
			}
		default:
			if a.Flat != b.Flat {
				return a.Flat > b.Flat
			}
			if a.Cum != b.Cum {
				return a.Cum > b.Cum
			}
		}
		return a.Name < b.Name
	})
	return out
}
