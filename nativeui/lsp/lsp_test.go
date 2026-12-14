package lsp

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"

	"gioui.org/f32"

	"flint/internal/completions"
	ilsp "flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/internal/settings"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// fake is a Backend that records its calls and answers from its fields.
type fake struct {
	mu    sync.Mutex
	calls []string

	types    []ilsp.FileType
	set      settings.Settings
	locs     []ilsp.Location
	refs     []ilsp.Location
	target   ilsp.RenameTarget
	rename   ilsp.WorkspaceEdit
	actions  []ilsp.CodeAction
	action   ilsp.WorkspaceEdit
	format   []ilsp.TextEdit
	imports  ilsp.WorkspaceEdit
	symbols  []ilsp.Symbol
	wsyms    []ilsp.WorkspaceSymbol
	sig      ilsp.SignatureHelp
	comp     ilsp.CompletionList
	hover    string
	diskErr  error
	explain  ilsp.Status
	suggest  string
	suggErr  error
	snapshot []mcptools.EditorSnapshot
	reqs     []completions.Request
}

func (f *fake) note(format string, args ...any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, fmt.Sprintf(format, args...))
}

func (f *fake) Calls() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fake) has(call string) bool { return slices.Contains(f.Calls(), call) }

func (f *fake) FileTypes() []ilsp.FileType      { f.note("FileTypes"); return f.types }
func (f *fake) Explain(path string) ilsp.Status { f.note("Explain %s", path); return f.explain }
func (f *fake) Open(root, path, text string) ilsp.Status {
	f.note("Open %s %s %q", root, path, text)
	return ilsp.Status{}
}
func (f *fake) Change(path, text string) { f.note("Change %s %q", path, text) }
func (f *fake) Saved(path string)        { f.note("Saved %s", path) }
func (f *fake) Close(path string)        { f.note("Close %s", path) }
func (f *fake) Completion(path string, l, c int) (ilsp.CompletionList, error) {
	f.note("Completion %s %d:%d", path, l, c)
	return f.comp, nil
}
func (f *fake) Hover(path string, l, c int) (string, error) {
	f.note("Hover %s %d:%d", path, l, c)
	return f.hover, nil
}
func (f *fake) Definition(path string, l, c int) ([]ilsp.Location, error) {
	f.note("Definition %s %d:%d", path, l, c)
	return f.locs, nil
}
func (f *fake) References(path string, l, c int) ([]ilsp.Location, error) {
	f.note("References %s %d:%d", path, l, c)
	return f.refs, nil
}
func (f *fake) Implementation(path string, l, c int) ([]ilsp.Location, error) {
	f.note("Implementation %s %d:%d", path, l, c)
	return nil, nil
}
func (f *fake) TypeDefinition(path string, l, c int) ([]ilsp.Location, error) {
	f.note("TypeDefinition %s %d:%d", path, l, c)
	return nil, errors.New("no server")
}
func (f *fake) PrepareRename(path string, l, c int) (ilsp.RenameTarget, error) {
	f.note("PrepareRename %s %d:%d", path, l, c)
	return f.target, nil
}
func (f *fake) Rename(path string, l, c int, name string) (ilsp.WorkspaceEdit, error) {
	f.note("Rename %s %d:%d %s", path, l, c, name)
	return f.rename, nil
}
func (f *fake) Format(path string, tabSize int, spaces bool) ([]ilsp.TextEdit, error) {
	f.note("Format %s %d %v", path, tabSize, spaces)
	return f.format, nil
}
func (f *fake) CodeActions(path string, r ilsp.Range, only []string) ([]ilsp.CodeAction, error) {
	f.note("CodeActions %s %v %v", path, r, only)
	return f.actions, nil
}
func (f *fake) ApplyCodeAction(path string, id int) (ilsp.WorkspaceEdit, error) {
	f.note("ApplyCodeAction %s %d", path, id)
	return f.action, nil
}
func (f *fake) OrganizeImports(path string) (ilsp.WorkspaceEdit, error) {
	f.note("OrganizeImports %s", path)
	return f.imports, nil
}
func (f *fake) DocumentSymbols(path string) ([]ilsp.Symbol, error) {
	f.note("DocumentSymbols %s", path)
	return f.symbols, nil
}
func (f *fake) WorkspaceSymbols(q string) ([]ilsp.WorkspaceSymbol, error) {
	f.note("WorkspaceSymbols %s", q)
	return f.wsyms, nil
}
func (f *fake) SignatureHelp(path string, l, c int) (ilsp.SignatureHelp, error) {
	f.note("SignatureHelp %s %d:%d", path, l, c)
	return f.sig, nil
}
func (f *fake) SignatureTriggers(path string) []string {
	f.note("SignatureTriggers %s", path)
	return []string{"(", ",", "["}
}
func (f *fake) ApplyToDisk(path string, edits []ilsp.TextEdit) error {
	f.note("ApplyToDisk %s %d", path, len(edits))
	return f.diskErr
}
func (f *fake) UpdateEditorContext(s mcptools.EditorSnapshot) error {
	f.mu.Lock()
	f.snapshot = append(f.snapshot, s)
	f.mu.Unlock()
	f.note("UpdateEditorContext")
	return nil
}
func (f *fake) Complete(_ context.Context, editor string, req completions.Request) (string, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	f.mu.Unlock()
	f.note("Complete %s %s", editor, req.Path)
	return f.suggest, f.suggErr
}
func (f *fake) Settings() settings.Settings { f.note("Settings"); return f.set }

