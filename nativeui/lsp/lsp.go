// Package lsp is the language-server and editor-features area of Flint's
// native window (docs/design/native-ui.md): it connects the files area's
// file editors to the language servers (LSPAPI) and to the editor AI
// (CompletionsAPI), and sends what the editor shows to the agents' MCP tools
// (EditorContextAPI). It ports the web UI's lib/lsp.ts, lib/lspLocal.ts,
// lib/lspText.ts, store/lsp.ts, store/lspEdits.ts, components/lsp/*,
// lib/inlineCompletion.ts and store/editorAi.ts (inline suggestions),
// store/editorContext.ts, store/vimStatus.ts and the language-server,
// completions and Vim items of components/layout/StatusBar.tsx. What is not
// here, or differs, is listed in the design doc's open points.
//
// The area works on the files area's editors only through its events
// (files.EditorOpened, Edited, Saved, EditorClosed) and sets only the
// editor.Hooks fields it owns: the language server's, InlineSuggest and the
// Vim ones (VimMode, VimCommand).
package lsp

import (
	"context"
	"image"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"flint/internal/completions"
	ilsp "flint/internal/lsp"
	"flint/internal/mcptools"
	"flint/internal/settings"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/files"
	"flint/nativeui/markdown"
	nsettings "flint/nativeui/settings"
	"flint/nativeui/shell"
)

// Backend is what the area calls: LSPAPI's methods (same names and
// signatures), EditorContextAPI.Update, CompletionsAPI.Complete and
// SettingsAPI.Get. Every call is made off the UI goroutine.
type Backend interface {
	FileTypes() []ilsp.FileType
	Explain(path string) ilsp.Status
	Open(root, path, text string) ilsp.Status
	Change(path, text string)
	Saved(path string)
	Close(path string)
	Completion(path string, line, character int) (ilsp.CompletionList, error)
	Hover(path string, line, character int) (string, error)
	Definition(path string, line, character int) ([]ilsp.Location, error)
	References(path string, line, character int) ([]ilsp.Location, error)
	Implementation(path string, line, character int) ([]ilsp.Location, error)
	TypeDefinition(path string, line, character int) ([]ilsp.Location, error)
	PrepareRename(path string, line, character int) (ilsp.RenameTarget, error)
	Rename(path string, line, character int, newName string) (ilsp.WorkspaceEdit, error)
	Format(path string, tabSize int, insertSpaces bool) ([]ilsp.TextEdit, error)
	CodeActions(path string, rng ilsp.Range, only []string) ([]ilsp.CodeAction, error)
	ApplyCodeAction(path string, id int) (ilsp.WorkspaceEdit, error)
	OrganizeImports(path string) (ilsp.WorkspaceEdit, error)
	DocumentSymbols(path string) ([]ilsp.Symbol, error)
	WorkspaceSymbols(query string) ([]ilsp.WorkspaceSymbol, error)
	SignatureHelp(path string, line, character int) (ilsp.SignatureHelp, error)
	SignatureTriggers(path string) []string
	ApplyToDisk(path string, edits []ilsp.TextEdit) error

	// UpdateEditorContext is EditorContextAPI.Update.
	UpdateEditorContext(snapshot mcptools.EditorSnapshot) error
	// Complete is CompletionsAPI.Complete: cancelling ctx cancels the request.
	Complete(ctx context.Context, editor string, req completions.Request) (string, error)
	// Settings is SettingsAPI.Get.
	Settings() settings.Settings
}

// The events this area takes from the bus (the host decodes them).
type (
	// Diagnostics: a server published the problems of a file
	// (lsp:diagnostics; main's LSPDiagnostics).
	Diagnostics struct {
		Path        string
		Diagnostics []ilsp.Diagnostic
	}
	// StatusChanged: a language server's state changed (lsp:status).
	StatusChanged struct{ Status ilsp.Status }
	// ApplyEdit: a server's own change across files, from a command it ran
	// (lsp:applyEdit).
	ApplyEdit struct{ Edit ilsp.WorkspaceEdit }
)

// Timings of the web UI.
const (
	changeDebounce    = 200 * time.Millisecond // lib/lsp.ts CHANGE_DEBOUNCE_MS
	signatureDelay    = 80 * time.Millisecond  // lib/lsp.ts signature()
	workspaceQueryLag = 150 * time.Millisecond // SymbolsModal.tsx QUERY_DELAY_MS
	contextDelay      = 300 * time.Millisecond // store/editorContext.ts DELAY_MS
)

// menuKinds is lib/lsp.ts MENU_KINDS.
var menuKinds = []string{"quickfix", "refactor", "source.organizeImports", "source.fixAll"}

