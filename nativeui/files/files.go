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

	"gioui.org/layout"

	"flint/internal/workspace"
	"flint/nativeui/editor"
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
	// (extensions:openFile and other areas' "open this file").
	OpenFileRequest struct {
		Path string
		Line int
	}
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
)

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
}

// Install registers the area with the shell: the Files panel, the file tab
// kind, the workspace commands and the bus subscriptions. Call Start once
// the window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, listed: map[string][]workspace.Entry{}}
	a.tree.OnActivate = func(n tree.Node) {
		if f, ok := n.(fileNode); ok && !f.e.IsDir {
			a.Open(f.e.Path, 0)
		}
	}
	must(s.RegisterTabKind(shell.TabKind{ID: TabKind, AskBeforeQuit: true}))
	must(s.AddPanel(shell.SidePanel{ID: "files", Title: "Files", Icon: "files", Order: 10, Content: panel{a},
		Command: &shell.PanelCommand{Keywords: "folder tree explorer"}}))
	hasRoot := func() bool { return len(a.roots) > 0 }
	s.Commands.RegisterAll(
		shell.Command{ID: "project.recent", Title: "Recent Folders…", Category: "Workspace", Keywords: "open folder", Run: a.ShowRecent},
		shell.Command{ID: "project.openFolder", Title: "Open Folder…", Category: "Workspace", Run: a.PickAndOpen},
		shell.Command{ID: "project.addToWorkspace", Title: "Add Folder to Workspace…", Category: "Workspace",
			Keywords: "attach folder multi root", When: hasRoot, Run: a.PickAndAdd},
		shell.Command{ID: "project.reloadTree", Title: "Reload File Tree", Category: "Workspace", Keywords: "refresh",
			When: hasRoot, Run: func() { a.setRoots(a.roots, nil) }},
	)
	w := s.Welcome()
	w.HasFolder = hasRoot
	w.OpenFolder = a.PickAndOpen
	w.Recent = func() []string { return a.recent }
	w.OpenRecent = a.OpenFolder
	s.AddTitleItem(shell.BarItem{ID: "files.project", Side: shell.Left, Order: 10, Icon: "files",
		Text: func() string {
			if len(a.roots) == 0 {
				return "Open folder"
			}
			name := filepath.Base(a.roots[0])
			if len(a.roots) > 1 {
				name += " +" + strconv.Itoa(len(a.roots)-1)
			}
			return name
		},
		Tooltip: func() string {
			if len(a.roots) == 0 {
				return "Open a folder"
			}
			return strings.Join(a.roots, "\n")
		},
		OnClick: a.projectMenu})

	shell.Subscribe(s.Bus, func(e Changed) { a.refreshListings(changedDirs(e.Paths, a.listed)) })
	shell.Subscribe(s.Bus, func(e Rescan) { a.refreshListings([]string{e.Root}) })
	shell.Subscribe(s.Bus, func(e Warning) { s.Toast(e.Message, shell.ToastError) })
	shell.Subscribe(s.Bus, func(e OpenFolderRequest) { a.OpenFolder(e.Path) })
	shell.Subscribe(s.Bus, func(RecentRequest) { a.ShowRecent() })
	shell.Subscribe(s.Bus, func(AddFolderRequest) { a.PickAndAdd() })
	shell.Subscribe(s.Bus, func(e OpenFileRequest) { a.Open(e.Path, e.Line) })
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
	shell.Go(a.s, func() (opened, error) {
		path, err := a.b.PickFolder()
		if err != nil || path == "" {
			return opened{}, err
		}
		root, err := a.b.AddRoot(path)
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
	s.OpenMenu(items)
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
	return a.tree.Layout(gtx, a.s.Theme, a.s.UIShaper)
}

func (p panel) Focus() {} // TODO: focus the tree (tree.Tree.Focus needs a gtx)

// Open shows path in a tab, reading it the first time; line (1-based, 0 for
// none) is scrolled to.
func (a *Area) Open(path string, line int) {
	id := TabID(path)
	if t, ok := a.s.Tab(id); ok {
		a.s.OpenTab(*t)
		if ft, ok := t.Content.(*fileTab); ok && line > 0 {
			ft.ed.ScrollToLine(line - 1)
		}
		return
	}
	shell.Go(a.s, func() (workspace.FileContent, error) { return a.b.ReadFile(path) }, func(fc workspace.FileContent, err error) {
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
			a.s.OpenTab(shell.Tab{ID: id, Kind: TabKind, Title: name, Tip: path, Path: path,
				Status: shell.DisplayPath(a.roots, path), Content: ft})
			a.s.Bus.Publish(EditorOpened{Path: path, Editor: ed})
		} else {
			a.s.ActivateTab(id)
		}
		if t, ok := a.s.Tab(id); ok && line > 0 {
			t.Content.(*fileTab).ed.ScrollToLine(line - 1)
		}
	})
}

// fileTab is an open file.
type fileTab struct {
	a     *Area
	path  string
	ed    *editor.Editor
	saved string // the text on disk, as last read or written
	dirty bool
}

func (t *fileTab) Layout(gtx shell.C) shell.D {
	d := t.ed.Layout(gtx)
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

// Save writes the text with WriteFile.
func (t *fileTab) Save(done func(error)) {
	text := t.ed.Text()
	shell.Go(t.a.s, func() (struct{}, error) { return struct{}{}, t.a.b.WriteFile(t.path, text) }, func(_ struct{}, err error) {
		if err == nil {
			t.saved = text
			t.dirty = t.ed.Text() != text
			t.a.s.SetTabDirty(TabID(t.path), t.dirty)
			t.a.s.Bus.Publish(Saved{Path: t.path, Text: text})
		}
		if done != nil {
			done(err)
		}
	})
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