var goTypes = []ilsp.FileType{
	{Language: "go", Label: "Go", Extensions: []string{".go"}, Server: true, Builtin: true},
	{Language: "markdown", Label: "Markdown", Extensions: []string{".md"}},
}

// setup installs the area with a workspace /p and file types loaded.
func setup(t *testing.T, f *fake) (*shell.Shell, *shelltest.Host, *Area) {
	t.Helper()
	if f.types == nil {
		f.types = goTypes
	}
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
		a.Start()
	})
	h.Eventually(t, func() bool { return a.typesSet })
	return s, h, a
}

// open publishes EditorOpened for a new editor holding text, and opens a
// tab for it (the files area's part).
func open(t *testing.T, s *shell.Shell, h *shelltest.Host, path, text string) *editor.Editor {
	t.Helper()
	var ed *editor.Editor
	h.Do(func() {
		_, _ = s.RegisterTabKind(shell.TabKind{ID: files.TabKind}) // once; later calls fail
		ed = editor.New(editor.Config{Theme: s.Theme})
		ed.SetText(text)
		s.OpenTab(shell.Tab{ID: files.TabID(path), Kind: files.TabKind, Title: path, Path: path, Content: tabContent{}})
	})
	s.Bus.Publish(files.EditorOpened{Path: path, Editor: ed})
	return ed
}

type tabContent struct{}

func (tabContent) Layout(gtx shell.C) shell.D { return shell.D{} }

func waitCall(t *testing.T, h *shelltest.Host, f *fake, call string) {
	t.Helper()
	h.Eventually(t, func() bool { return f.has(call) })
}

func TestDocumentSync(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "package a\n")
	waitCall(t, h, f, `Open /p /p/a.go "package a\n"`)
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() {
		ed.ApplyEdits([]buffer.Edit{{From: buffer.Pos{Line: 1}, To: buffer.Pos{Line: 1}, Text: "var x int\n"}})
	})
	s.Bus.Publish(files.Edited{Path: "/p/a.go", Editor: ed})
	waitCall(t, h, f, `Change /p/a.go "package a\nvar x int\n"`)
	s.Bus.Publish(files.Saved{Path: "/p/a.go", Text: ed.Text()})
	waitCall(t, h, f, "Saved /p/a.go")
	s.Bus.Publish(files.EditorClosed{Path: "/p/a.go"})
	waitCall(t, h, f, "Close /p/a.go")
	h.Do(func() {
		if len(a.docs) != 0 || ed.Hooks.Definition != nil {
			t.Error("closed editor still tracked or hooked")
		}
	})
	// No language server for Markdown, and none outside a workspace.
	open(t, s, h, "/p/README.md", "# hi\n")
	s.Bus.Publish(files.Saved{Path: "/p/README.md"})
	h.Do(func() {})
	h.Do(func() {
		if d := a.docs["/p/README.md"]; d == nil || d.on || d.ed.Hooks.Definition != nil {
			t.Error("README.md attached to a language server")
		}
	})
	for _, c := range f.Calls() {
		if strings.Contains(c, "README") {
			t.Errorf("call for a file without a server: %s", c)
		}
	}
}

func TestAttachWhenFileTypesArrive(t *testing.T) {
	f := &fake{types: goTypes}
	s, h := shelltest.New(t, false)
	var a *Area
	h.Do(func() {
		a = Install(s, f)
		s.SetWorkspace(shell.Workspace{Roots: []string{"/p"}})
	})
	ed := open(t, s, h, "/p/a.go", "package a\n")
	h.Do(func() {
		if ed.Hooks.Definition != nil || ed.Hooks.InlineSuggest == nil {
			t.Error("before the file types: language hooks set, or the AI hook missing")
		}
		a.Start()
	})
	waitCall(t, h, f, `Open /p /p/a.go "package a\n"`)
	h.Eventually(t, func() bool { return ed.Hooks.Definition != nil })
	// Another folder becomes the file's: closed and opened there.
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/p", "/p/sub"}}) })
	h.Do(func() {})
	open(t, s, h, "/p/sub/b.go", "package b\n")
	waitCall(t, h, f, `Open /p/sub /p/sub/b.go "package b\n"`)
	h.Do(func() { s.SetWorkspace(shell.Workspace{Roots: []string{"/q"}}) })
	waitCall(t, h, f, "Close /p/sub/b.go")
	waitCall(t, h, f, `Open /q /p/sub/b.go "package b\n"`)
}

