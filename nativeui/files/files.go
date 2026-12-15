// Package files is the workspace area of Flint's native window
// (docs/design/native-ui.md): the Files side panel (the project's folders
// as a tree), files in editor tabs, and opening and adding folders. It
// ports the web UI's store/workspace.ts, store/fsEvents.ts,
// components/sidebar/FileTree.tsx and the "file" tab of
// components/editor/EditorArea.tsx, as far as the native window had them;
// what is not here yet is listed in the design doc.
package files

import (
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"gioui.org/layout"

	"flint/internal/workspace"
	"flint/nativeui/editor"
	"flint/nativeui/editor/buffer"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/tree"
)

// Backend is what the area calls: WorkspaceAPI's methods. Every call is
// made off the UI goroutine (shell.Go), except ListDir for a folder the user
// expands (one directory read).
type Backend interface {
	InitialFolder() string
	// InitialFiles are the files Flint was started with (folders left out).
	InitialFiles() []string
	RecentFolders() []string
	PickFolder() (string, error)
	OpenFolder(path string) (string, error)
	AddRoot(path string) (string, error)
	IsTrusted(root string) bool
	ListDir(path string) ([]workspace.Entry, error)
	ReadFile(path string) (workspace.FileContent, error)
	WriteFile(path, content string) error
	// IndexFiles counts a workspace folder's files (the status bar's count).
	IndexFiles(root string) (int, error)
	RemoveRoot(path string) error
	CreateFile(dir, name string) (string, error)
	CreateFolder(dir, name string) (string, error)
	RenamePath(path, newName string) (string, error)
	TrashPaths(paths []string) ([]string, error)
	RevealInFinder(path string) error
	TrustFolder(path string) error
}

// The events this area takes from the bus (the host decodes them).
type (
	// Changed: files and folders changed on disk (fs:changed).
	Changed struct{ Paths []string }
	// Rescan: the watcher lost events under Root (fs:rescan).
	Rescan struct{ Root string }
	// Warning: the watcher's warning, shown as an error toast (fs:warning).
	Warning struct{ Message string }
	// OpenFolderRequest opens a folder (menu:open-folder: File ▸ Open
	// Recent ▸ a folder, a second `flint <folder>`).
	OpenFolderRequest struct{ Path string }
	// RecentRequest shows the recent folders (menu:open-recent: File ▸
	// Open Folder…).
	RecentRequest struct{}
	// AddFolderRequest picks a folder to add (menu:add-project).
	AddFolderRequest struct{}
	// OpenFileRequest opens a file at a 1-based line, 0 for none
	// (extensions:openFile and other areas' "open this file"). When To >
	// From, the 0-based UTF-16 columns [From, To) of Line are selected (a
	// search match, a definition's name: the web UI's openFile(path, {line,
	// from, to})); with only From set the cursor goes to that column.
	OpenFileRequest struct {
		Path     string
		Line     int
		From, To int
		// cursor puts the cursor at From also when it is 0 (a restored
		// tab's saved cursor).
		cursor bool
	}
	// AddRootRequest adds a folder to the workspace (an agent task's
	// worktree: workspace.addRoot).
	AddRootRequest struct{ Path string }
)

// The events this area publishes about its file editors, on the UI
// goroutine, for the areas that work inside them (language server, git
// blame and marks, breakpoints, inline suggestions). A subscriber sets only
// the editor.Hooks fields it owns and calls the editor only on the UI
// goroutine.
type (
	// EditorOpened: a file tab's editor was made and holds the file's text.
	EditorOpened struct {
		Path   string
		Editor *editor.Editor
	}
	// Edited: the user changed the text (at most once a frame).
	Edited struct {
		Path   string
		Editor *editor.Editor
	}
	// Saved: Text was written to Path.
	Saved struct {
		Path string
		Text string
	}
	// EditorClosed: the file's tab is gone; its editor is no longer used.
	EditorClosed struct{ Path string }
	// Saving is published before a file tab's text is written, for the
	// areas that tidy it first (FileView.tsx tidyBeforeSave: organize
	// imports and format on save). A subscriber that changes the text calls
	// Hold in its handler and the release it returns when done, on the UI
	// goroutine; the write waits for every release, or SaveHoldTimeout.
	Saving struct {
		Path   string
		Editor *editor.Editor
		Hold   func() (release func())
	}
)

