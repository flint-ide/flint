//go:build gio && !headless

package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"io"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	giofont "gioui.org/font"
	"gioui.org/font/gofont"
	"gioui.org/io/clipboard"
	"gioui.org/io/event"
	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/op"
	"gioui.org/op/clip"
	"gioui.org/op/paint"
	"gioui.org/text"
	"gioui.org/unit"
	"gioui.org/widget/material"

	"flint/internal/features/extensions"
	"flint/internal/terminal"
	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/extviews"
	gioterm "flint/nativeui/terminal"
	"flint/nativeui/terminal/vt"
	"flint/nativeui/theme"
	"flint/nativeui/widgets/split"
	"flint/nativeui/widgets/tabs"
	"flint/nativeui/widgets/tree"
)

// gioWindow is the content of the Gio window: the project's file tree and
// the extensions' panels on the left, editors in tabs, a terminal below,
// and a status bar. Everything it shows comes from the backend's bound APIs
// (the methods the web frontend calls through frontend/bindings) and from
// the events Emit routes to it (gioSink). Its fields are used on the
// window's goroutine only, except where a field says otherwise; calls into
// the backend run on goroutines of their own, and their results come back
// through gioHost.post.
type gioWindow struct {
	h      *gioHost
	ws     *WorkspaceAPI
	terms  *TerminalAPI
	appAPI *AppAPI
	ext    *extensions.API // nil when the extensions module is off

	th       *theme.Theme
	look     *extviews.Look
	uiShaper *text.Shaper
	edShaper *text.Shaper
	face     giofont.FontFace
	glyphs   *editor.GlyphCache

	// The file tree of the project's folders (App.projectRoots).
	roots  []string
	tree   tree.Tree
	listed map[string][]workspace.Entry // the listing each loaded folder showed

	// Editors in tabs, by path.
	tabs    tabs.State
	strip   tabs.Strip
	editors map[string]*editorTab

	// The terminal. termMu guards termID and screen, which Emit's
	// goroutines read (termOutput).
	termMu    sync.Mutex
	termID    string
	screen    *vt.Screen
	termW     *gioterm.Terminal
	termLabel string
	redraw    func() // a throttled Invalidate for terminal output

	// Extension panels (declarative views, contract 2: no webviews).
	panels []*extviews.Panel
	specs  []extviews.Spec
	stacks []*split.Split
	// panelSeq numbers the lists asked for (loadPanels' goroutines);
	// panelsShown is the one shown.
	panelSeq    atomic.Uint64
	panelsShown uint64

	side, sidebar, bottom split.Split
	palette               palette
	status                string

	focused bool
}

// editorTab is an open file.
type editorTab struct {
	ed    *editor.Editor
	saved string // the text on disk, as last read or written
	dirty bool
}

// gioServices are the bound APIs the window calls, taken from App.services.
func newGioWindow(h *gioHost, services []any, dark bool) *gioWindow {
	w := &gioWindow{h: h, editors: map[string]*editorTab{}, listed: map[string][]workspace.Entry{}}
	for _, s := range services {
		switch s := s.(type) {
		case *WorkspaceAPI:
			w.ws = s
		case *TerminalAPI:
			w.terms = s
		case *AppAPI:
			w.appAPI = s
		case *extensions.API:
			w.ext = s
		}
	}
	w.th = theme.Default(dark)
	// Font lookup by the theme's family names isn't done yet (nativeui
	// README): the UI uses the embedded Go font, editors and the terminal Go Mono.
	w.th.UIFont = []string{"Go"}
	w.uiShaper = text.NewShaper(text.NoSystemFonts(), text.WithCollection(gofont.Collection()))
	w.face = editor.GoMono()
	w.edShaper = text.NewShaper(text.WithCollection(append(gofont.Collection(), w.face)))
	w.glyphs = editor.NewGlyphCache(w.face, 0)
	w.look = extviews.NewLook(w.th, w.uiShaper)
	w.tree.OnActivate = func(n tree.Node) {
		if f, ok := n.(fileNode); ok && !f.e.IsDir {
			w.open(f.e.Path, 0)
		}
	}
	w.strip.State = &w.tabs
	w.strip.OnClose = w.closeTab
	w.side = split.Split{Axis: layout.Horizontal, Ratio: 0.22, MinFirst: 160, MinSecond: 320}
	w.sidebar = split.Split{Axis: layout.Vertical, Ratio: 0.55, MinFirst: 80, MinSecond: 80}
	w.bottom = split.Split{Axis: layout.Vertical, Ratio: 0.68, MinFirst: 120, MinSecond: 80}
	w.redraw = vt.Throttle(8*time.Millisecond, h.window.Invalidate)
	return w
}