func TestDiagnostics(t *testing.T) {
	f := &fake{}
	s, h, _ := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "s := \"é😀x\"\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	s.Bus.Publish(Diagnostics{Path: "/p/a.go", Diagnostics: []ilsp.Diagnostic{
		{Range: ilsp.Range{Start: ilsp.Position{Character: 6}, End: ilsp.Position{Character: 9}}, Severity: 1, Message: "bad", Source: "compiler"},
		{Range: ilsp.Range{Start: ilsp.Position{Character: 0}, End: ilsp.Position{Character: 1}}, Severity: 4, Message: "hint"},
	}})
	var ds []editor.Diagnostic
	h.Eventually(t, func() bool { ds = ed.Diagnostics(); return len(ds) == 2 })
	// Sorted by position: the hint first; UTF-16 6..9 is "é😀" (bytes 6..12).
	if ds[0].Severity != editor.SeverityInfo || len(ds[0].Actions) != 0 {
		t.Errorf("hint: %+v", ds[0])
	}
	if ds[1].From != (buffer.Pos{Col: 6}) || ds[1].To != (buffer.Pos{Col: 12}) || ds[1].Source != "compiler" ||
		len(ds[1].Actions) != 3 || ds[1].Actions[0].Name != "Quick fix…" || ds[1].Actions[1].Name != "Fix with agent" ||
		ds[1].Actions[2].Name != "Fix all 2 in file" {
		t.Errorf("error: %+v", ds[1])
	}
	f.actions = []ilsp.CodeAction{{ID: 1, Title: "Fix", Kind: "quickfix"}}
	h.Do(ds[1].Actions[0].Run)
	waitCall(t, h, f, "CodeActions /p/a.go {{0 6} {0 6}} [quickfix]")
	s.Bus.Publish(Diagnostics{Path: "/p/a.go"})
	h.Eventually(t, func() bool { return len(ed.Diagnostics()) == 0 })
}