// Viewer is how another area shows some files in place of their text
// editor, or around it: the preview area's image tabs and Markdown preview
// (EditorArea.tsx FileOrImage, FileView.tsx's md-layout). An area
// publishes one on the bus when it installs; the files area keeps them in
// that order.
type Viewer struct {
	// Open, when set, may take a file over before it is read: it shows
	// r.Path in a tab of its own (ID TabID(r.Path), Kind TabKind; in the
	// background when asked) and returns true, or returns false to leave
	// the file to the text editor. It is not asked for a file whose tab is
	// open.
	Open func(r OpenFileRequest, background bool) bool
	// Wrap, when set, may lay a new file tab out around its editor: it
	// returns the widget that draws the tab, given the one that draws the
	// editor, or nil to leave the tab as it is.
	Wrap func(path string, ed *editor.Editor, editor layout.Widget) layout.Widget
}

// TreeMenu is how another area adds entries to the file tree's context
// menu (fileTreeMenu.ts: the run, debug and profile entries, Show History,
// Show Diff and Rollback, and the entries feature modules contribute,
// lib/features.ts FileMenuItem). An area publishes one on the bus when it
// installs. Groups are shown by Order, each after a separator, after the
// folder's own entries (… Find in Folder, Add to Agent Chat) and before the
// workspace folder's (Add Folder to Workspace, Remove from Workspace).
type TreeMenu struct {
	Order int
	// Items returns the group's entries for the right-clicked rows (one
	// or more); none leaves the group out. A Separator may split it.
	Items func(targets []TreeTarget) []shell.MenuItem
}

// TreeTarget is a row the tree menu is for.
type TreeTarget struct {
	Path  string
	IsDir bool
}

// SaveHoldTimeout is how long a save waits for Saving's holds
// (TIDY_TIMEOUT_MS).
const SaveHoldTimeout = 3 * time.Second

// TabKind is the kind of the file editor tabs ("file:<path>").
const TabKind = "file"

// TabID is the id of the tab of a file.
func TabID(path string) string { return "file:" + path }

// Area is the workspace area.
type Area struct {
	s *shell.Shell
	b Backend

	roots  []string
	tree   tree.Tree
	listed map[string][]workspace.Entry // the listing each loaded folder showed
	recent []string

	pendingSelect     string // a path to select once its row is listed
	fileCount         int
	counting, recount bool
	dismissed         map[string]bool // trust banners hidden this run
	banner            trustBanner
	viewers           []Viewer
	treeMenus         []TreeMenu
}

