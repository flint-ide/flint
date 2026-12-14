package editor

import (
	"image/color"
	"testing"

	"flint/nativeui/editor/syntax"
)

// shell.SetTheme changes the shared *Theme in place: the syntax colours
// follow at the next frame.
func TestSyntaxPaletteFollowsAThemeChangedInPlace(t *testing.T) {
	h := newHarness(t, "package main\n")
	kw := syntax.Kind(0)
	for k := syntax.Kind(0); k < syntax.NumKinds; k++ {
		if k.ThemeVar() == "--syn-keyword" {
			kw = k
		}
	}
	want := color.NRGBA{R: 1, G: 2, B: 3, A: 255}
	h.ed.th.Vars["--syn-keyword"] = want
	h.frame()
	if h.ed.palette[kw] != want {
		t.Fatalf("keyword colour %v, want %v", h.ed.palette[kw], want)
	}
}