// start opens the initial folder and files, the terminal and the extension
// panels, as the frontend does when its page loads (workspace.init,
// openInitialFiles, the extensions store).
func (w *gioWindow) start() {
	go func() {
		if folder := w.ws.InitialFolder(); folder != "" {
			w.openFolder(folder)
		} else {
			w.h.post(func() { w.startTerminal("") })
		}
		for _, f := range w.ws.InitialFiles() {
			if !f.Dir {
				w.h.post(func() { w.open(f.Path, 0) })
			}
		}
	}()
	if w.ext != nil {
		// The list first, then the folder this Flint was started to install
		// (`flint --install-extension <dir>`), as the frontend's extensions
		// store does.
		go func() {
			w.loadPanels()
			w.installRequest(w.ext.PendingInstall())
		}()
	}
}

// installRequest installs a folder asked for on the command line through
// extensions.API.Install, which asks for the user's confirmation (Ask).
func (w *gioWindow) installRequest(req extensions.InstallRequest) {
	switch {
	case w.ext == nil:
	case req.Error != "":
		w.notice("Not installed: " + req.Error)
	case req.Dir != "":
		go func() {
			info, err := w.ext.Install(req.Dir)
			switch {
			case err != nil:
				w.notice("Not installed: " + err.Error())
			case info != nil:
				w.notice("Installed " + info.Name + " " + info.Version)
			}
		}()
	}
}

// --- gioSink: called from the backend's goroutines (gio_events.go) ---

func (w *gioWindow) termOutput(id string, data []byte) {
	w.termMu.Lock()
	s := w.screen
	ok := id == w.termID && s != nil
	w.termMu.Unlock()
	if ok {
		_, _ = s.Write(data)
		w.redraw()
	}
}

func (w *gioWindow) termExited(id string, code int) {
	w.termMu.Lock()
	s := w.screen
	ok := id == w.termID && s != nil
	if ok {
		w.termID = ""
	}
	w.termMu.Unlock()
	if ok {
		_, _ = s.Write([]byte(fmt.Sprintf("\r\n[the shell exited with code %d: New Terminal (Ctrl+Shift+P) starts another]\r\n", code)))
		w.redraw()
	}
}

func (w *gioWindow) termTitle(id string, info terminal.Info) {
	w.h.post(func() {
		if w.currentTerm() == id {
			w.termLabel = strings.TrimSpace(info.Command)
			if w.termLabel == "" {
				w.termLabel = info.Cwd
			}
		}
	})
}

func (w *gioWindow) filesChanged(paths []string) {
	w.h.post(func() { w.refreshListings(changedDirs(paths, w.listed)) })
}

func (w *gioWindow) rootRescan(root string) {
	w.h.post(func() { w.refreshListings([]string{root}) })
}

func (w *gioWindow) notice(text string) {
	w.h.post(func() { w.status = text })
}

func (w *gioWindow) extensionsChanged() {
	if w.ext != nil {
		go w.loadPanels()
	}
}

func (w *gioWindow) extensionRefresh(ext, view, key string) {
	if key != "" {
		return // a tab view's tab: tab views aren't in the native window
	}
	w.h.post(func() {
		for i, s := range w.specs {
			if s.Ext == ext && s.View == view {
				w.panels[i].Refresh()
			}
		}
	})
}

func (w *gioWindow) openFile(path string, line int) {
	w.h.post(func() { w.open(path, line) })
}

// openFolder opens folder as the project (WorkspaceAPI.OpenFolder), like
// workspace.openFolder in the frontend; open editors stay.
func (w *gioWindow) openFolder(folder string) {
	root, err := w.ws.OpenFolder(folder)
	if err != nil {
		w.notice(err.Error())
		return
	}
	w.h.post(func() {
		w.setRoots([]string{root})
		if w.currentTerm() == "" {
			w.startTerminal(root)
		}
	})
}