// Install registers the area with the shell: the Files panel, the file tab
// kind, the workspace commands and the bus subscriptions. Call Start once
// the window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, listed: map[string][]workspace.Entry{}, dismissed: map[string]bool{}}
	a.tree.OnActivate = func(n tree.Node) {
		if f, ok := n.(fileNode); ok && !f.e.IsDir {
			a.Open(f.e.Path, 0)
		}
	}
	a.tree.OnMenu = a.treeMenuAt
	a.tree.OnKey = a.treeKey
	a.tree.Icon = func(gtx layout.Context, n tree.Node, open bool) layout.Dimensions {
		return s.FileIcon(gtx, n.Name(), n.IsDir(), open)
	}
	must(s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "file", AskBeforeQuit: true}))
	must(s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Icon: "files", Order: 10, Content: panel{a},
		Command: &shell.PanelCommand{Keywords: "folder tree explorer"}}))
	hasRoot := func() bool { return len(a.roots) > 0 }
	s.Commands.RegisterAll(
		shell.Command{ID: "project.recent", Title: "Recent Folders…", Category: "Workspace", Keywords: "open folder", Run: a.ShowRecent},
		shell.Command{ID: "project.openFolder", Title: "Open Folder…", Category: "Workspace", Run: a.PickAndOpen},
		shell.Command{ID: "project.addToWorkspace", Title: "Add Folder to Workspace…", Category: "Workspace",
			Keywords: "attach folder multi root", When: hasRoot, Run: a.PickAndAdd},
		shell.Command{ID: "project.reloadTree", Title: "Reload File Tree", Category: "Workspace", Keywords: "refresh",
			When: hasRoot, Run: a.reloadTree},
	)
	s.AddNewTabItems(10, func() []shell.MenuItem {
		return []shell.MenuItem{{Label: "New File…", Disabled: len(a.roots) == 0, Run: func() { a.StartCreate(a.newFileDir(), NewFile) }}}
	})
	s.AddStatusItem(shell.BarItem{ID: "files.count", Side: shell.Right, Order: 10, Text: func() string {
		if len(a.roots) == 0 {
			return ""
		}
		return filesText(a.fileCount)
	}})
	s.AddBanner(10, a.layoutTrustBanner)
	w := s.Welcome()
	w.HasFolder = hasRoot
	w.OpenFolder = a.PickAndOpen
	w.Recent = func() []string { return a.recent }
	w.OpenRecent = a.OpenFolder
	projectName := func() string {
		if len(a.roots) == 0 {
			return "Open folder"
		}
		return filepath.Base(a.roots[0])
	}
	s.AddTitleItem(shell.BarItem{ID: "files.project", Side: shell.Left, Order: 10,
		Draw: s.FolderDraw(projectName), IconSize: 16, Bold: true, Caret: true,
		Text: projectName,
		Extra: func() string {
			if len(a.roots) > 1 {
				return "+" + strconv.Itoa(len(a.roots)-1)
			}
			return ""
		},
		Tooltip: func() string {
			if len(a.roots) == 0 {
				return "Open a folder"
			}
			return strings.Join(a.roots, "\n")
		},
		OnClick: a.projectMenu})

	shell.Subscribe(s.Bus, func(e Changed) {
		a.refreshListings(changedDirs(e.Paths, a.listed))
		a.reloadOpen(e.Paths)
	})
	shell.Subscribe(s.Bus, func(e Rescan) { a.refreshListings([]string{e.Root}) })
	shell.Subscribe(s.Bus, func(e Warning) { s.Toast(e.Message, shell.ToastError) })
	shell.Subscribe(s.Bus, func(e OpenFolderRequest) { a.OpenFolder(e.Path) })
	shell.Subscribe(s.Bus, func(RecentRequest) { a.ShowRecent() })
	shell.Subscribe(s.Bus, func(AddFolderRequest) { a.PickAndAdd() })
	shell.Subscribe(s.Bus, func(e OpenFileRequest) { a.OpenAt(e) })
	shell.Subscribe(s.Bus, func(e AddRootRequest) { a.AddRoot(e.Path) })
	shell.Subscribe(s.Bus, func(v Viewer) { a.viewers = append(a.viewers, v) })
	shell.Subscribe(s.Bus, func(m TreeMenu) {
		if m.Items == nil {
			return
		}
		a.treeMenus = append(a.treeMenus, m)
		slices.SortStableFunc(a.treeMenus, func(x, y TreeMenu) int { return x.Order - y.Order })
	})
	a.publishSession()
	return a
}

func must[T any](_ T, err error) {
	if err != nil {
		panic("files: " + err.Error())
	}
}

// Start opens the initial folder and files, as the web UI does when its page
// loads (workspace.init, openInitialFiles).
func (a *Area) Start() {
	type initial struct {
		folder string
		files  []string
		recent []string
	}
	shell.Go(a.s, func() (initial, error) {
		return initial{a.b.InitialFolder(), a.b.InitialFiles(), a.b.RecentFolders()}, nil
	}, func(in initial, _ error) {
		a.recent = in.recent
		if in.folder != "" {
			a.OpenFolder(in.folder)
		}
		for _, f := range in.files {
			a.Open(f, 0)
		}
	})
}

