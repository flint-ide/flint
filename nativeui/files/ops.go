package files

// File operations started from the Files panel (store/fileOps.ts), its
// context menu (components/sidebar/fileTreeMenu.ts) and keys
// (FileTree.tsx treeKey), the Restricted Mode banner (TrustBanner.tsx,
// store/trust.ts) and the workspace's file count (store/workspace.ts
// refreshFiles). The web UI names new files and renames inline in the
// tree; here a prompt asks, with the same checks (lib/fileTree.ts nameError)
// and the name's stem selected (stemRange).

import (
	"fmt"
	"image"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"gioui.org/io/key"
	"gioui.org/layout"
	"gioui.org/widget"
	"gioui.org/widget/material"

	"flint/internal/agentsession"
	"flint/internal/workspace"
	"flint/nativeui/agents/agentreq"
	"flint/nativeui/hand"
	"flint/nativeui/shell"
	"flint/nativeui/terminals"
	"flint/nativeui/widgets/tree"
)

// FindInFolder is published by the tree menu's "Find in Folder…"; the
// search area serves it (search.FindInFolderRequest). It is mirrored here
// because the search area imports this package: the adapter converts it.
type FindInFolder struct{ Folder string }

// NewKind is what "New File…" / "New Folder…" create.
type NewKind int

const (
	NewFile NewKind = iota
	NewFolder
)

// isWithin reports whether path is base or inside it (lib/fileTree.ts).
func isWithin(base, path string) bool {
	return path == base || strings.HasPrefix(path, strings.TrimSuffix(base, "/")+"/")
}

// topLevel drops the paths inside another of them (lib/fileTree.ts).
func topLevel(paths []string) []string {
	var unique []string
	for _, p := range paths {
		if !slices.Contains(unique, p) {
			unique = append(unique, p)
		}
	}
	var out []string
	for _, p := range unique {
		inside := false
		for _, o := range unique {
			if o != p && isWithin(o, p) {
				inside = true
				break
			}
		}
		if !inside {
			out = append(out, p)
		}
	}
	return out
}

// relativePath is path relative to root ("" for root itself).
func relativePath(root, path string) string {
	if path == root {
		return ""
	}
	if isWithin(root, path) {
		return path[len(strings.TrimSuffix(root, "/"))+1:]
	}
	return path
}

// StemRange is the part of a name selected for renaming: the name without
// its extension, like Finder (lib/fileTree.ts stemRange), in runes.
func StemRange(name string, isDir bool) (from, to int) {
	dot := strings.LastIndex(name, ".")
	if isDir || dot <= 0 {
		return 0, utf8.RuneCountInString(name)
	}
	return 0, utf8.RuneCountInString(name[:dot])
}

// NameError is what is wrong with a new name among its siblings, "" when
// nothing (lib/fileTree.ts nameError); current is the entry's own name when
// renaming (a case-only change is allowed).
func NameError(name string, siblings []string, current string) string {
	n := strings.TrimSpace(name)
	switch {
	case n == "":
		return "A name is required"
	case n == "." || n == "..":
		return `"` + n + `" is not a valid name`
	case strings.Contains(n, "/"):
		return `Names cannot contain "/"`
	}
	lower := strings.ToLower(n)
	for _, s := range siblings {
		if strings.ToLower(s) == lower && s != current && strings.ToLower(current) != lower {
			return `"` + n + `" already exists here`
		}
	}
	return ""
}

// AddRootError is why folder can't be added to the workspace, "" when it
// can (lib/workspaceRoots.ts addRootError).
func AddRootError(roots []string, folder string) string {
	name := filepath.Base
	for _, r := range roots {
		switch {
		case r == folder:
			return name(folder) + " is already in the workspace"
		case isWithin(r, folder):
			return name(folder) + " is inside " + name(r) + ", which is already in the workspace"
		case isWithin(folder, r):
			return name(folder) + " contains " + name(r) + ", which is already in the workspace"
		}
	}
	return ""
}

