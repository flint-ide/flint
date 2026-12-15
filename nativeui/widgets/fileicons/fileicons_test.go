package fileicons

import (
	"image"
	"image/color"
	"testing"

	"gioui.org/font/gofont"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/text"
	"gioui.org/unit"
)

func TestLookup(t *testing.T) {
	for _, c := range []struct {
		name  string
		label string
		g     glyph
	}{
		{"main.go", "GO", noGlyph},
		{"go.mod", "MOD", noGlyph},
		{"App.TSX", "TSX", noGlyph},
		{".env.local", "ENV", noGlyph},
		{"Dockerfile.dev", "DOC", noGlyph},
		{"README.md", "i", noGlyph},
		{"notes.md", "MD", noGlyph},
		{".gitignore", "", glyphGit},
		{"yarn.lock", "", glyphLock},
		{"logo.PNG", "", glyphImage},
		{"build.log", "", glyphText},
		{"LICENSE", "©", noGlyph},
		{"Makefile", "MK", noGlyph},
		{"unknown.zzz", "", noGlyph},
		{"noext", "", noGlyph},
	} {
		bg, ok, g := lookup(c.name)
		if g != c.g || ok != (c.label != "") || bg.label != c.label {
			t.Errorf("lookup(%q) = %q %v %v, want %q %v", c.name, bg.label, ok, g, c.label, c.g)
		}
	}
}

// Every icon draws (its path data parses) in a 16 dp square.
func TestEveryIconDraws(t *testing.T) {
	sh := text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	gtx := layout.Context{Ops: new(op.Ops), Metric: unit.Metric{PxPerDp: 2, PxPerSp: 2}, Constraints: layout.Exact(image.Pt(100, 100))}
	st := Style{Dark: true, Shaper: sh}
	want := image.Pt(32, 32)
	check := func(what string, d layout.Dimensions) {
		t.Helper()
		if d.Size != want {
			t.Errorf("%s: size %v, want %v", what, d.Size, want)
		}
	}
	for ext := range byExt {
		check(ext, File(gtx, st, "x."+ext))
	}
	for name := range byName {
		check(name, File(gtx, st, name))
	}
	for name := range glyphName {
		check(name, File(gtx, st, name))
	}
	for ext := range glyphExt {
		check(ext, File(gtx, st, "x."+ext))
	}
	check("page", File(gtx, st, "x.zzz"))
	for _, name := range Tools {
		check(name, Tool(gtx, st, name, color.NRGBA{A: 255}))
	}
	for _, open := range []bool{false, true} {
		for name := range folderTints {
			check(name, Folder(gtx, st, name, open))
		}
		check("folder", Folder(gtx, st, "pkg", open))
	}
	for _, k := range Kinds {
		check(k, Kind(gtx, st, k))
	}
	check("other kind", Kind(gtx, st, "other"))
}
