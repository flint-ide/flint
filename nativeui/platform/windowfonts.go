package platform

import (
	"slices"

	giofont "gioui.org/font"
	"gioui.org/font/gofont"
)

// The window's fonts: a theme's CSS family lists (theme.Theme.UIFont,
// MonoFont) mapped to faces the window's shapers hold, with Go and Go Mono
// (embedded, gioui.org/font/gofont) as the fallback of each list, and
// symbol faces for the glyphs the UI writes as text (▸ ⎇ ↗ ⌄ ✓ ✗ ● ⋯ ⇄ ⌘)
// that neither Go font has.

// Fallback families: the embedded Go fonts' typefaces.
const (
	GoFamily     = "Go"
	GoMonoFamily = "Go Mono"
)

// symbolFamilies are installed fonts known to hold the UI's symbols, most
// complete first; the first two installed are loaded. Checked on Linux
// (Debian's packages): DejaVu Sans, FreeSerif and Unifont have all of
// ▸ ▾ ⎇ ↗ ⌄ ✓ ✗ ● ⋯ ⇄ ⌘ ⇧ ⌥ ⌃ ↵ ⌫; DejaVu Sans Mono lacks ⎇; Inter and
// JetBrains Mono lack several. The macOS and Windows names (Apple Symbols,
// Menlo, Segoe UI Symbol) are their systems' symbol fonts and were not
// checked here (no such system to run on).
var symbolFamilies = []string{
	"DejaVu Sans", "Noto Sans Symbols 2", "Noto Sans Symbols", "Noto Sans Math", "FreeSerif", "Unifont",
	"Apple Symbols", "Menlo", "Segoe UI Symbol",
}

// WindowFonts is what a window shapes its text with.
type WindowFonts struct {
	// UIFamilies and MonoFamilies are the theme's lists with Go and Go Mono
	// appended: every family list the window draws with ends in a face it
	// holds, so text never falls back to an arbitrary face (a list of only
	// uninstalled or generic names, "monospace", would otherwise be shaped
	// with the collection's first face, a proportional one).
	UIFamilies, MonoFamilies []string
	// Mono is the editors' and terminals' face: the first installed family
	// of the mono list, else Go Mono.
	Mono giofont.FontFace
	// Collection holds, in order: the UI list's installed faces, the Go
	// fonts (Go Mono among them), the mono list's installed faces and the
	// symbol faces. A shaper made with text.NoSystemFonts and this
	// collection finds every family of UIFamilies and MonoFamilies, and
	// falls back to the symbol faces for a rune the family lacks (fontscan
	// tries the loaded faces by coverage).
	Collection []giofont.FontFace
	// Symbols are the symbol faces loaded (none when no symbol font is
	// installed: the symbols then draw as boxes).
	Symbols []giofont.FontFace
}

// ResolveWindowFonts maps the theme's lists to faces (Faces) and builds the
// collection. It reads the system's font index once per process (see
// Faces), so call it off the frame loop or before the window.
func ResolveWindowFonts(ui, mono []string) WindowFonts {
	var w WindowFonts
	w.UIFamilies = withFallback(ui, GoFamily)
	w.MonoFamilies = withFallback(mono, GoMonoFamily)
	uiFaces := Faces(ui)
	monoFaces := Faces(mono)
	goFaces := gofont.Collection()
	if f, ok := Regular(monoFaces); ok {
		w.Mono = f
	} else {
		w.Mono = goMono(goFaces)
	}
	w.Symbols = symbolFaces()
	w.Collection = append(append(append(append([]giofont.FontFace(nil), uiFaces...), goFaces...), monoFaces...), w.Symbols...)
	return w
}

// withFallback is list with fam appended unless it is in it already.
func withFallback(list []string, fam string) []string {
	out := slices.Clone(list)
	for _, f := range out {
		if normalizeFamily(f) == normalizeFamily(fam) {
			return out
		}
	}
	return append(out, fam)
}

// goMono is the regular Go Mono face of the Go collection.
func goMono(faces []giofont.FontFace) giofont.FontFace {
	for _, f := range faces {
		if string(f.Font.Typeface) == GoMonoFamily && f.Font.Style == giofont.Regular && f.Font.Weight == giofont.Normal {
			return f
		}
	}
	return faces[0]
}

// symbolFaces are the regular faces of the first two installed
// symbolFamilies.
func symbolFaces() []giofont.FontFace {
	var out []giofont.FontFace
	for _, fam := range symbolFamilies {
		if f, ok := Regular(Faces([]string{fam})); ok {
			out = append(out, f)
			if len(out) == 2 {
				break
			}
		}
	}
	return out
}