// siblings are the names listed in dir (as the tree last listed it).
func (a *Area) siblings(dir string) []string {
	var out []string
	for _, e := range a.listed[dir] {
		out = append(out, e.Name)
	}
	return out
}

// StartCreate asks for the name of a new file or folder in dir and creates
// it (fileOps.ts createEntry); a new file opens.
func (a *Area) StartCreate(dir string, kind NewKind) {
	if dir == "" {
		a.s.Toast("Open a folder first", shell.ToastInfo)
		return
	}
	if shell.RootOf(a.roots, dir) == "" && len(a.roots) > 0 {
		dir = a.roots[0] // a folder outside the workspace: the first folder
	}
	title, ph := "New File", "File name"
	if kind == NewFolder {
		title, ph = "New Folder", "Folder name"
	}
	sib := a.siblings(dir)
	if _, listed := a.listed[dir]; !listed {
		if entries, err := a.b.ListDir(dir); err == nil { // one directory read
			for _, e := range entries {
				sib = append(sib, e.Name)
			}
		}
	}
	a.s.Prompt(shell.PromptOptions{Title: title, Message: "In " + shell.DisplayPath(a.roots, dir), Placeholder: ph, OKLabel: "Create",
		Validate: func(v string) string { return NameError(v, sib, "") },
		Done: func(name string, ok bool) {
			if ok {
				a.CreateEntry(dir, name, kind)
			}
		}})
}

// CreateEntry creates a file (opened) or folder in dir.
func (a *Area) CreateEntry(dir, name string, kind NewKind) {
	name = strings.TrimSpace(name)
	shell.Go(a.s, func() (string, error) {
		if kind == NewFile {
			return a.b.CreateFile(dir, name)
		}
		return a.b.CreateFolder(dir, name)
	}, func(path string, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.refreshListings([]string{dir})
		a.selectPath(path)
		if kind == NewFile {
			a.Open(path, 0)
		}
	})
}

// StartRename asks for the new name of path (not a workspace folder).
func (a *Area) StartRename(path string, isDir bool) {
	if slices.Contains(a.roots, path) {
		return
	}
	name := filepath.Base(path)
	from, to := StemRange(name, isDir)
	sib := a.siblings(filepath.Dir(path))
	a.s.Prompt(shell.PromptOptions{Title: "Rename", Placeholder: "Name", Value: name, SelectFrom: from, SelectTo: to, OKLabel: "Rename",
		Validate: func(v string) string {
			if v == name {
				return ""
			}
			return NameError(v, sib, name)
		},
		Done: func(v string, ok bool) {
			if ok && v != name {
				a.RenameEntry(path, v)
			}
		}})
}

// RenameEntry renames path. Unsaved edits in its tabs are saved first, then
// those tabs follow the new path (fileOps.ts renameEntry).
func (a *Area) RenameEntry(path, newName string) {
	var dirty []*fileTab
	for _, ft := range a.tabsUnder(path) {
		if ft.dirty {
			dirty = append(dirty, ft)
		}
	}
	a.saveAll(dirty, func(err error) {
		if err != nil {
			a.s.Toast("Not renamed: "+err.Error(), shell.ToastError)
			return
		}
		shell.Go(a.s, func() (string, error) { return a.b.RenamePath(path, strings.TrimSpace(newName)) }, func(to string, err error) {
			if err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			if to == path {
				return
			}
			for _, ft := range a.tabsUnder(path) {
				active := a.s.ActiveTab() == TabID(ft.path)
				newPath := to + ft.path[len(path):]
				a.s.CloseTab(TabID(ft.path))
				if active {
					a.Open(newPath, 0)
				} else {
					a.openBackground(newPath)
				}
			}
			a.refreshListings([]string{filepath.Dir(path)})
			a.selectPath(to)
		})
	})
}

// saveAll saves tabs one after the other; done gets the first error.
func (a *Area) saveAll(tabs []*fileTab, done func(error)) {
	if len(tabs) == 0 {
		done(nil)
		return
	}
	tabs[0].Save(func(err error) {
		if err != nil {
			done(err)
			return
		}
		a.saveAll(tabs[1:], done)
	})
}

