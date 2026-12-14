package extensions

import (
	"slices"
	"testing"

	"flint/internal/extensions/host"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/lsp"
	"flint/nativeui/shell"
)

type editorTab struct{ ed *editor.Editor }

func (t editorTab) Layout(gtx shell.C) shell.D { return t.ed.Layout(gtx) }

func TestDecorationsInTheEditor(t *testing.T) {
	set := host.DecorationSetInfo{ID: "acme.x.lint", Title: "Lint", Default: true}
	ext := host.Info{ID: "acme.x", Name: "Acme", Enabled: true, DecorationSets: []host.DecorationSetInfo{set}}
	s, h, b, a := start(t, ext)
	const p = "/p/a.go"
	var ed *editor.Editor
	h.Do(func() {
		if _, err := s.RegisterTabKind(shell.TabKind{ID: files.TabKind}); err != nil {
			t.Fatal(err)
		}
		ed = editor.New(editor.Config{Theme: s.Theme})
		ed.SetText("package a\nfunc b() {}\n")
		s.OpenTab(shell.Tab{ID: files.TabID(p), Kind: files.TabKind, Title: "a.go", Path: p, Content: editorTab{ed}})
		s.Bus.Publish(files.EditorOpened{Path: p, Editor: ed})
	})
	h.Eventually(t, func() bool { return a.Documents()[p] == 1 })
	decos := []host.Decoration{
		{Kind: "diagnostic", ID: "d1", Line: 1, EndLine: 1, From: 0, To: 7, Severity: "error", Message: "bad",
			Actions: []host.DecorationAction{{ID: "fix", Label: "Fix it"}}},
		{Kind: "gutter", Line: 2, EndLine: 2, To: -1, Severity: "ok", Icon: "check", Message: "fine",
			Actions: []host.DecorationAction{{ID: "run", Label: "Run it", Command: &host.CommandRef{ID: "acme.x.run"}}}},
		{Kind: "inline", Line: 2, EndLine: 2, To: -1, Severity: "info", Text: "3 refs", Message: "References",
			Command: &host.CommandRef{ID: "acme.x.refs"}},
		{Kind: "highlight", Line: 1, EndLine: 1, From: 8, To: 9, Severity: "warning", Message: "hot",
			Actions: []host.DecorationAction{{ID: "cool", Label: "Cool it"}}},
		{Kind: "highlight", Line: 2, EndLine: 2, To: -1, Severity: "ok"},
	}
	s.Bus.Publish(DecorationsEvent{Extension: "acme.x", Set: "acme.x.lint", Path: p, Version: 1, Decorations: decos})
	h.Eventually(t, func() bool { return len(ed.DiagnosticsFor(layerOf("acme.x.lint"))) == 1 })
	h.Do(func() {
		x := ed.DiagnosticsFor(layerOf("acme.x.lint"))[0]
		if x.Message != "bad" || x.Source != "Lint" || x.Severity != editor.SeverityError || x.To != (buffer.Pos{Line: 0, Col: 7}) ||
			len(x.Actions) != 1 || x.Actions[0].Name != "Fix it" {
			t.Errorf("diagnostic %+v", x)
		}
		if len(ed.Diagnostics()) != 0 {
			t.Error("the language server's diagnostics are left alone")
		}
		ms := ed.GutterMarks(layerOf("acme.x.lint"))
		if len(ms) != 2 || ms[0].Line != 0 || ms[0].Color != "--danger" || ms[0].Tooltip != "bad\nClick for quick fixes" ||
			ms[1].Line != 1 || ms[1].Shape != editor.MarkPassed || ms[1].Color != "--ok" || ms[1].Tooltip != "fine\nClick for quick fixes" {
			t.Errorf("marks %+v", ms)
		}
		// Inline: a line note whose click runs its command; highlight: a
		// background over the range, or the whole line.
		ns := ed.LineNotesFor(layerOf("acme.x.lint"))
		if len(ns) != 1 || ns[0].Line != 1 || ns[0].Text != "3 refs" || ns[0].Tooltip != "References" || ns[0].Click == nil {
			t.Errorf("notes %+v", ns)
		}
		hs := ed.HighlightsFor(layerOf("acme.x.lint"))
		if len(hs) != 2 || hs[0].From != (buffer.Pos{Col: 8}) || hs[0].To != (buffer.Pos{Col: 9}) || hs[0].Lines || hs[0].Color != "--warn" ||
			!hs[1].Lines || hs[1].From != (buffer.Pos{Line: 1}) || hs[1].To != (buffer.Pos{Line: 1, Col: 11}) || hs[1].Color != "--ok" {
			t.Errorf("highlights %+v", hs)
		}
		ns[0].Click(1)
		// The gutter mark's click lists its quick fixes; one with a command runs it.
		ms[1].Click(1, 0)
		items := s.MenuItems()
		if !s.MenuOpen() || len(items) != 1 || items[0].Label != "Run it" {
			t.Fatalf("menu %+v", items)
		}
		items[0].Run()
	})
	h.Eventually(t, func() bool {
		return slices.ContainsFunc(b.called(), func(c string) bool { return c == "Execute acme.x acme.x.run " }) &&
			slices.ContainsFunc(b.called(), func(c string) bool { return c == "Execute acme.x acme.x.refs " })
	})
	// The diagnostic's action asks for edits and applies them.
	h.Do(func() { ed.DiagnosticsFor(layerOf("acme.x.lint"))[0].Actions[0].Run() })
	h.Eventually(t, func() bool { return ed.Text() == "xpackage a\nfunc b() {}\n" })
	if !slices.Contains(b.called(), "EditorAction acme.x fix") {
		t.Fatalf("calls %q", b.called())
	}
	// The command at the cursor; hiding and showing.
	h.Do(func() {
		ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: 0, Col: 2})}, 0)
		if fixes := a.fixesOnLine(p, 0, &buffer.Pos{Line: 0, Col: 2}); len(fixes) != 1 || fixes[0].label != "Fix it" {
			t.Errorf("fixes %+v", fixes)
		}
		if fixes := a.fixesOnLine(p, 0, nil); len(fixes) != 2 || fixes[1].label != "Cool it" {
			t.Errorf("fixes on the line %+v", fixes)
		}
		// They share the language server's quick-fix menu.
		var shared []string
		s.Bus.Publish(lsp.QuickFixesAt{Path: p, At: buffer.Pos{Line: 0, Col: 2}, Add: func(m shell.MenuItem) { shared = append(shared, m.Label) }})
		if !slices.Equal(shared, []string{"Fix it"}) {
			t.Errorf("shared %q", shared)
		}
		ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Line: 1})}, 0)
		s.Commands.Run("extensions.quickFix")
		if items := s.MenuItems(); len(items) != 1 || items[0].Label != "Run it" {
			t.Errorf("quick fixes %+v", items)
		}
		s.Commands.Run("extensions.toggleDecorations")
		if len(ed.DiagnosticsFor(layerOf("acme.x.lint"))) != 0 || len(ed.GutterMarks(layerOf("acme.x.lint"))) != 0 ||
			len(ed.HighlightsFor(layerOf("acme.x.lint"))) != 0 || len(ed.LineNotesFor(layerOf("acme.x.lint"))) != 0 {
			t.Error("not hidden")
		}
		s.Commands.Run("extensions.toggleDecorations")
		if len(ed.DiagnosticsFor(layerOf("acme.x.lint"))) != 1 {
			t.Error("not shown again")
		}
	})
	// Cleared: gone from the editor.
	s.Bus.Publish(DecorationsCleared{Extension: "acme.x"})
	h.Eventually(t, func() bool {
		return len(ed.DiagnosticsFor(layerOf("acme.x.lint"))) == 0 && len(ed.GutterMarks(layerOf("acme.x.lint"))) == 0 &&
			len(ed.HighlightsFor(layerOf("acme.x.lint"))) == 0 && len(ed.LineNotesFor(layerOf("acme.x.lint"))) == 0
	})
	h.Do(func() {
		s.Commands.Run("extensions.quickFix")
		if !slices.Contains(s.Toasts(), "No extension quick fixes on this line") {
			t.Errorf("toasts %q", s.Toasts())
		}
	})
}