// openRecent lists the recent folders and Browse… (File ▸ Open Folder…).
func (w *gioWindow) openRecent() {
	go func() {
		cmds := []command{{label: "Browse…", run: func() {
			path, err := w.ws.PickFolder()
			switch {
			case err != nil:
				w.notice(err.Error())
			case path != "":
				w.openFolder(path)
			}
		}}}
		for _, p := range w.ws.RecentFolders() {
			cmds = append(cmds, command{label: p, run: func() { w.openFolder(p) }})
		}
		w.h.post(func() { w.palette.show("Open Folder", cmds) })
	}()
}

// addFolder picks a folder and attaches it (WorkspaceAPI.PickFolder, AddRoot).
func (w *gioWindow) addFolder() {
	go func() {
		path, err := w.ws.PickFolder()
		if err != nil || path == "" {
			if err != nil {
				w.notice(err.Error())
			}
			return
		}
		root, err := w.ws.AddRoot(path)
		if err != nil {
			w.notice(err.Error())
			return
		}
		w.h.post(func() { w.setRoots(append(slices.Clone(w.roots), root)) })
	}()
}

// beforeClose answers the quit handshake (app:before-close): with unsaved
// files it asks first, then AppAPI.Quit or CancelQuit, as the frontend's
// store/quit.ts does.
func (w *gioWindow) beforeClose() {
	w.h.post(func() {
		type unsaved struct{ path, text string }
		var dirty []unsaved
		for i := range w.tabs.Len() {
			path := w.tabs.Tab(i).ID
			if t := w.editors[path]; t != nil && t.dirty {
				dirty = append(dirty, unsaved{path, t.ed.Text()})
			}
		}
		go func() {
			if len(dirty) == 0 {
				w.appAPI.Quit()
				return
			}
			msg := fmt.Sprintf("%d file(s) have unsaved changes: %s", len(dirty), filepath.Base(dirty[0].path))
			switch w.h.dialogs.ask(w.h.app.quitContext(), "Quit Flint?", msg, []string{"Save All and Quit", "Quit Without Saving"}, "") {
			case 0:
				for _, d := range dirty {
					if err := w.ws.WriteFile(d.path, d.text); err != nil {
						w.notice("Not saved: " + err.Error())
						w.appAPI.CancelQuit()
						return
					}
				}
				w.appAPI.Quit()
			case 1:
				w.appAPI.Quit()
			default:
				w.appAPI.CancelQuit()
			}
		}()
	})
}

// --- the window's own work (its goroutine) ---

// commands are the command list's entries: the window's own, then the menu's.
func (w *gioWindow) commands() []command {
	cmds := []command{
		{label: "Save", run: func() { w.h.post(w.save) }},
		{label: "New Terminal", run: func() {
			w.h.post(func() {
				root := ""
				if len(w.roots) > 0 {
					root = w.roots[0]
				}
				w.startTerminal(root)
			})
		}},
	}
	return append(cmds, menuCommands(w.h.menuItems(), w.h.ShowAbout, w.h.app.quitApp)...)
}

func (w *gioWindow) currentTerm() string {
	w.termMu.Lock()
	defer w.termMu.Unlock()
	return w.termID
}

// startTerminal starts a shell in cwd through TerminalAPI.Start; its output
// arrives as term:data (termOutput). An earlier one is closed.
func (w *gioWindow) startTerminal(cwd string) {
	w.termMu.Lock()
	old, oldScreen := w.termID, w.screen
	id := "gio-" + randomHex(8)
	cols, rows := 80, 24
	if w.screen != nil {
		cols, rows = w.screen.Size()
	}
	screen := vt.New(cols, rows, termInput{w.terms, id}, vt.Options{})
	w.termID, w.screen = id, screen
	w.termMu.Unlock()
	if oldScreen != nil {
		_ = oldScreen.Close()
	}
	w.termLabel = cwd
	// The terminal's calls into TerminalAPI go out one at a time, Start
	// first, so a resize never reaches the shell before it exists or out of
	// order.
	var calls sync.Mutex
	var size struct {
		sync.Mutex
		cols, rows int
	}
	w.termW = &gioterm.Terminal{
		Screen: screen,
		Shaper: w.edShaper,
		OnResize: func(c, r int) {
			size.Lock()
			size.cols, size.rows = c, r
			size.Unlock()
			go func() {
				calls.Lock() // after Start; the last call sends the latest size
				defer calls.Unlock()
				size.Lock()
				c, r := size.cols, size.rows
				size.Unlock()
				_ = w.terms.Resize(id, c, r)
			}()
		},
		OnOpenLink: func(link string) {
			go func() {
				if err := w.h.app.openURL(link); err != nil {
					w.notice(err.Error())
				}
			}()
		},
	}
	calls.Lock() // held until the shell started: resizes wait for it
	go func() {
		defer calls.Unlock()
		if old != "" {
			w.terms.Close(old)
		}
		if err := w.terms.Start(id, cwd, cols, rows, nil); err != nil {
			_, _ = screen.Write([]byte("[the terminal could not start: " + err.Error() + "]\r\n"))
			w.redraw()
		}
	}()
}

