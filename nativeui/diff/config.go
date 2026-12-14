// Package diff is the native (Gio) port of the web UI's diff views
// (frontend/src/components/editor): DiffView (side-by-side diff of two
// revisions or of HEAD and the working tree, here also unified), MergeView
// (the merge editor for a conflicted file) and HistoryView (a file's
// commits with the selected one's change).
//
// The logic is pure and tested on its own: Model (rows, folds, changed
// words, hunk navigation), the conflict functions of merge.go and the
// request helpers of source.go. The widgets draw it with Flint's theme
// variables only. Line diffs come from flint/internal/textdiff, the code
// behind the backend's DiffAPI.Compare; files, conflicts and history come
// through the DiffSource, MergeSource and HistorySource interfaces, which
// the host implements over package main's GitAPI and WorkspaceAPI.
package diff

import (
	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/text"

	"flint/nativeui/editor"
	"flint/nativeui/theme"
)

// Config is shared by the views.
type Config struct {
	// Theme gives the colours and sizes. Nil means the dark default.
	Theme *theme.Theme
	// Face is the monospace face; zero means Go Mono (editor.GoMono).
	Face giofont.FontFace
	// Shaper must hold Face and the UI fonts, and be used on the window's
	// goroutine only. Nil means one with Face, the Go fonts and the system
	// fonts.
	Shaper *text.Shaper
	// Invalidate asks the window for a frame; it is called from background
	// goroutines when a backend call finishes. May be nil (tests).
	Invalidate func()
}

func (c Config) withDefaults() Config {
	if c.Theme == nil {
		c.Theme = theme.Default(true)
	}
	if c.Face.Face == nil {
		c.Face = editor.GoMono()
	}
	if c.Shaper == nil {
		c.Shaper = text.NewShaper(text.WithCollection(append([]giofont.FontFace{c.Face}, gofont.Collection()...)))
	}
	return c
}

func (c Config) invalidate() func() { return c.Invalidate }

// monoSize is the code font size in dp (the editor's default, 13).
func (c Config) monoSize() float32 {
	if c.Theme.MonoSize > 0 {
		return c.Theme.MonoSize
	}
	return editor.DefaultFontSize
}