func TestEditChanges(t *testing.T) {
	ed := editor.New(editor.Config{})
	ed.SetText("héllo\n😀x\n")
	got, why := EditChanges(ed, []host.TextEdit{{Line: 2, From: 2, To: 3, Text: "y"}, {Line: 1, From: 1, EndLine: 1, To: 2, Text: "e"}})
	if why != "" || len(got) != 2 || got[0].From != (buffer.Pos{Line: 0, Col: 1}) || got[0].To != (buffer.Pos{Line: 0, Col: 3}) ||
		got[1].From != (buffer.Pos{Line: 1, Col: 4}) || got[1].To != (buffer.Pos{Line: 1, Col: 5}) {
		t.Fatalf("%+v %q", got, why)
	}
	for _, c := range []struct {
		edits []host.TextEdit
		why   string
	}{
		{[]host.TextEdit{{Line: 9, Text: "x"}}, "an edit is outside the document"},
		{[]host.TextEdit{{Line: 1, From: 9, To: 9}}, "an edit is outside the document"},
		{[]host.TextEdit{{Line: 1, From: 3, To: 1}}, "an edit is outside the document"},
		{[]host.TextEdit{{Line: 1, From: 0, To: 3}, {Line: 1, From: 2, To: 4}}, "two edits overlap"},
	} {
		if _, why := EditChanges(ed, c.edits); why != c.why {
			t.Errorf("%+v: %q", c.edits, why)
		}
	}
}
