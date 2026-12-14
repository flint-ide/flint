// Package preview is the preview area of Flint's native window
// (docs/design/native-ui.md): image files open in an image tab, and a
// Markdown file's tab shows its source, the rendering, or both side by side
// with the rendering kept at the section the editor shows. It ports the web
// UI's components/preview/{ImageView,MarkdownPreview}.tsx, store/preview.ts,
// lib/previewFiles.ts, the Markdown part of components/editor/FileView.tsx,
// FileOrImage in components/editor/EditorArea.tsx and previewCommands in
// commands/featureCommands.ts.
//
// Rendering and image reading are nativeui/markdown's (View, ImageView,
// Store), which do in process what PreviewAPI does for the web page
// (Markdown, Image, OpenedImage): the area calls no PreviewAPI method.
// Images and Markdown files are still "file" tabs (TabID(path)), as in the
// web UI; the files area hands them over through files.Viewer.
package preview

import (
	"path/filepath"
	"strings"
	"time"

	"gioui.org/layout"

	"flint/nativeui/editor"
	"flint/nativeui/files"
	"flint/nativeui/markdown"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls.
type Backend interface {
	// OpenURL opens an http(s) or mailto link of a preview in the browser
	// (BrowserOpenURL in MarkdownPreview.tsx).
	OpenURL(url string) error
}

// PreviewDelay is how long typing pauses before the preview follows the
// text (FileView.tsx PREVIEW_DELAY_MS).
const PreviewDelay = 150 * time.Millisecond

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// Area is the preview area.
type Area struct {
	s     *shell.Shell
	b     Backend
	store *markdown.Store
	kit   *controls.Kit

	md map[string]*mdTab // the open Markdown file tabs, by path
}

// Install registers the area: it hands images and Markdown files' tabs
// over from the files area (files.Viewer) and registers the preview
// commands.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, store: markdown.NewStore(), kit: controls.NewKit(s.Theme, s.UIShaper), md: map[string]*mdTab{}}
	if !s.Bus.Publish(files.Viewer{Open: a.openImage, Wrap: a.wrapMarkdown}) {
		s.Toast("Previews need the files area", shell.ToastError)
	}
	mdFile := func() string {
		id := s.ActiveTab()
		t, ok := s.Tab(id)
		if !ok || t.Kind != files.TabKind || !markdown.IsMarkdown(t.Path) {
			return ""
		}
		return t.Path
	}
	s.Commands.RegisterAll(
		shell.Command{ID: "preview.toggleMarkdown", Title: "Toggle Markdown Preview", Category: "View", Keywords: "md render",
			When: func() bool { return mdFile() != "" },
			Run: func() {
				if p := mdFile(); p != "" {
					m := markdown.ModePreview
					if a.store.Mode(p) == markdown.ModePreview {
						m = markdown.ModeEditor
					}
					a.SetMode(p, m)
				}
			}},
		shell.Command{ID: "preview.markdownSide", Title: "Open Markdown Preview to the Side", Category: "View", Keywords: "md render split",
			When: func() bool { return mdFile() != "" },
			Run: func() {
				if p := mdFile(); p != "" {
					a.SetMode(p, markdown.ModeSplit)
				}
			}},
	)
	shell.Subscribe(s.Bus, func(e files.Changed) { a.changed(e.Paths) })
	shell.Subscribe(s.Bus, func(e files.Edited) {
		if t := a.md[e.Path]; t != nil {
			t.edited()
		}
	})
	shell.Subscribe(s.Bus, func(e files.EditorClosed) {
		if t := a.md[e.Path]; t != nil {
			t.stop()
			delete(a.md, e.Path)
		}
	})
	shell.Subscribe(s.Bus, func(e shell.WorkspaceChanged) {
		for p, t := range a.md {
			t.view.SetPath(p, e.Workspace.Roots)
		}
	})
	return a
}

// Mode is how a Markdown file is shown (editor unless set).
func (a *Area) Mode(path string) markdown.Mode { return a.store.Mode(path) }

// SetMode shows a Markdown file as source, side by side, or rendered
// (setMarkdownMode).
func (a *Area) SetMode(path string, m markdown.Mode) {
	a.store.SetMode(path, m)
	a.s.Invalidate()
}

// SVGSource reports whether an SVG file opens as source text.
func (a *Area) SVGSource(path string) bool { return a.store.SVGSource(path) }

// changed reloads the open images that changed on disk (ImageView.tsx
// onFileChanged).
func (a *Area) changed(paths []string) {
	for _, p := range paths {
		if t, ok := a.s.Tab(files.TabID(p)); ok {
			if it, ok := t.Content.(*imageTab); ok {
				it.iv.Reload()
			}
		}
	}
}

// openImage is files.Viewer.Open: an image file opens in the image view,
// unless it is an SVG the user switched to its source (FileOrImage).
func (a *Area) openImage(r files.OpenFileRequest, background bool) bool {
	p := r.Path
	if !markdown.IsImage(p) || a.store.SVGSource(p) {
		return false
	}
	it := &imageTab{a: a, path: p}
	it.iv = markdown.NewImageView(p, a.s.Invalidate)
	if isSVG(p) {
		it.iv.OnToggleSource = func() { a.ToggleSVGSource(p) }
	}
	tab := shell.Tab{ID: files.TabID(p), Kind: files.TabKind, Title: filepath.Base(p), Tip: p, Path: p,
		Status: shell.DisplayPath(a.s.Workspace().Roots, p), Content: it}
	if background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
	return true
}

// ToggleSVGSource switches an SVG file's tab between the image and its
// source text (toggleSvgSource): the tab is opened again by the files
// area, which asks openImage first.
func (a *Area) ToggleSVGSource(path string) {
	a.store.ToggleSVGSource(path)
	id := files.TabID(path)
	if _, ok := a.s.Tab(id); ok {
		a.s.CloseTab(id)
	}
	a.s.Bus.Publish(files.OpenFileRequest{Path: path})
}

func isSVG(path string) bool { return strings.EqualFold(filepath.Ext(path), ".svg") }

// imageTab is an image file's tab (ImageView.tsx).
type imageTab struct {
	a    *Area
	path string
	iv   *markdown.ImageView
}

func (t *imageTab) Layout(gtx C) D {
	t.iv.Active = t.a.s.ActiveTab() == files.TabID(t.path)
	return t.iv.Layout(gtx, t.a.s.Theme, t.a.s.UIShaper)
}

// onLink opens a clicked link of a preview: a file of the workspace in a
// tab, a web or mail link in the browser (MarkdownPreview.tsx onClick).
func (a *Area) onLink(l markdown.Link) {
	switch l.Kind {
	case markdown.LinkExternal:
		href := l.Href
		go func() {
			if err := a.b.OpenURL(href); err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
			}
		}()
	case markdown.LinkFile:
		a.s.Bus.Publish(files.OpenFileRequest{Path: l.Path})
	}
}

// wrapMarkdown is files.Viewer.Wrap: a Markdown file's tab gets the mode
// switch and the preview (FileView.tsx md-layout).
func (a *Area) wrapMarkdown(path string, ed *editor.Editor, edit layout.Widget) layout.Widget {
	if !markdown.IsMarkdown(path) {
		return nil
	}
	t := &mdTab{a: a, path: path, ed: ed, edit: edit, top: -1}
	t.view = markdown.New(markdown.Options{Path: path, Roots: a.s.Workspace().Roots, OnLink: a.onLink, Invalidate: a.s.Invalidate})
	t.seg.Value = string(markdown.ModeEditor)
	a.md[path] = t
	return t.Layout
}