// tabsUnder are the open file tabs of path or files inside it.
func (a *Area) tabsUnder(path string) []*fileTab {
	var out []*fileTab
	for _, t := range a.s.TabsOfKind(TabKind) {
		if ft, ok := t.Content.(*fileTab); ok && isWithin(path, ft.path) {
			out = append(out, ft)
		}
	}
	return out
}

// closePaths closes the tabs of paths and of files inside them, without
// asking (useEditor closePaths).
func (a *Area) closePaths(paths []string) {
	for _, p := range paths {
		for _, ft := range a.tabsUnder(p) {
			a.s.CloseTab(TabID(ft.path))
		}
	}
}

// TrashEntries asks, then moves paths (not workspace folders) to the Trash
// and closes their tabs (fileOps.ts trashEntries).
func (a *Area) TrashEntries(paths []string) {
	paths = slices.DeleteFunc(slices.Clone(paths), func(p string) bool { return slices.Contains(a.roots, p) })
	top := topLevel(paths)
	if len(top) == 0 {
		return
	}
	dirty := false
	for _, p := range top {
		for _, ft := range a.tabsUnder(p) {
			dirty = dirty || ft.dirty
		}
	}
	what := fmt.Sprintf("%d items", len(top))
	if len(top) == 1 {
		what = `"` + filepath.Base(top[0]) + `"`
	}
	extra := ""
	if dirty {
		extra = " Unsaved changes in open tabs will be lost."
	}
	a.s.Confirm("Move "+what+" to the Trash?"+extra, "Move to Trash", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() ([]string, error) { return a.b.TrashPaths(top) }, func(moved []string, err error) {
			a.closePaths(moved)
			var dirs []string
			for _, p := range append(slices.Clone(moved), top...) {
				dirs = append(dirs, filepath.Dir(p))
			}
			a.refreshListings(dirs)
			switch {
			case err != nil:
				a.s.Toast(err.Error(), shell.ToastError)
				a.reloadTree() // some may have moved before the failure
			case len(moved) == 1:
				a.s.Toast("Moved "+filepath.Base(moved[0])+" to the Trash", shell.ToastInfo)
			default:
				a.s.Toast(fmt.Sprintf("Moved %d items to the Trash", len(moved)), shell.ToastInfo)
			}
		})
	})
}

// CopyPaths copies paths, absolute or relative to their workspace folder.
func (a *Area) CopyPaths(paths []string, relative bool) {
	lines := make([]string, len(paths))
	for i, p := range paths {
		lines[i] = p
		if relative {
			if lines[i] = relativePath(shell.RootOf(a.roots, p), p); lines[i] == "" {
				lines[i] = "."
			}
		}
	}
	text := strings.Join(lines, "\n")
	a.s.CopyText(text)
	if len(paths) == 1 {
		a.s.Toast("Copied "+text, shell.ToastInfo)
	} else {
		a.s.Toast(fmt.Sprintf("Copied %d paths", len(paths)), shell.ToastInfo)
	}
}

// Reveal shows path in the file manager.
func (a *Area) Reveal(path string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RevealInFinder(path) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
		}
	})
}

// RemoveFromWorkspace asks, then detaches an attached folder: its tabs
// close, nothing is deleted (fileOps.ts removeFromWorkspace).
func (a *Area) RemoveFromWorkspace(root string) {
	if len(a.roots) == 0 || root == a.roots[0] || !slices.Contains(a.roots, root) {
		return
	}
	msg := "Remove " + filepath.Base(root) + " from the workspace? Its open files are closed; nothing is deleted from disk."
	a.s.Confirm(msg, "Remove", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.RemoveRoot(root) }, func(_ struct{}, err error) {
			if err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			a.closePaths([]string{root})
			trusted := map[string]bool{}
			for r, t := range a.s.Workspace().Trusted {
				if r != root {
					trusted[r] = t
				}
			}
			a.setRoots(slices.DeleteFunc(slices.Clone(a.roots), func(r string) bool { return r == root }), trusted)
		})
	})
}