// termInput sends the terminal's input to its shell (TerminalAPI.Write); the
// screen calls it from a goroutine of its own.
type termInput struct {
	api *TerminalAPI
	id  string
}

func (t termInput) Write(p []byte) (int, error) {
	if err := t.api.Write(t.id, string(p)); err != nil {
		return 0, err
	}
	return len(p), nil
}

var _ io.Writer = termInput{}

func randomHex(n int) string {
	b := make([]byte, n)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// fileNode is a row of the file tree: a folder's entry from
// WorkspaceAPI.ListDir.
type fileNode struct {
	e workspace.Entry
	w *gioWindow
}

func (n fileNode) Name() string { return n.e.Name }
func (n fileNode) IsDir() bool  { return n.e.IsDir }

// Children lists the folder with WorkspaceAPI.ListDir. The tree asks from
// Layout, on the window's goroutine; one folder's listing is a single
// directory read.
func (n fileNode) Children() ([]tree.Node, error) {
	entries, err := n.w.ws.ListDir(n.e.Path)
	if err != nil {
		delete(n.w.listed, n.e.Path)
		return nil, err
	}
	n.w.listed[n.e.Path] = entries
	out := make([]tree.Node, len(entries))
	for i, e := range entries {
		out[i] = fileNode{e, n.w}
	}
	return out, nil
}

// setRoots shows the project's folders in the tree, each expanded.
func (w *gioWindow) setRoots(roots []string) {
	w.roots = roots
	w.listed = map[string][]workspace.Entry{}
	nodes := make([]tree.Node, len(roots))
	for i, r := range roots {
		nodes[i] = fileNode{workspace.Entry{Name: filepath.Base(r), Path: r, IsDir: true}, w}
	}
	w.tree.Model = tree.NewModel(nodes)
	for i := len(roots) - 1; i >= 0; i-- {
		w.tree.Model.Expand(i)
	}
}

// changedDirs are the loaded folders a batch of changed paths can change the
// listing of: each path's folder, and the path itself when it is a loaded
// folder (as the frontend's fsEvents.applyChanges).
func changedDirs(paths []string, listed map[string][]workspace.Entry) []string {
	var dirs []string
	for _, p := range paths {
		for _, d := range []string{filepath.Dir(p), p} {
			if _, ok := listed[d]; ok && !slices.Contains(dirs, d) {
				dirs = append(dirs, d)
			}
		}
	}
	return dirs
}

// refreshListings lists dirs again off the window's goroutine and reloads
// the tree's rows of those whose listing changed; a content edit doesn't
// change a listing, so open folders stay open.
func (w *gioWindow) refreshListings(dirs []string) {
	if len(dirs) == 0 {
		return
	}
	go func() {
		fresh := map[string][]workspace.Entry{}
		for _, d := range dirs {
			entries, _ := w.ws.ListDir(d) // nil for a folder that went away
			fresh[d] = entries
		}
		w.h.post(func() {
			if w.tree.Model == nil {
				return
			}
			for d, entries := range fresh {
				if old, ok := w.listed[d]; ok && slices.Equal(old, entries) {
					continue
				}
				for i := range w.tree.Model.Len() {
					if n, ok := w.tree.Model.Row(i).Node.(fileNode); ok && n.e.Path == d {
						w.tree.Model.Reload(i)
						break
					}
				}
			}
		})
	}()
}

// open shows path in a tab, reading it with WorkspaceAPI.ReadFile the first
// time; line (1-based, 0 for none) is scrolled to.
func (w *gioWindow) open(path string, line int) {
	if t := w.editors[path]; t != nil {
		w.tabs.Activate(w.tabs.Open(tabs.Tab{ID: path, Title: filepath.Base(path), Dirty: t.dirty}))
		if line > 0 {
			t.ed.ScrollToLine(line - 1)
		}
		t.ed.Focus()
		return
	}
	go func() {
		fc, err := w.ws.ReadFile(path)
		w.h.post(func() {
			switch {
			case err != nil:
				w.status = err.Error()
				return
			case fc.Binary:
				w.status = filepath.Base(path) + " is a binary file: not opened"
				return
			case fc.TooLarge:
				w.status = filepath.Base(path) + " is too large to open"
				return
			}
			if w.editors[path] == nil {
				var hl syntax.Highlighter = syntax.None{}
				if strings.HasSuffix(path, ".go") {
					hl = syntax.NewGo()
				}
				ed := editor.New(editor.Config{Theme: w.th, Face: w.face, Shaper: w.edShaper, Glyphs: w.glyphs, Highlighter: hl})
				ed.SetText(fc.Content)
				ed.Changed() // loading isn't an edit
				w.editors[path] = &editorTab{ed: ed, saved: fc.Content}
			}
			w.open(path, line)
		})
	}()
}

// save writes the active editor's text with WorkspaceAPI.WriteFile.
func (w *gioWindow) save() {
	i := w.tabs.Active()
	if i < 0 {
		return
	}
	path := w.tabs.Tab(i).ID
	t := w.editors[path]
	if t == nil {
		return
	}
	text := t.ed.Text()
	go func() {
		err := w.ws.WriteFile(path, text)
		w.h.post(func() {
			if err != nil {
				w.status = "Not saved: " + err.Error()
				return
			}
			t.saved = text
			t.dirty = t.ed.Text() != text
			w.tabs.SetDirty(path, t.dirty)
			w.status = "Saved " + path
		})
	}()
}

// closeTab closes tab i, asking first when it has unsaved changes.
func (w *gioWindow) closeTab(i int) {
	path := w.tabs.Tab(i).ID
	closeIt := func() {
		if j := w.tabs.Index(path); j >= 0 {
			w.tabs.Close(j)
			delete(w.editors, path)
		}
	}
	if t := w.editors[path]; t == nil || !t.dirty {
		closeIt()
		return
	}
	go func() {
		if w.h.dialogs.ask(w.h.app.quitContext(), "Close "+filepath.Base(path)+"?",
			"Your changes will be lost.", []string{"Close Without Saving"}, "") == 0 {
			w.h.post(closeIt)
		}
	}()
}

// loadPanels lists the extensions (extensions.API.List, which also starts
// the onStartup ones the first time) and shows their panels; of lists made
// at the same time, the last one asked for wins.
func (w *gioWindow) loadPanels() {
	seq := w.panelSeq.Add(1)
	var specs []extviews.Spec
	for _, info := range w.ext.List() {
		if !info.Enabled {
			continue
		}
		for _, p := range info.Panels {
			specs = append(specs, extviews.Spec{Ext: info.ID, View: p.ID, Title: p.Title, Kind: p.View})
		}
	}
	w.h.post(func() {
		if seq >= w.panelsShown {
			w.panelsShown = seq
			w.setPanels(specs)
		}
	})
}

// specKey is what identifies a panel's spec (Data is only for tab views).
func specKey(s extviews.Spec) string {
	return s.Ext + "\x00" + s.View + "\x00" + s.Title + "\x00" + s.Kind + "\x00" + s.Key
}

// setPanels replaces the panels when the list changed.
func (w *gioWindow) setPanels(specs []extviews.Spec) {
	if slices.EqualFunc(specs, w.specs, func(a, b extviews.Spec) bool { return specKey(a) == specKey(b) }) {
		return
	}
	for _, p := range w.panels {
		p.Close()
	}
	w.specs, w.panels, w.stacks = specs, nil, nil
	for _, s := range specs {
		w.panels = append(w.panels, extviews.NewPanel(extHost{w.ext, s.Ext}, s, extviews.Options{Invalidate: w.h.window.Invalidate}))
		w.stacks = append(w.stacks, &split.Split{Axis: layout.Vertical, Ratio: 0.5, MinFirst: 60, MinSecond: 60})
	}
}

// extHost adapts the extensions module's bound API (the calls the web
// frontend makes) to extviews.Host for one extension. The API runs every
// call with Flint's own context, so ctx is not passed on: an answer that
// arrives after the panel gave up on it is dropped by the panel.
type extHost struct {
	api *extensions.API
	id  string
}

// errTabTree: expanding a tree node of a tab view has no bound call (the
// web UI has none either); tab views aren't in the native window.
var errTabTree = errors.New("tab views are not in the native window yet")

func (e extHost) ResolveView(_ context.Context, view, key string, data json.RawMessage, parent string) (extviews.View, error) {
	switch {
	case parent == "":
		return e.api.ResolveView(e.id, view, key, data)
	case key == "":
		return e.api.Resolve(e.id, view, parent)
	}
	return extviews.View{}, errTabTree
}

func (e extHost) ViewAction(_ context.Context, view, key, item, action string) error {
	return e.api.ViewAction(e.id, view, key, item, action)
}

func (e extHost) ViewControl(_ context.Context, view, key, control, value string) error {
	return e.api.ViewControl(e.id, view, key, control, value)
}

func (e extHost) Execute(_ context.Context, command string, args json.RawMessage) error {
	return e.api.Execute(e.id, command, args)
}

func (e extHost) SubmitForm(_ context.Context, view, key string, values map[string]any) (extviews.FormResult, error) {
	raw, err := json.Marshal(values)
	if err != nil {
		return extviews.FormResult{}, err
	}
	return e.api.SubmitForm(e.id, view, key, raw)
}

func (e extHost) SetViewVisible(view, key string, visible bool) error {
	return e.api.SetViewVisible(e.id, view, key, visible)
}

var _ extviews.Host = extHost{}

// --- drawing ---

// shortcuts handles the window's keys before the widgets see them:
// Ctrl+S (⌘S) saves, Ctrl+Shift+P (⌘⇧P) opens the command list. In the
// terminal Ctrl+S stays the terminal's.
func (w *gioWindow) shortcuts(gtx layout.Context) {
	filters := []key.Filter{{Name: "P", Required: key.ModShortcut | key.ModShift}}
	if w.termW == nil || !w.termW.Focused() {
		filters = append(filters, key.Filter{Name: "S", Required: key.ModShortcut})
	}
	evFilters := make([]event.Filter, len(filters))
	for i, f := range filters {
		evFilters[i] = f
	}
	for {
		ev, ok := gtx.Event(evFilters...)
		if !ok {
			return
		}
		e, isKey := ev.(key.Event)
		if !isKey || e.State != key.Press {
			continue
		}
		switch e.Name {
		case "S":
			w.save()
		case "P":
			w.palette.show("Commands", w.commands())
		}
	}
}

// layout draws a frame.
func (w *gioWindow) layout(gtx layout.Context) {
	if text, ok := w.h.takeClip(); ok {
		gtx.Execute(clipboard.WriteCmd{Type: "application/text", Data: io.NopCloser(strings.NewReader(text))})
	}
	dlg := w.h.dialogs.current()
	if dlg == nil && !w.palette.open {
		w.shortcuts(gtx)
	}
	fill(gtx, w.th.Color("--bg"))
	layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			return w.side.Layout(gtx, w.th, w.layoutSidebar, func(gtx layout.Context) layout.Dimensions {
				return w.bottom.Layout(gtx, w.th, w.layoutEditors, w.layoutTerminal)
			})
		}),
		layout.Rigid(w.layoutStatus),
	)
	if w.palette.open {
		if c, ok := w.palette.layout(gtx, w.th, w.look.Mat); ok {
			go c.run()
		}
	}
	if dlg != nil {
		w.h.dialogs.layoutDialog(gtx, w.th, w.look.Mat, dlg)
	}
}