func TestDefinitionAndUsages(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	var opened []files.OpenFileRequest
	shell.Subscribe(s.Bus, func(e files.OpenFileRequest) { opened = append(opened, e) })
	var pickers []shell.Picker
	h.Do(func() { a.openPicker = func(p shell.Picker) { pickers = append(pickers, p) } })
	ed := open(t, s, h, "/p/a.go", "package a\n\nfunc Foo() {}\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")

	// None: a toast.
	h.Do(func() { ed.Hooks.Definition(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "No definition found") })

	// One in the same file: opened and selected.
	f.locs = []ilsp.Location{{Path: "/p/a.go", Range: ilsp.Range{Start: ilsp.Position{Line: 2, Character: 5}, End: ilsp.Position{Line: 2, Character: 8}}}}
	h.Do(func() { ed.Hooks.Definition(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return len(opened) == 1 })
	h.Do(func() {
		c := ed.Doc().PrimaryCursor()
		if opened[0] != (files.OpenFileRequest{Path: "/p/a.go", Line: 3}) || c.Anchor != (buffer.Pos{Line: 2, Col: 5}) || c.Head != (buffer.Pos{Line: 2, Col: 8}) {
			t.Errorf("opened %+v, cursor %+v", opened, c)
		}
	})

	// One in a file not open yet: selected once its editor opens.
	f.locs = []ilsp.Location{{Path: "/p/b.go", Range: ilsp.Range{Start: ilsp.Position{Line: 1, Character: 1}, End: ilsp.Position{Line: 1, Character: 2}}}}
	h.Do(func() { ed.Hooks.Definition(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return len(opened) == 2 })
	eb := open(t, s, h, "/p/b.go", "package b\nxy\n")
	h.Eventually(t, func() bool {
		c := eb.Doc().PrimaryCursor()
		return c.Anchor == buffer.Pos{Line: 1, Col: 1} && c.Head == buffer.Pos{Line: 1, Col: 2}
	})

	// Several: listed as usages of the word at the cursor.
	f.locs = append(f.locs, ilsp.Location{Path: "/p/c.go", Preview: "Foo()"})
	h.Do(func() { ed.Hooks.Definition(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return len(pickers) == 1 })
	if pickers[0].Placeholder != "2 usages of Foo" {
		t.Errorf("placeholder %q", pickers[0].Placeholder)
	}
	var items []shell.PickItem
	h.Do(func() { pickers[0].Query("", func(it []shell.PickItem) { items = it }) })
	if len(items) != 2 || items[0].Label != "b.go:2" || items[1].Detail != "Foo()  ·  c.go" {
		t.Errorf("items %+v", items)
	}

	// Find usages lists even one.
	f.refs = f.locs[:1]
	h.Do(func() { ed.Hooks.FindUsages(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return len(pickers) == 2 })
	h.Do(func() { ed.Hooks.Implementation(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "No implementations found") })
	h.Do(func() { ed.Hooks.TypeDefinition(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "no server") })
}

func TestRequestsSendPendingEditsFirst(t *testing.T) {
	f := &fake{}
	s, h, _ := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "package a\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() { ed.ApplyEdits([]buffer.Edit{{From: buffer.Pos{Line: 1}, To: buffer.Pos{Line: 1}, Text: "x"}}) })
	s.Bus.Publish(files.Edited{Path: "/p/a.go", Editor: ed})
	h.Do(func() { ed.Hooks.Hover(buffer.Pos{Line: 1, Col: 1}) }) // before the debounce
	waitCall(t, h, f, "Hover /p/a.go 1:1")
	calls := f.Calls()
	ci, hi := slices.Index(calls, `Change /p/a.go "package a\nx"`), slices.Index(calls, "Hover /p/a.go 1:1")
	if ci < 0 || ci > hi {
		t.Fatalf("calls %q: the change must come first", calls)
	}
}

func TestRenameAndWorkspaceEdit(t *testing.T) {
	f := &fake{target: ilsp.RenameTarget{Known: true, Range: ilsp.Range{Start: ilsp.Position{Line: 2, Character: 5}, End: ilsp.Position{Line: 2, Character: 8}}}}
	s, h, _ := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "package a\n\nfunc Foo() {}\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	f.rename = ilsp.WorkspaceEdit{Files: []ilsp.FileEdit{
		{Path: "/p/a.go", Edits: []ilsp.TextEdit{{Range: f.target.Range, NewText: "Bar"}}},
		{Path: "/p/b.go", Edits: []ilsp.TextEdit{{NewText: "x"}, {NewText: "y"}}},
	}}
	h.Do(func() { ed.Hooks.Rename(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, s.PromptOpen)
	h.Do(func() {
		if s.PromptValue() != "Foo" {
			t.Errorf("prompt holds %q", s.PromptValue())
		}
		s.AnswerPrompt(true) // the same name: nothing
	})
	h.Do(func() { ed.Hooks.Rename(buffer.Pos{Line: 2, Col: 6}) })
	h.Eventually(t, s.PromptOpen)
	h.Do(func() {
		s.SetPromptValue(" Bar ")
		s.AnswerPrompt(true)
	})
	waitCall(t, h, f, "Rename /p/a.go 2:6 Bar")
	waitCall(t, h, f, "ApplyToDisk /p/b.go 2")
	h.Eventually(t, func() bool { return ed.Text() == "package a\n\nfunc Bar() {}\n" })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Renamed Foo to Bar: 3 edits in 2 files") })
	if f.has("ApplyToDisk /p/a.go 1") {
		t.Error("the open file was written to disk")
	}

	// A failure on disk: nothing changes in the editors.
	f.diskErr = errors.New("denied")
	s.Bus.Publish(ApplyEdit{Edit: ilsp.WorkspaceEdit{Files: []ilsp.FileEdit{
		{Path: "/p/a.go", Edits: []ilsp.TextEdit{{NewText: "// x\n"}}},
		{Path: "/p/c.go", Edits: []ilsp.TextEdit{{NewText: "x"}}},
	}}})
	h.Eventually(t, func() bool {
		return slices.Contains(s.Toasts(), "Language server edit stopped at /p/c.go: denied.")
	})
	h.Do(func() {
		if ed.Text() != "package a\n\nfunc Bar() {}\n" {
			t.Errorf("editor changed after a failed edit: %q", ed.Text())
		}
	})
}

func TestRenameWithoutKnownTarget(t *testing.T) {
	f := &fake{}
	s, h, _ := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "a := b +  c\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() { ed.Hooks.Rename(buffer.Pos{Col: 8}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Nothing to rename here: put the cursor on a name") })
	h.Do(func() { ed.Hooks.Rename(buffer.Pos{Col: 5}) })
	h.Eventually(t, func() bool { return s.PromptOpen() && s.PromptValue() == "b" })
}

func TestCodeActionsFormatImports(t *testing.T) {
	f := &fake{actions: []ilsp.CodeAction{
		{ID: 1, Title: "Organize", Kind: "source.organizeImports"},
		{ID: 2, Title: "Extract", Kind: "refactor.extract"},
		{ID: 3, Title: "Fix it", Kind: "quickfix"},
		{ID: 4, Title: "Inline", Kind: "refactor.inline", Disabled: "not here"},
	}}
	s, h, a := setup(t, f)
	var menus [][]shell.MenuItem
	h.Do(func() { a.openMenu = func(m []shell.MenuItem) { menus = append(menus, m) } })
	ed := open(t, s, h, "/p/a.go", "package a\nimport \"os\"\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() { ed.Hooks.CodeActions(buffer.Pos{Line: 1}, buffer.Pos{Line: 1, Col: 6}, f32.Point{}) })
	h.Eventually(t, func() bool { return len(menus) == 1 })
	var labels []string
	for _, m := range menus[0] {
		labels = append(labels, m.Label)
	}
	if !slices.Equal(labels, []string{"Fix it", "Extract", "Inline", "Organize"}) || !menus[0][2].Disabled || menus[0][2].Hint != "not here" {
		t.Fatalf("menu %+v", menus[0])
	}
	f.action = ilsp.WorkspaceEdit{Files: []ilsp.FileEdit{{Path: "/p/a.go", Edits: []ilsp.TextEdit{{NewText: "// fixed\n"}}}}}
	h.Do(menus[0][0].Run)
	waitCall(t, h, f, "ApplyCodeAction /p/a.go 3")
	h.Eventually(t, func() bool { return strings.HasPrefix(ed.Text(), "// fixed\n") })

	f.actions = nil
	h.Do(func() { ed.Hooks.CodeActions(buffer.Pos{}, buffer.Pos{}, f32.Point{}) })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "No quick fixes or refactorings here") })

	// Format: Go files indent with tabs.
	f.format = []ilsp.TextEdit{{Range: ilsp.Range{Start: ilsp.Position{Line: 2}, End: ilsp.Position{Line: 2, Character: 6}}, NewText: "import"}}
	h.Do(func() { ed.Hooks.Format() })
	waitCall(t, h, f, "Format /p/a.go 4 false")
	h.Eventually(t, func() bool { return ed.Text() == "// fixed\npackage a\nimport \"os\"\n" })

	// Organize imports with nothing to do.
	h.Do(func() { ed.Hooks.OrganizeImports() })
	waitCall(t, h, f, "OrganizeImports /p/a.go")
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "Imports are already in order") })
	f.imports = ilsp.WorkspaceEdit{Files: []ilsp.FileEdit{
		{Path: "/p/other.go", Edits: []ilsp.TextEdit{{NewText: "no"}}},
		{Path: "/p/a.go", Edits: []ilsp.TextEdit{{Range: ilsp.Range{Start: ilsp.Position{Line: 2, Character: 8}, End: ilsp.Position{Line: 2, Character: 10}}, NewText: "fmt"}}},
	}}
	var ok bool
	h.Do(func() { a.OrganizeImports("/p/a.go", true, func(b bool) { ok = b }) })
	h.Eventually(t, func() bool { return ok && ed.Text() == "// fixed\npackage a\nimport \"fmt\"\n" })
	if f.has("ApplyToDisk /p/other.go 1") {
		t.Error("organize imports changed another file")
	}
}