// fileManagerName is lib/platform.ts fileManagerName.
func (a *Area) fileManagerName() string {
	if a.s.Mac {
		return "Finder"
	}
	return "File Manager"
}

// menuTarget is a row the tree menu acts on.
type menuTarget struct {
	path  string
	isDir bool
}

// treeMenu is fileTreeMenu.ts for the targets (none: the workspace menu).
// Other areas' entries (run, git, workflows) come from their TreeMenu
// groups.
func (a *Area) treeMenu(targets []menuTarget) []shell.MenuItem {
	addProject := shell.MenuItem{Label: "Add Folder to Workspace…", Keys: "Mod+Shift+O", Run: a.PickAndAdd}
	if len(targets) == 0 {
		return []shell.MenuItem{addProject}
	}
	paths := make([]string, len(targets))
	for i, t := range targets {
		paths[i] = t.path
	}
	var single *menuTarget
	if len(targets) == 1 {
		single = &targets[0]
	}
	isRoot := single != nil && slices.Contains(a.roots, single.path)
	folder := a.roots[0]
	if single != nil {
		folder = single.path
		if !single.isDir {
			folder = filepath.Dir(single.path)
		}
	}
	root := shell.RootOf(a.roots, folder)
	if root == "" {
		root = a.roots[0]
	}
	items := []shell.MenuItem{
		{Label: "New File…", Run: func() { a.StartCreate(folder, NewFile) }},
		{Label: "New Folder…", Run: func() { a.StartCreate(folder, NewFolder) }},
		{Separator: true},
	}
	if !isRoot {
		rename := func() {}
		if single != nil {
			t := *single
			rename = func() { a.StartRename(t.path, t.isDir) }
		}
		items = append(items,
			shell.MenuItem{Label: "Rename…", Keys: "F2", Disabled: single == nil, Run: rename},
			shell.MenuItem{Label: "Move to Trash", Keys: "Mod+Backspace", Run: func() { a.TrashEntries(paths) }},
			shell.MenuItem{Separator: true},
		)
	}
	copyLabel := "Copy Path"
	if len(targets) > 1 {
		copyLabel = fmt.Sprintf("Copy %d Paths", len(targets))
	}
	items = append(items,
		shell.MenuItem{Label: copyLabel, Run: func() { a.CopyPaths(paths, false) }},
		shell.MenuItem{Label: "Copy Relative Path", Run: func() { a.CopyPaths(paths, true) }},
		shell.MenuItem{Separator: true},
	)
	if single != nil {
		p, short := single.path, filepath.Base(folder)
		items = append(items,
			shell.MenuItem{Label: "Reveal in " + a.fileManagerName(), Run: func() { a.Reveal(p) }},
			shell.MenuItem{Label: "Open in Terminal", Hint: short, Run: func() {
				a.s.Bus.Publish(terminals.NewRequest{Cwd: folder, Project: root})
			}},
			shell.MenuItem{Label: "Find in Folder…", Hint: short, Run: func() { a.s.Bus.Publish(FindInFolder{Folder: folder}) }},
			shell.MenuItem{Separator: true},
		)
	}
	items = append(items, shell.MenuItem{Label: "Add to Agent Chat", Run: func() {
		atts := make([]agentsession.Attachment, len(paths))
		for i, p := range paths {
			atts[i] = agentsession.Attachment{Path: p}
		}
		a.s.Bus.Publish(agentreq.AskRequest{Attachments: atts})
	}})
	tts := make([]TreeTarget, len(targets))
	for i, t := range targets {
		tts[i] = TreeTarget{Path: t.path, IsDir: t.isDir}
	}
	for _, g := range a.treeMenus {
		if more := g.Items(slices.Clone(tts)); len(more) > 0 {
			items = append(append(items, shell.MenuItem{Separator: true}), more...)
		}
	}
	if isRoot {
		items = append(items, shell.MenuItem{Separator: true}, addProject)
		if single.path != a.roots[0] {
			r := single.path
			items = append(items, shell.MenuItem{Label: "Remove from Workspace", Run: func() { a.RemoveFromWorkspace(r) }})
		}
	}
	return tidySeparators(items)
}