// Roots are the open folders.
func (a *Area) Roots() []string { return slices.Clone(a.roots) }

// OpenFolder opens folder as the project (WorkspaceAPI.OpenFolder), like
// workspace.openFolder; open tabs stay.
func (a *Area) OpenFolder(folder string) {
	shell.Go(a.s, func() (opened, error) {
		root, err := a.b.OpenFolder(folder)
		if err != nil {
			return opened{}, err
		}
		return opened{root, a.b.IsTrusted(root), a.b.RecentFolders()}, nil
	}, func(o opened, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.recent = o.recent
		a.setRoots([]string{o.root}, map[string]bool{o.root: o.trusted})
	})
}

type opened struct {
	root    string
	trusted bool
	recent  []string
}

// PickAndOpen shows the folder picker and opens the folder chosen.
func (a *Area) PickAndOpen() {
	shell.Go(a.s, a.b.PickFolder, func(path string, err error) {
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case path != "":
			a.OpenFolder(path)
		}
	})
}

// PickAndAdd picks a folder and attaches it (AddRoot).
func (a *Area) PickAndAdd() {
	shell.Go(a.s, a.b.PickFolder, func(path string, err error) {
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case path != "":
			a.AddRoot(path)
		}
	})
}

// AddRoot attaches folder to the workspace (workspace.addRoot): a folder
// already in it, inside one or holding one is refused (addRootError).
func (a *Area) AddRoot(folder string) {
	if msg := AddRootError(a.roots, folder); msg != "" {
		a.s.Toast(msg, shell.ToastError)
		return
	}
	shell.Go(a.s, func() (opened, error) {
		root, err := a.b.AddRoot(folder)
		if err != nil {
			return opened{}, err
		}
		return opened{root: root, trusted: a.b.IsTrusted(root)}, nil
	}, func(o opened, err error) {
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case o.root != "":
			trusted := map[string]bool{o.root: o.trusted}
			for r, ok := range a.s.Workspace().Trusted {
				trusted[r] = ok
			}
			a.setRoots(append(slices.Clone(a.roots), o.root), trusted)
		}
	})
}

// ShowRecent lists the recent folders to open, after "Open Folder…"
// (RecentProjects.tsx, File ▸ Open Folder…).
func (a *Area) ShowRecent() {
	shell.Go(a.s, func() ([]string, error) { return a.b.RecentFolders(), nil }, func(recent []string, _ error) {
		a.recent = recent
		a.s.OpenPicker(shell.Picker{
			Placeholder: "Open a recent folder…",
			Empty:       "No recent folders",
			Query: func(q string, reply func([]shell.PickItem)) {
				items := []shell.PickItem{{Label: "Open Folder…", Detail: "Browse", Run: a.PickAndOpen}}
				for _, p := range recent {
					if slices.Contains(a.roots, p) {
						continue
					}
					m := shell.Fuzzy(q, filepath.Base(p))
					if m == nil {
						continue
					}
					items = append(items, shell.PickItem{Label: filepath.Base(p), Positions: m.Positions, Detail: p, Run: func() { a.OpenFolder(p) }})
				}
				reply(items)
			},
		})
	})
}

// projectMenu is the title bar's folder menu (TitleBar.tsx ProjectWidget).
func (a *Area) projectMenu() {
	s := a.s
	items := []shell.MenuItem{
		{Label: "Open Folder…", Keys: "Mod+O", Run: a.ShowRecent},
		{Label: "Add Folder to Workspace…", Keys: "Mod+Shift+O", Disabled: len(a.roots) == 0, Run: a.PickAndAdd},
	}
	if len(a.roots) > 1 {
		items = append(items, shell.MenuItem{Section: true, Label: "Workspace"})
		labels := shell.RootLabels(a.roots)
		for i, r := range a.roots {
			items = append(items, shell.MenuItem{Label: labels[i], Hint: r, Disabled: true})
		}
	}
	var recent []shell.MenuItem
	for _, p := range a.recent {
		if !slices.Contains(a.roots, p) {
			recent = append(recent, shell.MenuItem{Label: filepath.Base(p), Hint: p, Run: func() { a.OpenFolder(p) }})
		}
	}
	if len(recent) > 0 {
		items = append(items, shell.MenuItem{Section: true, Label: "Recent"})
		items = append(items, recent...)
	}
	s.OpenDropdown(items, shell.MenuOptions{Anchor: s.BarAnchor(), MinWidth: 320})
}

