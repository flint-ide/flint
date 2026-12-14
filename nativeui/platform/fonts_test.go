package platform

import (
	"os"
	"path/filepath"
	"testing"

	giofont "gioui.org/font"
	"gioui.org/text"
	gtfont "github.com/go-text/typesetting/font"
	"github.com/go-text/typesetting/fontscan"
	"golang.org/x/image/font/gofont/gomono"
	"golang.org/x/image/font/gofont/gomonobold"
)

func resetFontCache() {
	fontCache.Lock()
	fontCache.byFamily, fontCache.files, fontCache.fps, fontCache.fpsRead = nil, nil, nil, false
	fontCache.Unlock()
}

// A fake system: Go Mono (regular and bold) installed as files.
func TestFacesFromFootprints(t *testing.T) {
	dir := t.TempDir()
	reg, bold := filepath.Join(dir, "gomono.ttf"), filepath.Join(dir, "gomonobold.ttf")
	if err := os.WriteFile(reg, gomono.TTF, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bold, gomonobold.TTF, 0o600); err != nil {
		t.Fatal(err)
	}
	calls := 0
	old := systemFootprints
	systemFootprints = func() ([]fontscan.Footprint, error) {
		calls++
		norm := gtfont.NormalizeFamily("Go Mono")
		return []fontscan.Footprint{
			{Family: norm, Location: fontscan.Location{File: bold}},
			{Family: norm, Location: fontscan.Location{File: reg}},
			{Family: gtfont.NormalizeFamily("Other"), Location: fontscan.Location{File: filepath.Join(dir, "missing.ttf")}},
		}, nil
	}
	resetFontCache()
	defer func() { systemFootprints = old; resetFontCache() }()

	faces := Faces([]string{"JetBrains Mono", `"Go Mono"`, "Other", "monospace", "-apple-system"})
	if len(faces) != 2 {
		t.Fatalf("got %d faces, want Go Mono's 2", len(faces))
	}
	r, ok := Regular(faces)
	if !ok || r.Font.Weight != giofont.Normal || r.Font.Style != giofont.Regular {
		t.Fatalf("Regular = %+v", r.Font)
	}
	if normalizeFamily(string(r.Font.Typeface)) != gtfont.NormalizeFamily("Go Mono") {
		t.Fatalf("typeface %q", r.Font.Typeface)
	}
	// Cached: the index is not read again, the same faces come back.
	again := Faces([]string{"go mono"})
	if calls != 1 || len(again) != 2 || again[0].Face != faces[0].Face {
		t.Fatalf("not cached: %d index reads, %d faces", calls, len(again))
	}

	// The faces shape text in a shaper without system fonts.
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection(faces))
	sh.LayoutString(text.Parameters{Font: r.Font, PxPerEm: 16 << 6, MaxWidth: 1000}, "func main() {}")
	if _, ok := sh.NextGlyph(); !ok {
		t.Fatal("no glyphs")
	}
}

func TestRegularEmpty(t *testing.T) {
	if _, ok := Regular(nil); ok {
		t.Fatal("a face from nothing")
	}
}

func TestNormalizeFamily(t *testing.T) {
	for in, want := range map[string]string{
		`"SF Mono"`:          gtfont.NormalizeFamily("SF Mono"),
		` 'Segoe UI' `:       gtfont.NormalizeFamily("Segoe UI"),
		"Monospace":          "monospace",
		"BlinkMacSystemFont": "blinkmacsystemfont",
		`""`:                 "",
	} {
		if got := normalizeFamily(in); got != want {
			t.Errorf("%q: %q, want %q", in, got, want)
		}
	}
}

// The real system index: a family that is commonly installed on Linux.
func TestFacesSystem(t *testing.T) {
	resetFontCache()
	defer resetFontCache()
	for _, fam := range []string{"DejaVu Sans Mono", "Liberation Mono", "JetBrains Mono", "Menlo", "Consolas"} {
		faces := Faces([]string{fam})
		if len(faces) == 0 {
			continue
		}
		r, _ := Regular(faces)
		t.Logf("%s: %d faces, regular %q %v", fam, len(faces), r.Font.Typeface, r.Font.Weight)
		return
	}
	t.Skip("none of the families is installed")
}