// tidySeparators drops separators at either end and next to another one.
func tidySeparators(items []shell.MenuItem) []shell.MenuItem {
	out := items[:0:0]
	for _, it := range items {
		if it.Separator && (len(out) == 0 || out[len(out)-1].Separator) {
			continue
		}
		out = append(out, it)
	}
	for len(out) > 0 && out[len(out)-1].Separator {
		out = out[:len(out)-1]
	}
	return out
}

// treeMenuAt opens the menu for tree row i (-1: the empty space: the
// folder itself, or the workspace when there are several).
func (a *Area) treeMenuAt(i int) {
	var targets []menuTarget
	if i >= 0 && a.tree.Model != nil && i < a.tree.Model.Len() {
		if n, ok := a.tree.Model.Row(i).Node.(fileNode); ok {
			targets = []menuTarget{{n.e.Path, n.e.IsDir}}
		}
	} else if len(a.roots) == 1 {
		targets = []menuTarget{{a.roots[0], true}}
	}
	if len(a.roots) == 0 {
		return
	}
	a.s.OpenMenu(a.treeMenu(targets))
}

// selectedEntry is the tree's selected row's entry.
func (a *Area) selectedEntry() (workspace.Entry, bool) {
	if a.tree.Model == nil {
		return workspace.Entry{}, false
	}
	i := a.tree.Model.Selected()
	if i < 0 || i >= a.tree.Model.Len() {
		return workspace.Entry{}, false
	}
	n, ok := a.tree.Model.Row(i).Node.(fileNode)
	return n.e, ok
}

// treeKey is FileTree.tsx treeKey's keys beyond moving: F2 renames, Delete
// or Mod+Backspace trashes (Enter opens here, as the tree widget does).
func (a *Area) treeKey(e key.Event) {
	ent, ok := a.selectedEntry()
	if !ok {
		return
	}
	switch {
	case e.Name == key.NameF2:
		a.StartRename(ent.Path, ent.IsDir)
	case e.Name == key.NameDeleteForward,
		e.Name == key.NameDeleteBackward && e.Modifiers.Contain(key.ModShortcut):
		a.TrashEntries([]string{ent.Path})
	}
}

// selectPath selects the row of path in the tree, when it is listed.
func (a *Area) selectPath(path string) {
	a.pendingSelect = path
	a.applyPendingSelect()
}

func (a *Area) applyPendingSelect() {
	if a.pendingSelect == "" || a.tree.Model == nil {
		return
	}
	for i := range a.tree.Model.Len() {
		if n, ok := a.tree.Model.Row(i).Node.(fileNode); ok && n.e.Path == a.pendingSelect {
			a.tree.Model.Select(i)
			a.pendingSelect = ""
			return
		}
	}
}

// reloadTree lists every folder again (project.reloadTree, Refresh).
func (a *Area) reloadTree() { a.setRoots(a.roots, nil) }

// ---- the file count ----

// refreshFiles counts the workspace's files (IndexFiles per folder), one
// listing at a time: requests meanwhile collapse into one re-run.
func (a *Area) refreshFiles() {
	if a.counting {
		a.recount = true
		return
	}
	roots := slices.Clone(a.roots)
	if len(roots) == 0 {
		a.fileCount = 0
		return
	}
	a.counting = true
	shell.Go(a.s, func() (int, error) {
		total := 0
		for _, r := range roots {
			n, err := a.b.IndexFiles(r)
			if err != nil {
				return 0, err
			}
			total += n
		}
		return total, nil
	}, func(n int, err error) {
		a.counting = false
		switch {
		case err != nil:
			a.s.Toast(err.Error(), shell.ToastError)
		case slices.Equal(roots, a.roots):
			a.fileCount = n
		}
		if a.recount || !slices.Equal(roots, a.roots) {
			a.recount = false
			a.refreshFiles()
		}
	})
}