// setRoots shows the folders in the tree, each expanded, and tells the
// other areas (shell.SetWorkspace).
func (a *Area) setRoots(roots []string, trusted map[string]bool) {
	a.roots = slices.Clone(roots)
	a.listed = map[string][]workspace.Entry{}
	nodes := make([]tree.Node, len(roots))
	for i, r := range roots {
		nodes[i] = fileNode{workspace.Entry{Name: filepath.Base(r), Path: r, IsDir: true}, a}
	}
	a.tree.Model = tree.NewModel(nodes)
	for i := len(roots) - 1; i >= 0; i-- {
		a.tree.Model.Expand(i)
	}
	if trusted == nil {
		trusted = a.s.Workspace().Trusted
	}
	a.s.SetWorkspace(shell.Workspace{Roots: roots, Trusted: trusted})
	for _, t := range a.s.TabsOfKind(TabKind) {
		a.s.SetTabStatus(t.ID, shell.DisplayPath(a.roots, t.Path))
	}
	a.refreshFiles()
}

// newFileDir is where "+" ▸ New File… creates: the active file's folder,
// else the active workspace folder (EditorArea.tsx newFileDir).
func (a *Area) newFileDir() string {
	if t, ok := a.s.Tab(a.s.ActiveTab()); ok && t.Kind == TabKind {
		return filepath.Dir(t.Path)
	}
	return a.s.ActiveRoot()
}

// fileNode is a row of the tree: a folder's entry from ListDir.
type fileNode struct {
	e workspace.Entry
	a *Area
}

func (n fileNode) Name() string { return n.e.Name }
func (n fileNode) IsDir() bool  { return n.e.IsDir }

// Children lists the folder. The tree asks from Layout, on the UI
// goroutine; one folder's listing is a single directory read.
func (n fileNode) Children() ([]tree.Node, error) {
	entries, err := n.a.b.ListDir(n.e.Path)
	if err != nil {
		delete(n.a.listed, n.e.Path)
		return nil, err
	}
	n.a.listed[n.e.Path] = entries
	if n.a.pendingSelect != "" {
		n.a.s.Post(n.a.applyPendingSelect) // once the rows are in the model
	}
	out := make([]tree.Node, len(entries))
	for i, e := range entries {
		out[i] = fileNode{e, n.a}
	}
	return out, nil
}

// ChangedDirs are the loaded folders a batch of changed paths can change the
// listing of: each path's folder, and the path itself when it is a loaded
// folder (fsEvents.applyChanges).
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

// refreshListings lists dirs again off the UI goroutine and reloads the
// rows of those whose listing changed; a content edit doesn't change a
// listing, so open folders stay open.
func (a *Area) refreshListings(dirs []string) {
	if len(dirs) == 0 {
		return
	}
	shell.Go(a.s, func() (map[string][]workspace.Entry, error) {
		fresh := map[string][]workspace.Entry{}
		for _, d := range dirs {
			entries, _ := a.b.ListDir(d) // nil for a folder that went away
			fresh[d] = entries
		}
		return fresh, nil
	}, func(fresh map[string][]workspace.Entry, _ error) {
		if a.tree.Model == nil {
			return
		}
		for d, entries := range fresh {
			if old, ok := a.listed[d]; ok && slices.Equal(old, entries) {
				continue
			}
			for i := range a.tree.Model.Len() {
				if n, ok := a.tree.Model.Row(i).Node.(fileNode); ok && n.e.Path == d {
					a.tree.Model.Reload(i)
					break
				}
			}
		}
	})
}