func (w *gioWindow) layoutSidebar(gtx layout.Context) layout.Dimensions {
	fill(gtx, w.th.Color("--bg-sidebar"))
	files := func(gtx layout.Context) layout.Dimensions {
		if w.tree.Model == nil {
			return w.label(gtx, "No folder open: File › Open Folder… (Ctrl+Shift+P)", "--fg-faint")
		}
		return w.tree.Layout(gtx, w.th, w.uiShaper)
	}
	if len(w.panels) == 0 {
		return files(gtx)
	}
	return w.sidebar.Layout(gtx, w.th, files, func(gtx layout.Context) layout.Dimensions {
		return w.stackPanels(gtx, 0)
	})
}

// stackPanels lays out the panels from i on, each above the rest.
func (w *gioWindow) stackPanels(gtx layout.Context, i int) layout.Dimensions {
	if i == len(w.panels)-1 {
		return w.panels[i].Layout(gtx, w.look)
	}
	return w.stacks[i].Layout(gtx, w.th,
		func(gtx layout.Context) layout.Dimensions { return w.panels[i].Layout(gtx, w.look) },
		func(gtx layout.Context) layout.Dimensions { return w.stackPanels(gtx, i+1) })
}

func (w *gioWindow) layoutEditors(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			return w.strip.Layout(gtx, w.th, w.uiShaper)
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			fill(gtx, w.th.Color("--bg-editor"))
			i := w.tabs.Active()
			if i < 0 {
				return w.label(gtx, "Open a file from the tree. Ctrl+S saves, Ctrl+Shift+P lists the commands.", "--fg-faint")
			}
			path := w.tabs.Tab(i).ID
			t := w.editors[path]
			if t == nil {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			dims := t.ed.Layout(gtx)
			if t.ed.Changed() {
				t.dirty = t.ed.Text() != t.saved
				w.tabs.SetDirty(path, t.dirty)
			}
			return dims
		}))
}

