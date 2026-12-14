package platform

import (
	"strings"
	"testing"

	giofont "gioui.org/font"
	"gioui.org/text"
	"github.com/go-text/typesetting/fontscan"
)

// advances shapes s in one line and returns each glyph's advance.
func advances(sh *text.Shaper, tf string, s string) []int {
	sh.LayoutString(text.Parameters{Font: giofont.Font{Typeface: giofont.Typeface(tf)}, PxPerEm: 16 << 6, MaxWidth: 1 << 20}, s)
	var out []int
	for {
		g, ok := sh.NextGlyph()
		if !ok {
			return out
		}
		out = append(out, g.Advance.Round())
	}
}

// Nothing of the theme's lists installed: the window still draws its UI in
// Go and its code in Go Mono, never the mono list in a proportional face.
func TestResolveWindowFontsFallback(t *testing.T) {
	old := systemFootprints
	systemFootprints = func() ([]fontscan.Footprint, error) { return nil, nil }
	resetFontCache()
	defer func() { systemFootprints = old; resetFontCache() }()

	w := ResolveWindowFonts([]string{"-apple-system", "Inter", "sans-serif"}, []string{"JetBrains Mono", "monospace"})
	if got := w.UIFamilies[len(w.UIFamilies)-1]; got != GoFamily {
		t.Fatalf("UI list ends in %q", got)
	}
	if got := w.MonoFamilies[len(w.MonoFamilies)-1]; got != GoMonoFamily {
		t.Fatalf("mono list ends in %q", got)
	}
	if string(w.Mono.Font.Typeface) != GoMonoFamily || w.Mono.Font.Weight != giofont.Normal {
		t.Fatalf("mono face %+v", w.Mono.Font)
	}
	if len(w.Symbols) != 0 {
		t.Fatal("symbol faces from an empty index")
	}
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection(w.Collection))
	mono := advances(sh, strings.Join(w.MonoFamilies, ", "), "iW")
	if len(mono) != 2 || mono[0] != mono[1] {
		t.Fatalf("mono advances %v: not monospace", mono)
	}
	ui := advances(sh, strings.Join(w.UIFamilies, ", "), "iW")
	if len(ui) != 2 || ui[0] == ui[1] {
		t.Fatalf("UI advances %v: want a proportional face", ui)
	}
	// Already ending in the fallback: not appended twice.
	if got := withFallback([]string{"Go Mono"}, GoMonoFamily); len(got) != 1 {
		t.Fatalf("withFallback = %q", got)
	}
}

// On this system: the symbols the UI writes as text are in a symbol face.
func TestSymbolFacesSystem(t *testing.T) {
	resetFontCache()
	defer resetFontCache()
	faces := symbolFaces()
	if len(faces) == 0 {
		t.Skip("no symbol font installed")
	}
	for _, r := range "▸⎇↗⌄✓✗●⋯⇄⌘" {
		found := false
		for _, f := range faces {
			if _, ok := f.Face.Face().NominalGlyph(r); ok {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("%c in none of %d symbol faces", r, len(faces))
		}
	}
	t.Logf("symbol faces: %s", faces[0].Font.Typeface)
}