// FileCount is the number of files in the workspace's folders.
func (a *Area) FileCount() int { return a.fileCount }

// formatCount is toLocaleString for a count ("12,345").
func formatCount(n int) string {
	s := fmt.Sprint(n)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

// ---- Restricted Mode ----

// restricted is the first folder the banner tells about (TrustBanner.tsx).
func (a *Area) restricted() string {
	ws := a.s.Workspace()
	for _, r := range a.roots {
		if t, known := ws.Trusted[r]; known && !t && !a.dismissed[r] {
			return r
		}
	}
	return ""
}

// TrustFolder trusts root (store/trust.ts trustFolder): the workspace's
// Trusted follows, so the first terminal starts.
func (a *Area) TrustFolder(root string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.TrustFolder(root) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		ws := a.s.Workspace()
		trusted := map[string]bool{}
		for r, t := range ws.Trusted {
			trusted[r] = t
		}
		trusted[root] = true
		a.s.SetWorkspace(shell.Workspace{Roots: ws.Roots, Trusted: trusted})
	})
}

type trustBanner struct {
	trust, hide widget.Clickable
}

func (a *Area) layoutTrustBanner(gtx shell.C) shell.D {
	root := a.restricted()
	if root == "" {
		return shell.D{}
	}
	b := &a.banner
	if b.trust.Clicked(gtx) {
		a.TrustFolder(root)
	}
	if b.hide.Clicked(gtx) {
		a.dismissed[root] = true
		a.s.Invalidate()
	}
	s := a.s
	rec := shell.Record(gtx, func(gtx shell.C) shell.D {
		gtx.Constraints.Min.X = gtx.Constraints.Max.X
		return layout.Inset{Top: 6, Bottom: 6, Left: 12, Right: 8}.Layout(gtx, func(gtx shell.C) shell.D {
			return layout.Flex{Alignment: layout.Middle}.Layout(gtx,
				layout.Flexed(1, func(gtx shell.C) shell.D {
					l := material.Body2(s.Mat, "Restricted Mode in "+shell.DisplayPath(a.roots, root)+
						": Flint doesn't run this folder's code on its own — no automatic terminal, no Rust or Python language servers, and agents ignore the folder's hooks and settings. Trust it only if you trust its authors.")
					l.Color = s.Color("--fg")
					return l.Layout(gtx)
				}),
				layout.Rigid(func(gtx shell.C) shell.D {
					btn := material.Button(s.Mat, &b.trust, "Trust Folder")
					btn.Background, btn.Color = s.Color("--accent"), s.Color("--accent-fg")
					btn.Inset = layout.Inset{Top: 4, Bottom: 4, Left: 10, Right: 10}
					return layout.Inset{Left: 10}.Layout(gtx, func(gtx shell.C) shell.D { return hand.Over(gtx, btn.Layout) })
				}),
				layout.Rigid(func(gtx shell.C) shell.D {
					if b.hide.Hovered() {
						s.Tooltip("Hide for now (the folder stays restricted)")
					}
					return layout.Inset{Left: 6}.Layout(gtx, func(gtx shell.C) shell.D {
						return b.hide.Layout(gtx, func(gtx shell.C) shell.D {
							return s.DrawIcon(gtx, "close", 16, "--fg-muted")
						})
					})
				}),
			)
		})
	})
	size := rec.Dims.Size
	shell.Fill(gtx, s.Color("--bg-raised"), image.Rectangle{Max: size})
	shell.Fill(gtx, s.Color("--warn"), image.Rect(0, 0, gtx.Dp(3), size.Y))
	shell.Fill(gtx, s.Color("--border"), image.Rect(0, size.Y-1, size.X, size.Y))
	rec.Call.Add(gtx.Ops)
	return rec.Dims
}

var _ = tree.Node(fileNode{})