func (w *gioWindow) layoutTerminal(gtx layout.Context) layout.Dimensions {
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx,
		layout.Rigid(func(gtx layout.Context) layout.Dimensions {
			title := "Terminal"
			if w.termLabel != "" {
				title += " — " + w.termLabel
			}
			return w.label(gtx, title, "--fg-muted")
		}),
		layout.Flexed(1, func(gtx layout.Context) layout.Dimensions {
			if w.termW == nil {
				return layout.Dimensions{Size: gtx.Constraints.Max}
			}
			return w.termW.Layout(gtx, w.th)
		}))
}

func (w *gioWindow) layoutStatus(gtx layout.Context) layout.Dimensions {
	m := recordWidget(gtx, func(gtx layout.Context) layout.Dimensions {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		text := w.status
		if text == "" && len(w.roots) > 0 {
			text = strings.Join(w.roots, "  ·  ")
		}
		return w.label(gtx, text, "--fg-muted")
	})
	paint.FillShape(gtx.Ops, w.th.Color("--bg-sidebar"), clip.Rect(image.Rectangle{Max: m.dims.Size}).Op())
	m.call.Add(gtx.Ops)
	return m.dims
}

// label is one line of UI text.
func (w *gioWindow) label(gtx layout.Context, s, colorVar string) layout.Dimensions {
	return layout.Inset{Top: unit.Dp(3), Bottom: unit.Dp(3), Left: unit.Dp(8), Right: unit.Dp(8)}.Layout(gtx, func(gtx layout.Context) layout.Dimensions {
		l := material.Body2(w.look.Mat, s)
		l.Color = w.th.Color(colorVar)
		l.MaxLines = 1
		return l.Layout(gtx)
	})
}

// fill paints the incoming maximum constraints.
func fill(gtx layout.Context, c color.NRGBA) {
	defer clip.Rect(image.Rectangle{Max: gtx.Constraints.Max}).Push(gtx.Ops).Pop()
	paint.ColorOp{Color: c}.Add(gtx.Ops)
	paint.PaintOp{}.Add(gtx.Ops)
}

// recorded is a widget drawn into a macro, to be drawn over a background
// sized to it.
type recorded struct {
	call op.CallOp
	dims layout.Dimensions
}

func recordWidget(gtx layout.Context, w layout.Widget) recorded {
	m := op.Record(gtx.Ops)
	d := w(gtx)
	return recorded{call: m.Stop(), dims: d}
}