func TestCompletionHoverSignatureOutline(t *testing.T) {
	f := &fake{comp: ilsp.CompletionList{Items: []ilsp.CompletionItem{
		{Label: "Println", Kind: 3, Detail: "func(a ...any)", InsertText: "Println"},
		{Label: "Printf", Kind: 3},
	}}}
	s, h, a := setup(t, f)
	var pickers []shell.Picker
	h.Do(func() { a.openPicker = func(p shell.Picker) { pickers = append(pickers, p) } })
	ed := open(t, s, h, "/p/a.go", "fmt.Pr")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() {
		ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Col: 6})}, 0)
		ed.Hooks.Complete(buffer.Pos{Col: 6}, true)
	})
	waitCall(t, h, f, "Completion /p/a.go 0:6")
	h.Eventually(t, func() bool { labels, ok := ed.CompletionOpen(); return ok && len(labels) == 2 })

	f.hover = "```go\nfunc Println()\n```"
	h.Do(func() { ed.Hooks.Hover(buffer.Pos{Col: 5}) })
	waitCall(t, h, f, "Hover /p/a.go 0:5")

	f.sig = ilsp.SignatureHelp{Signatures: []ilsp.Signature{{Label: "f(é int, b string)", Parameters: []ilsp.Parameter{{Start: 2, End: 7}, {Start: 9, End: 17}}}}, ActiveParameter: 0}
	h.Do(func() { ed.Hooks.Signature(buffer.Pos{Col: 6}, true) })
	h.Eventually(t, func() bool { _, act, ok := ed.SignatureShown(); return ok && act == "é int" })
	f.sig = ilsp.SignatureHelp{}
	h.Do(func() { ed.Hooks.Signature(buffer.Pos{Col: 6}, true) })
	h.Eventually(t, func() bool {
		_, _, ok := ed.SignatureShown()
		return !ok && slices.Contains(s.Toasts(), "No parameter info here")
	})

	h.Do(func() { ed.Hooks.Outline() })
	h.Eventually(t, func() bool { return slices.Contains(s.Toasts(), "The language server found no symbols in this file") })
	f.symbols = []ilsp.Symbol{
		{Name: "T", Kind: 23},
		{Name: "Method", Kind: 6, Depth: 1, Container: "T", Detail: "func()", Selection: ilsp.Range{Start: ilsp.Position{Character: 4}, End: ilsp.Position{Character: 6}}},
	}
	h.Do(func() { ed.Hooks.Outline() })
	h.Eventually(t, func() bool { return len(pickers) == 1 })
	var items []shell.PickItem
	h.Do(func() { pickers[0].Query("", func(it []shell.PickItem) { items = it }) })
	if len(items) != 2 || items[1].Label != "  Method" || items[1].Detail != "method · func()" {
		t.Errorf("outline %+v", items)
	}
	h.Do(func() { pickers[0].Query("mt", func(it []shell.PickItem) { items = it }) })
	if len(items) != 1 || items[0].Label != "Method" || items[0].Detail != "method · func() · T" {
		t.Errorf("filtered outline %+v", items)
	}
	h.Do(items[0].Run)
	h.Eventually(t, func() bool {
		c := ed.Doc().PrimaryCursor()
		return c.Anchor == buffer.Pos{Col: 4} && c.Head == buffer.Pos{Col: 6}
	})
}