// Area is the language-server and editor-features area.
type Area struct {
	s *shell.Shell
	b Backend
	q *serial

	docs      map[string]*doc // the open file editors, by path
	fileTypes []ilsp.FileType
	typesSet  bool
	set       settings.Settings
	setOK     bool
	diags     map[string][]ilsp.Diagnostic // store/lsp.ts diagnostics
	statuses  map[string]ilsp.Status       // by language
	explained map[string]*explained        // lsp.Explain by path
	goTo      map[string]ilsp.Range        // selections to make once a file's editor opens
	compError string                       // store/editorAi.ts useCompletionStatus
	ctx       contextSync
	seq       int

	// Overlays, replaced in tests.
	openMenu   func([]shell.MenuItem)
	menuAt     *image.Point // where openMenu opens it (nil: at the pointer)
	openPicker func(shell.Picker)
}

// doc is one file editor.
type doc struct {
	path string
	ed   *editor.Editor
	id   string // the editor's id for CompletionsAPI ("editor-N")
	root string // the folder its language server runs for; "" when none
	on   bool   // attached to a language server (Open sent)

	pending  bool        // edits not sent yet
	change   *time.Timer // the debounced Change
	sigTimer *time.Timer

	tabSize      int
	insertSpaces bool

	// Inline suggestion (lib/inlineCompletion.ts Controller).
	sugTimer   *time.Timer
	sugVersion uint64 // the buffer version the pending request is for
	sugSeq     int
	sugCancel  context.CancelFunc
}

type explained struct {
	done bool
	st   ilsp.Status
}

// Install registers the area: its commands, status bar items and bus
// subscriptions. Call Start once the window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, q: newSerial(), docs: map[string]*doc{}, diags: map[string][]ilsp.Diagnostic{},
		statuses: map[string]ilsp.Status{}, explained: map[string]*explained{}, goTo: map[string]ilsp.Range{},
		openPicker: s.OpenPicker}
	a.openMenu = func(items []shell.MenuItem) {
		if a.menuAt != nil {
			s.OpenMenuAt(items, *a.menuAt)
			return
		}
		s.OpenMenu(items)
	}
	shell.Subscribe(s.Bus, func(e files.EditorOpened) { a.opened(e.Path, e.Editor) })
	shell.Subscribe(s.Bus, func(e files.Edited) { a.edited(e.Path) })
	shell.Subscribe(s.Bus, func(e files.Saved) { a.saved(e.Path) })
	shell.Subscribe(s.Bus, func(e files.EditorClosed) { a.closed(e.Path) })
	shell.Subscribe(s.Bus, a.tidyBeforeSave)
	shell.Subscribe(s.Bus, func(e nsettings.Changed) {
		a.set, a.setOK = e.Settings, true
		for _, d := range a.docs {
			d.ed.SetVimMode(a.set.Editor.VimMode)
		}
	})
	shell.Subscribe(s.Bus, func(shell.WorkspaceChanged) { a.reattachAll() })
	shell.Subscribe(s.Bus, func(e Diagnostics) { a.setDiagnostics(e.Path, e.Diagnostics) })
	shell.Subscribe(s.Bus, func(e StatusChanged) { a.statuses[e.Status.Language] = e.Status })
	shell.Subscribe(s.Bus, func(e ApplyEdit) { a.ApplyWorkspaceEdit(e.Edit, "Language server edit", nil) })
	a.commands()
	a.statusItems()
	return a
}

// Start loads the file types and the settings (store/lsp.ts loadFileTypes,
// the settings store's first load).
func (a *Area) Start() {
	type first struct {
		types []ilsp.FileType
		set   settings.Settings
	}
	shell.Go(a.s, func() (first, error) { return first{a.b.FileTypes(), a.b.Settings()}, nil }, func(f first, _ error) {
		a.fileTypes, a.typesSet = f.types, true
		a.set, a.setOK = f.set, true
		for _, d := range a.docs {
			d.ed.SetVimMode(a.set.Editor.VimMode)
		}
		a.reattachAll()
	})
}

// fileTypeFor is lib/fileTypes.ts fileTypeFor: Flint's own languages
// first, then the rest in list order; within each an exact file name
// before an extension (regardless of case).
func (a *Area) fileTypeFor(path string) (ilsp.FileType, bool) {
	base := filepath.Base(path)
	ext := ""
	if i := strings.LastIndexByte(base, '.'); i > 0 {
		ext = strings.ToLower(base[i:])
	}
	find := func(builtin bool) (ilsp.FileType, bool) {
		for _, t := range a.fileTypes {
			if t.Builtin == builtin && slices.Contains(t.Filenames, base) {
				return t, true
			}
		}
		if ext != "" {
			for _, t := range a.fileTypes {
				if t.Builtin == builtin && slices.Contains(t.Extensions, ext) {
					return t, true
				}
			}
		}
		return ilsp.FileType{}, false
	}
	if t, ok := find(true); ok {
		return t, true
	}
	return find(false)
}