// panel is the Files side panel.
type panel struct{ a *Area }

func (p panel) Layout(gtx shell.C) shell.D {
	a := p.a
	if a.tree.Model == nil {
		return layout.UniformInset(8).Layout(gtx, func(gtx shell.C) shell.D {
			return a.s.Label(gtx, "No folder open: "+a.s.KeyHint("project.recent")+" opens one", "--fg-faint")
		})
	}
	d := a.tree.Layout(gtx, a.s.Theme, a.s.UIShaper)
	return d
}

// Focus focuses the tree at the next frame.
func (p panel) Focus() { p.a.tree.RequestFocus() }

// Focused: the tree has the focus (it comes back after a menu or prompt).
func (p panel) Focused() bool { return p.a.tree.Focused() }

// Open shows path in a tab, reading it the first time; line (1-based, 0 for
// none) is scrolled to.
func (a *Area) Open(path string, line int) { a.OpenAt(OpenFileRequest{Path: path, Line: line}) }

// OpenAt opens r.Path and goes to r.Line, selecting [From, To) on it.
func (a *Area) OpenAt(r OpenFileRequest) { a.open(r, false) }

// openBackground opens path in a tab without switching to it.
func (a *Area) openBackground(path string) { a.open(OpenFileRequest{Path: path}, true) }

func (a *Area) open(r OpenFileRequest, background bool) {
	path := r.Path
	id := TabID(path)
	if t, ok := a.s.Tab(id); ok {
		if !background {
			a.s.OpenTab(*t)
		}
		if ft, ok := t.Content.(*fileTab); ok {
			ft.goTo(r)
		}
		return
	}
	for _, v := range a.viewers {
		if v.Open != nil && v.Open(r, background) {
			return
		}
	}
	shell.Go(a.s, func() (workspace.FileContent, error) { return a.b.ReadFile(path) }, func(fc workspace.FileContent, err error) {
		a.show(r, fc, err, background)
	})
}

// show opens r.Path's tab with the text read (or says why not).
func (a *Area) show(r OpenFileRequest, fc workspace.FileContent, err error, background bool) {
	path := r.Path
	id := TabID(path)
	{
		name := filepath.Base(path)
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
			return
		case fc.Binary:
			a.s.Toast(name+" is a binary file: not opened", shell.ToastInfo)
			return
		case fc.TooLarge:
			a.s.Toast(name+" is too large to open", shell.ToastInfo)
			return
		}
		if _, ok := a.s.Tab(id); !ok {
			ed := editor.New(editor.Config{Theme: a.s.Theme, Face: a.s.MonoFace, Shaper: a.s.MonoShaper, Glyphs: a.s.Glyphs, Highlighter: syntax.ForFile(path)})
			ed.SetText(fc.Content)
			ed.Changed() // loading isn't an edit
			ft := &fileTab{a: a, path: path, ed: ed, saved: fc.Content}
			for _, v := range a.viewers {
				if v.Wrap != nil {
					if ft.wrap = v.Wrap(path, ed, ed.Layout); ft.wrap != nil {
						break
					}
				}
			}
			tab := shell.Tab{ID: id, Kind: TabKind, Title: name, Tip: path, Path: path,
				Status: shell.DisplayPath(a.roots, path), Content: ft}
			if background {
				a.s.AddTab(tab)
			} else {
				a.s.OpenTab(tab)
			}
			a.s.Bus.Publish(EditorOpened{Path: path, Editor: ed})
		} else if !background {
			a.s.ActivateTab(id)
		}
		if t, ok := a.s.Tab(id); ok {
			t.Content.(*fileTab).goTo(r)
		}
	}
}

// fileTab is an open file.
type fileTab struct {
	a     *Area
	path  string
	ed    *editor.Editor
	saved string // the text on disk, as last read or written
	dirty bool
	wrap  layout.Widget // a Viewer's layout around the editor, or nil

	saving  bool          // a save runs; saves asked meanwhile wait
	waiting []func(error) // their done callbacks: one more save serves them
}