func TestProblemsPicker(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	var pickers []shell.Picker
	h.Do(func() { a.openPicker = func(p shell.Picker) { pickers = append(pickers, p) } })
	ed := open(t, s, h, "/p/a.go", "a\nbcd\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	s.Bus.Publish(Diagnostics{Path: "/p/a.go", Diagnostics: []ilsp.Diagnostic{
		{Range: ilsp.Range{Start: ilsp.Position{Line: 1, Character: 1}, End: ilsp.Position{Line: 1, Character: 3}}, Severity: 2, Message: "unused", Source: "vet"},
	}})
	h.Eventually(t, func() bool { return len(ed.Diagnostics()) == 1 })
	h.Do(func() { ed.Hooks.ProblemsPanel() })
	var items []shell.PickItem
	h.Do(func() { pickers[0].Query("", func(it []shell.PickItem) { items = it }) })
	if len(items) != 1 || items[0].Label != "warning: unused" || items[0].Detail != "vet · line 2" {
		t.Fatalf("problems %+v", items)
	}
	h.Do(items[0].Run)
	h.Do(func() {
		if c := ed.Doc().PrimaryCursor(); c.Anchor != (buffer.Pos{Line: 1, Col: 1}) || c.Head != (buffer.Pos{Line: 1, Col: 3}) {
			t.Errorf("cursor %+v", c)
		}
	})
}

func TestWorkspaceSymbolsCommand(t *testing.T) {
	f := &fake{wsyms: []ilsp.WorkspaceSymbol{{Name: "Foo", Kind: 12, Container: "pkg", Path: "/p/x/y.go"}}}
	s, h, a := setup(t, f)
	var pickers []shell.Picker
	h.Do(func() { a.openPicker = func(p shell.Picker) { pickers = append(pickers, p) } })
	h.Do(func() { s.Commands.Run("nav.goToSymbol") })
	h.Eventually(t, func() bool { return len(pickers) == 1 })
	var items []shell.PickItem
	h.Do(func() { pickers[0].Query("fo", func(it []shell.PickItem) { items = it }) })
	h.Eventually(t, func() bool { return len(items) == 1 })
	if items[0].Label != "Foo" || items[0].Detail != "function · pkg · x/y.go" {
		t.Errorf("items %+v", items)
	}
	waitCall(t, h, f, "WorkspaceSymbols fo")
}