// supported is lib/lsp.ts lspSupported.
func (a *Area) supported(path string) bool {
	t, ok := a.fileTypeFor(path)
	return ok && t.Server
}

// rootFor is FileView.tsx's root: the folder that holds the file, else the
// primary one.
func (a *Area) rootFor(path string) string {
	ws := a.s.Workspace()
	if r := shell.RootOf(ws.Roots, path); r != "" {
		return r
	}
	return ws.Root()
}

// opened takes a new file editor: Vim, the AI hooks and, when the file has
// a language server, document sync and the language-server hooks.
func (a *Area) opened(path string, ed *editor.Editor) {
	if old := a.docs[path]; old != nil {
		a.detach(old)
	}
	a.seq++
	d := &doc{path: path, ed: ed, id: "editor-" + strconv.Itoa(a.seq)}
	d.tabSize, d.insertSpaces = formatOptions(ed.Text(), path)
	a.docs[path] = d
	ed.SetVimFileCommands(true)
	if a.setOK {
		ed.SetVimMode(a.set.Editor.VimMode)
	}
	ed.Hooks.VimMode = func(string) { a.s.Invalidate() }
	ed.Hooks.VimCommand = a.vimCommand
	ed.Hooks.InlineSuggest = func(p buffer.Pos) { a.inlineSuggest(d, p) }
	a.hoverRenderer(d)
	a.attach(d)
	if r, ok := a.goTo[path]; ok {
		delete(a.goTo, path)
		a.selectRange(d, r)
	}
}

// vimCommand runs Flint's ex commands (lib/vim.ts): :w saves, :q closes the
// tab, :wq and :x do both.
func (a *Area) vimCommand(name string) {
	switch name {
	case "write":
		a.s.Commands.Run("editor.save")
	case "quit":
		a.s.Commands.Run("editor.closeTab")
	case "wq", "xit":
		a.s.Commands.Run("editor.save")
		a.s.Commands.Run("editor.closeTab")
	}
}

// hoverRenderer draws hover text as Markdown (nativeui/markdown).
func (a *Area) hoverRenderer(d *doc) {
	v := markdown.New(markdown.Options{Compact: true, Embedded: true, Invalidate: a.s.Invalidate})
	src := ""
	d.ed.HoverRenderer = func(gtx shell.C, md string) shell.D {
		if md != src {
			src = md
			v.SetSource(md)
		}
		return v.Layout(gtx, a.s.Theme, a.s.UIShaper)
	}
}

// attach connects d to its language server when it has one (lib/lsp.ts
// lspExtension's sync plugin): Open with the text, the server's signature
// triggers, the hooks and the current diagnostics.
func (a *Area) attach(d *doc) {
	root := a.rootFor(d.path)
	if root == "" || !a.supported(d.path) {
		return
	}
	d.root, d.on = root, true
	path, text := d.path, d.ed.Text()
	a.q.do(func() { a.b.Open(root, path, text) })
	a.setHooks(d)
	a.applyDiagnostics(d)
	shell.Go(a.s, func() ([]string, error) { a.q.wait(); return a.b.SignatureTriggers(path), nil }, func(chars []string, _ error) {
		if a.docs[path] == d && d.on && len(chars) > 0 {
			d.ed.SetSignatureTriggers(chars)
		}
	})
}

// detach ends d's language-server session (the sync plugin's destroy).
func (a *Area) detach(d *doc) {
	a.stopSuggestion(d)
	stopTimer(d.sigTimer)
	if !d.on {
		return
	}
	stopTimer(d.change)
	d.on, d.pending = false, false
	path := d.path
	a.q.do(func() { a.b.Close(path) })
	a.clearHooks(d)
	d.ed.SetDiagnostics(nil)
}

// reattachAll follows the file types and the folders: an editor whose
// language server or folder changed is attached again (FileView.tsx makes
// the extension anew when root or fileTypesVersion change).
func (a *Area) reattachAll() {
	for _, d := range a.docs {
		root := ""
		if a.supported(d.path) {
			root = a.rootFor(d.path)
		}
		if d.on && root == d.root {
			continue
		}
		if !d.on && root == "" {
			continue
		}
		a.detach(d)
		a.attach(d)
	}
}