// goTo scrolls to r.Line and puts the cursor (or selection) there.
func (t *fileTab) goTo(r OpenFileRequest) {
	if r.Line <= 0 {
		return
	}
	l := r.Line - 1
	if r.From > 0 || r.To > r.From || r.cursor {
		from := t.ed.PosFromUTF16(l, r.From)
		to := from
		if r.To > r.From {
			to = t.ed.PosFromUTF16(l, r.To)
		}
		t.ed.Doc().SetCursors([]buffer.Cursor{{Anchor: from, Head: to, Goal: -1}}, 0)
		t.ed.RevealCursor()
	}
	t.ed.ScrollToLine(l)
}

func (t *fileTab) Layout(gtx shell.C) shell.D {
	var d shell.D
	if t.wrap != nil {
		d = t.wrap(gtx)
	} else {
		d = t.ed.Layout(gtx)
	}
	if t.ed.Changed() {
		t.dirty = t.ed.Text() != t.saved
		t.a.s.SetTabDirty(TabID(t.path), t.dirty)
		t.a.s.Bus.Publish(Edited{Path: t.path, Editor: t.ed})
	}
	return d
}

// Dispose tells the other areas the editor is gone.
func (t *fileTab) Dispose() { t.a.s.Bus.Publish(EditorClosed{Path: t.path}) }

func (t *fileTab) Focus() { t.ed.Focus() }

func (t *fileTab) FocusScope() shell.Scope {
	if t.ed.Focused() {
		return shell.ScopeEditor
	}
	return 0
}

// Save tidies the text (Saving), then writes it with WriteFile, unless the
// file changed on disk since it was read and the user doesn't want to
// overwrite that (FileView.tsx save, confirmOverwriteIfChanged). Saves are
// chained: one runs at a time.
func (t *fileTab) Save(done func(error)) {
	if t.saving {
		t.waiting = append(t.waiting, done)
		return
	}
	t.saving = true
	finish := func(err error) {
		t.saving = false
		if done != nil {
			done(err)
		}
		if w := t.waiting; len(w) > 0 {
			t.waiting = nil
			t.Save(func(err error) {
				for _, d := range w {
					if d != nil {
						d(err)
					}
				}
			})
		}
	}
	t.a.beforeSave(t, func() { t.write(finish) })
}

func (t *fileTab) write(done func(error)) {
	text, saved := t.ed.Text(), t.saved
	a := t.a
	shell.Go(a.s, func() (bool, error) {
		disk, err := a.b.ReadFile(t.path)
		if err != nil {
			return false, nil // deleted meanwhile: saving recreates it
		}
		return !disk.Binary && !disk.TooLarge && disk.Content != saved, nil
	}, func(changed bool, _ error) {
		if !changed {
			t.writeNow(text, done)
			return
		}
		a.s.Confirm(filepath.Base(t.path)+" was changed on disk (probably by the agent) after you started editing. Overwrite those changes with your version?", "Overwrite", func(ok bool) {
			if !ok {
				a.s.Toast("Not saved — your edits stay in the editor. Compare with the disk version in the Commit panel ("+a.s.FormatKeys("Mod+K")+").", shell.ToastInfo)
				done(nil)
				return
			}
			t.writeNow(text, done)
		})
	})
}

func (t *fileTab) writeNow(text string, done func(error)) {
	shell.Go(t.a.s, func() (struct{}, error) { return struct{}{}, t.a.b.WriteFile(t.path, text) }, func(_ struct{}, err error) {
		if err == nil {
			t.saved = text
			t.dirty = t.ed.Text() != text
			t.a.s.SetTabDirty(TabID(t.path), t.dirty)
			t.a.s.Bus.Publish(Saved{Path: t.path, Text: text})
		}
		done(err)
	})
}