func TestCommandsCallTheHooks(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	h.Do(func() {
		a.openPicker = func(shell.Picker) {}
		for _, id := range []string{"nav.goToDeclaration", "nav.findUsages", "editor.format"} {
			if c, ok := s.Commands.Get(id); !ok || c.When() {
				t.Errorf("%s: registered %v, available without an editor", id, ok)
			}
		}
	})
	ed := open(t, s, h, "/p/a.go", "package a\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() { ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(buffer.Pos{Col: 3})}, 0) })
	for id, call := range map[string]string{
		"nav.goToDeclaration":    "Definition /p/a.go 0:3",
		"nav.findUsages":         "References /p/a.go 0:3",
		"nav.goToImplementation": "Implementation /p/a.go 0:3",
		"nav.goToTypeDefinition": "TypeDefinition /p/a.go 0:3",
		"nav.fileStructure":      "DocumentSymbols /p/a.go",
		"editor.rename":          "PrepareRename /p/a.go 0:3",
		"editor.quickFix":        "CodeActions /p/a.go {{0 3} {0 3}} [quickfix refactor source.organizeImports source.fixAll]",
		"editor.format":          "Format /p/a.go 4 false",
		"editor.organizeImports": "OrganizeImports /p/a.go",
		"editor.parameterInfo":   "SignatureHelp /p/a.go 0:3",
	} {
		h.Do(func() { s.Commands.Run(id) })
		waitCall(t, h, f, call)
	}
}

func TestStatusItems(t *testing.T) {
	f := &fake{explain: ilsp.Status{State: "unavailable", Extension: "flint.cpp", ExtensionName: "C and C++"}}
	f.set.Editor.VimMode = true
	f.set.Completions = settings.Completions{Enabled: true, Model: "qwen", DebounceMs: 50, ContextLines: 2}
	s, h, a := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "package a\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() {
		if txt, _, _ := a.serverItem(); txt != "" {
			t.Errorf("server item before any status: %q", txt)
		}
	})
	s.Bus.Publish(StatusChanged{Status: ilsp.Status{Language: "go", State: "starting"}})
	h.Eventually(t, func() bool {
		txt, tip, _ := a.serverItem()
		return txt == "◌ go" && tip == "go language server: starting"
	})
	h.Do(func() {
		if ed.VimModeLabel() != "NORMAL" {
			t.Errorf("vim mode %q", ed.VimModeLabel())
		}
	})
	// A file no language serves: the extension that would add one.
	open(t, s, h, "/p/x.cpp", "int x;\n")
	h.Do(func() { a.serverItem() })
	waitCall(t, h, f, "Explain /p/x.cpp")
	h.Eventually(t, func() bool {
		txt, tip, _ := a.serverItem()
		return txt == "ⓘ Get C and C++" && tip == "Install the C and C++ extension (flint.cpp) for completion and go to definition"
	})
}

func TestVimCommands(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	var ran []string
	h.Do(func() {
		for _, id := range []string{"editor.save", "editor.closeTab"} {
			s.Commands.Register(shell.Command{ID: id, Title: id, Run: func() { ran = append(ran, id) }})
		}
		a.vimCommand("wq")
		a.vimCommand("write")
	})
	if !slices.Equal(ran, []string{"editor.save", "editor.closeTab", "editor.save"}) {
		t.Errorf("ran %q", ran)
	}
}

func TestInlineSuggestion(t *testing.T) {
	f := &fake{suggest: "ln(x)", explain: ilsp.Status{}}
	f.set.Completions = settings.Completions{Enabled: true, DebounceMs: 50, ContextLines: 1}
	s, h, a := setup(t, f)
	ed := open(t, s, h, "/p/a.md", "one\ntwo\nfmt.Print\nfour\nfive\n")
	p := buffer.Pos{Line: 2, Col: 9}
	h.Do(func() {
		ed.Doc().SetCursors([]buffer.Cursor{buffer.Caret(p)}, 0)
		ed.Hooks.InlineSuggest(p)
	})
	waitCall(t, h, f, "Complete editor-1 /p/a.md")
	h.Eventually(t, func() bool { _, txt, ok := ed.Suggestion(); return ok && txt == "ln(x)" })
	f.mu.Lock()
	req := f.reqs[0]
	f.mu.Unlock()
	if req.Prefix != "two\nfmt.Print" || req.Suffix != "\nfour" {
		t.Errorf("request %+v", req)
	}
	// An error shows in the status bar item.
	f.suggErr = errors.New("connection refused\ndetails")
	h.Do(func() { ed.DismissSuggestion(); ed.Hooks.InlineSuggest(p) })
	h.Eventually(t, func() bool { return a.compError == "connection refused" })
	// An edit before the pause ends cancels the request.
	n := len(f.Calls())
	h.Do(func() {
		ed.Hooks.InlineSuggest(p)
		ed.ApplyEdits([]buffer.Edit{{From: buffer.Pos{}, To: buffer.Pos{}, Text: "x"}})
	})
	s.Bus.Publish(files.Edited{Path: "/p/a.md", Editor: ed})
	h.Do(func() {})
	h.Do(func() {
		if a.docs["/p/a.md"].sugTimer != nil {
			t.Error("timer kept after an edit")
		}
	})
	for _, c := range f.Calls()[n:] {
		if strings.HasPrefix(c, "Complete") {
			t.Errorf("asked after an edit: %s", c)
		}
	}
}