func (a *Area) edited(path string) {
	d := a.docs[path]
	if d == nil {
		return
	}
	if d.sugVersion != d.ed.Doc().Buffer().Version() {
		a.stopSuggestion(d) // any edit but the typing that asked drops the request
	}
	if !d.on {
		return
	}
	d.pending = true
	stopTimer(d.change)
	d.change = time.AfterFunc(changeDebounce, func() { a.s.Post(func() { a.flush(d) }) })
}

// flush sends pending edits now; called before every request so that its
// answer matches the buffer (lib/lsp.ts flush).
func (a *Area) flush(d *doc) {
	stopTimer(d.change)
	if !d.pending || !d.on || a.docs[d.path] != d {
		return
	}
	d.pending = false
	path, text := d.path, d.ed.Text()
	a.q.do(func() { a.b.Change(path, text) })
}

func (a *Area) saved(path string) {
	if !a.supported(path) {
		return
	}
	if d := a.docs[path]; d != nil {
		a.flush(d)
	}
	a.q.do(func() { a.b.Saved(path) })
}

func (a *Area) closed(path string) {
	d := a.docs[path]
	if d == nil {
		return
	}
	a.detach(d)
	delete(a.docs, path)
}

// setDiagnostics is store/lsp.ts's lsp:diagnostics handler.
func (a *Area) setDiagnostics(path string, ds []ilsp.Diagnostic) {
	if len(ds) > 0 {
		a.diags[path] = ds
	} else {
		delete(a.diags, path)
	}
	if d := a.docs[path]; d != nil && d.on {
		a.applyDiagnostics(d)
	}
}

// applyDiagnostics is lib/lsp.ts applyDiagnostics: the file's diagnostics
// as the editor's, with "Quick fix…" and the agent's actions on errors and
// warnings (lib/lspAgent.ts agentActions).
func (a *Area) applyDiagnostics(d *doc) {
	list := a.diags[d.path]
	out := make([]editor.Diagnostic, 0, len(list))
	for _, x := range list {
		from := d.ed.PosFromUTF16(x.Range.Start.Line, x.Range.Start.Character)
		to := d.ed.PosFromUTF16(x.Range.End.Line, x.Range.End.Character)
		sev := editor.Severity(x.Severity)
		if x.Severity != 1 && x.Severity != 2 {
			sev = editor.SeverityInfo
		}
		ed := editor.Diagnostic{From: from, To: to, Severity: sev, Message: x.Message, Source: x.Source}
		if sev != editor.SeverityInfo {
			at := from
			plain := ed
			ed.Actions = append([]editor.DiagnosticAction{{Name: "Quick fix…", Run: func() { a.codeActions(d, at, at, []string{"quickfix"}) }}},
				a.agentActions(d, &plain, len(list))...)
		}
		out = append(out, ed)
	}
	d.ed.SetDiagnostics(out)
}

func stopTimer(t *time.Timer) {
	if t != nil {
		t.Stop()
	}
}

// serial runs the document notifications (Open, Change, Saved, Close) one
// after another, in the order they were queued, on a goroutine of their
// own; requests wait for the ones queued before them, as lib/lsp.ts awaits
// flush() before each request.
type serial struct {
	mu   sync.Mutex
	cond *sync.Cond
	jobs []func()
}

func newSerial() *serial {
	q := &serial{}
	q.cond = sync.NewCond(&q.mu)
	go q.loop()
	return q
}

func (q *serial) loop() {
	for {
		q.mu.Lock()
		for len(q.jobs) == 0 {
			q.cond.Wait()
		}
		f := q.jobs[0]
		q.jobs = q.jobs[1:]
		q.mu.Unlock()
		f()
	}
}

// do queues f; it never blocks.
func (q *serial) do(f func()) {
	q.mu.Lock()
	q.jobs = append(q.jobs, f)
	q.cond.Signal()
	q.mu.Unlock()
}

// wait returns once everything queued before it ran. Call it off the UI
// goroutine.
func (q *serial) wait() {
	done := make(chan struct{})
	q.do(func() { close(done) })
	<-done
}

// tidyBeforeSave organizes imports, then formats, before a file is written,
// as the settings say (FileView.tsx tidyBeforeSave); files waits at most
// files.SaveHoldTimeout for it.
func (a *Area) tidyBeforeSave(e files.Saving) {
	if !a.setOK || (!a.set.Editor.FormatOnSave && !a.set.Editor.OrganizeImportsOnSave) {
		return
	}
	d := a.docs[e.Path]
	if d == nil || !d.on {
		return
	}
	release := e.Hold()
	format := func(bool) {
		if a.set.Editor.FormatOnSave {
			a.Format(e.Path, true, func(bool) { release() })
			return
		}
		release()
	}
	if a.set.Editor.OrganizeImportsOnSave {
		a.OrganizeImports(e.Path, true, format)
		return
	}
	format(true)
}