// beforeSave publishes Saving and runs write once every hold was released
// (or after SaveHoldTimeout). The bus runs a publish's handlers in one post,
// so a post queued after it runs after them: holds taken there count.
func (a *Area) beforeSave(t *fileTab, write func()) {
	holds, published, fired := 0, false, false
	fire := func() {
		if !fired && published && holds == 0 {
			fired = true
			write()
		}
	}
	hold := func() func() {
		holds++
		var once sync.Once
		return func() {
			once.Do(func() {
				holds--
				fire()
			})
		}
	}
	if !a.s.Bus.Publish(Saving{Path: t.path, Editor: t.ed, Hold: hold}) {
		published = true
		fire()
		return
	}
	a.s.Post(func() {
		published = true
		fire()
	})
	time.AfterFunc(SaveHoldTimeout, func() {
		a.s.Post(func() {
			if !fired {
				published, holds = true, 0
				fire()
			}
		})
	})
}

// reloadOpen reloads the open files among paths that changed on disk:
// clean buffers in place, a warning for one with unsaved edits
// (FileView.tsx reloadFromDisk).
func (a *Area) reloadOpen(paths []string) {
	for _, p := range paths {
		t, ok := a.s.Tab(TabID(p))
		if !ok {
			continue
		}
		ft, ok := t.Content.(*fileTab)
		if !ok || ft.saving {
			continue // a save in flight: its own write is what changed
		}
		shell.Go(a.s, func() (workspace.FileContent, error) { return a.b.ReadFile(p) }, func(fc workspace.FileContent, err error) {
			if err != nil || fc.Binary || fc.TooLarge || fc.Content == ft.saved || ft.saving {
				return // deleted or unreadable: the buffer stays
			}
			if _, open := a.s.Tab(TabID(p)); !open {
				return
			}
			if ft.ed.Text() != ft.saved {
				a.s.Toast(filepath.Base(p)+" changed on disk — you have unsaved edits", shell.ToastError)
				return
			}
			ft.saved = fc.Content
			if e, ok := MinimalEdit(ft.ed.Text(), fc.Content); ok {
				ft.ed.ApplyEdits([]buffer.Edit{e})
			}
		})
	}
}

// MinimalEdit is the one edit that turns old into new, as small as their
// common start and end allow (lib/textDiff.ts minimalChange), in "\n" space
// with positions in old; false when they are the same.
func MinimalEdit(old, new string) (buffer.Edit, bool) {
	o := strings.ReplaceAll(old, "\r\n", "\n")
	n := strings.ReplaceAll(new, "\r\n", "\n")
	if o == n {
		return buffer.Edit{}, false
	}
	p := 0
	for p < len(o) && p < len(n) && o[p] == n[p] {
		p++
	}
	for p > 0 && (p < len(o) && !utf8.RuneStart(o[p]) || p < len(n) && !utf8.RuneStart(n[p])) {
		p--
	}
	q := 0
	for q < len(o)-p && q < len(n)-p && o[len(o)-1-q] == n[len(n)-1-q] {
		q++
	}
	for q > 0 && (!utf8.RuneStart(o[len(o)-q]) || !utf8.RuneStart(n[len(n)-q])) {
		q--
	}
	return buffer.Edit{From: posAt(o, p), To: posAt(o, len(o)-q), Text: n[p : len(n)-q]}, true
}

// posAt is the buffer position of byte offset i of text.
func posAt(text string, i int) buffer.Pos {
	before := text[:i]
	line := strings.Count(before, "\n")
	return buffer.Pos{Line: line, Col: i - (strings.LastIndex(before, "\n") + 1)}
}

// RequestClose asks before unsaved edits are lost (requestCloseTab).
func (t *fileTab) RequestClose(close func()) {
	if !t.dirty {
		close()
		return
	}
	t.a.s.Confirm("Discard unsaved changes in "+filepath.Base(t.path)+"?", "Discard", func(ok bool) {
		if ok {
			close()
		}
	})
}

// filesText is the status bar's file count ("1 file", "12,345 files").
func filesText(n int) string {
	if n == 1 {
		return "1 file"
	}
	return formatCount(n) + " files"
}