func TestEditorContext(t *testing.T) {
	f := &fake{}
	f.set.MCPServer.Enabled = true
	f.set.MCPServer.Tools.Editor = true
	s, h, a := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "héllo world\n")
	h.Do(func() {
		ed.Doc().SetCursors([]buffer.Cursor{{Anchor: buffer.Pos{Col: 1}, Head: buffer.Pos{Col: 6}}}, 0)
		a.watchContext()
	})
	waitCall(t, h, f, "UpdateEditorContext")
	f.mu.Lock()
	got := f.snapshot[0]
	f.mu.Unlock()
	if len(got.Files) != 1 || got.Files[0].Path != "/p/a.go" || got.Active != "/p/a.go" || got.Selection == nil ||
		*got.Selection != (mcptools.Selection{StartLine: 1, StartColumn: 2, EndLine: 1, EndColumn: 6, Text: "éllo"}) {
		t.Errorf("snapshot %+v %+v", got, got.Selection)
	}
	// Nothing changed: not sent again.
	h.Do(func() { a.watchContext(); a.sendContext() })
	h.Do(func() {})
	f.mu.Lock()
	n := len(f.snapshot)
	f.mu.Unlock()
	if n != 1 {
		t.Errorf("sent %d snapshots", n)
	}
}

func TestTidyBeforeSave(t *testing.T) {
	f := &fake{}
	s, h, a := setup(t, f)
	ed := open(t, s, h, "/p/a.go", "package a\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() {
		a.set.Editor.FormatOnSave, a.set.Editor.OrganizeImportsOnSave = true, true
		a.setOK = true
	})
	released := make(chan struct{})
	h.Do(func() {
		a.tidyBeforeSave(files.Saving{Path: "/p/a.go", Editor: ed, Hold: func() func() {
			return func() { close(released) }
		}})
	})
	<-released
	calls := f.Calls()
	oi, fm := slices.Index(calls, "OrganizeImports /p/a.go"), slices.IndexFunc(calls, func(c string) bool { return strings.HasPrefix(c, "Format /p/a.go") })
	if oi < 0 || fm < oi {
		t.Errorf("calls %q: organize imports, then format", calls)
	}
}

// Extensions' quick fixes at the place share the menu, after the server's.
func TestCodeActionsWithExtensionFixes(t *testing.T) {
	f := &fake{actions: []ilsp.CodeAction{{ID: 3, Title: "Fix it", Kind: "quickfix"}}}
	s, h, a := setup(t, f)
	var menus [][]shell.MenuItem
	var asked []QuickFixesAt
	ran := false
	h.Do(func() {
		a.openMenu = func(m []shell.MenuItem) { menus = append(menus, m) }
		shell.SubscribeDirect(s.Bus, func(q QuickFixesAt) {
			asked = append(asked, q)
			q.Add(shell.MenuItem{Label: "Ext fix", Run: func() { ran = true }})
		})
	})
	ed := open(t, s, h, "/p/a.go", "package a\nimport \"os\"\n")
	waitCall(t, h, f, "SignatureTriggers /p/a.go")
	h.Do(func() { ed.Hooks.CodeActions(buffer.Pos{Line: 1, Col: 2}, buffer.Pos{Line: 1, Col: 6}, f32.Point{}) })
	h.Eventually(t, func() bool { return len(menus) == 1 })
	if len(asked) != 1 || asked[0].Path != "/p/a.go" || asked[0].At != (buffer.Pos{Line: 1, Col: 2}) {
		t.Fatalf("asked %+v", asked)
	}
	if len(menus[0]) != 2 || menus[0][0].Label != "Fix it" || menus[0][1].Label != "Ext fix" {
		t.Fatalf("menu %+v", menus[0])
	}
	h.Do(menus[0][1].Run)
	if !ran {
		t.Fatal("the extension's fix did not run")
	}
	// Only the extension has a fix: the menu still opens.
	f.actions = nil
	h.Do(func() { ed.Hooks.CodeActions(buffer.Pos{}, buffer.Pos{}, f32.Point{}) })
	h.Eventually(t, func() bool { return len(menus) == 2 })
	if len(menus[1]) != 1 || menus[1][0].Label != "Ext fix" {
		t.Fatalf("menu %+v", menus[1])
	}
}
