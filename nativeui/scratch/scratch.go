// Package scratch is the scratches area of Flint's native window
// (docs/design/native-ui.md): the Scratchpads side panel, scratchpad tabs
// (notes and SQL consoles kept outside any project, saved as you type) and
// scratch files of any type, edited in file tabs and saved once typing
// pauses. It ports the web UI's store/scratch.ts,
// components/sidebar/ScratchPanel.tsx, components/editor/ScratchView.tsx,
// lib/scratchTypes.ts, the scratch rows of the tab bar's "+" menu
// (EditorArea.tsx) and the scratch part of store/quit.ts.
//
// An SQL scratchpad is plain SQL text here, as in the web UI with the
// database feature off: its connection and database pickers and results
// belong to the database area, which isn't in the native window yet.
package scratch

import (
	"slices"
	"strings"
	"time"

	"gioui.org/layout"

	"flint/internal/scratch"
	"flint/nativeui/files"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// Backend is what the area calls: ScratchAPI's methods (SetConnection is
// the database area's). Every call is made off the UI goroutine, except the
// saves of Flush.
type Backend interface {
	List() []scratch.Scratch
	Create(name, kind, connID, database string) (scratch.Scratch, error)
	Content(id string) (string, error)
	Save(id, content string) error
	Rename(id, name string) error
	Delete(id string) error
	Files() ([]scratch.File, error)
	CreateFile(name, content string) (scratch.File, error)
	RenameFile(path, name string) (scratch.File, error)
	DeleteFile(path string) error
}

const (
	// TabKind is the kind of scratchpad tabs ("scratch:<id>").
	TabKind = "scratch"
	// PanelID is the side panel's id.
	PanelID = "scratch"
	// AutosaveDelay: a scratchpad saves once typing pauses this long
	// (ScratchView.tsx AUTOSAVE_MS).
	AutosaveDelay = 600 * time.Millisecond
	// FileAutosaveDelay is the same for scratch files in file tabs
	// (store/scratch.ts SCRATCH_SAVE_DELAY_MS).
	FileAutosaveDelay = 800 * time.Millisecond
)

// TabID is the id of a scratchpad's tab.
func TabID(id string) string { return "scratch:" + id }

type (
	// C is Gio's layout context.
	C = layout.Context
	// D is Gio's layout dimensions.
	D = layout.Dimensions
)

// Area is the scratches area.
type Area struct {
	s   *shell.Shell
	b   Backend
	kit *controls.Kit
	p   *panel

	items []scratch.Scratch // scratchpads, most recently edited first
	files []scratch.File    // scratch files, newest first

	fileTimers map[string]*time.Timer // pending autosaves of scratch file tabs
}

// Install registers the panel, the scratchpad tab kind, the "+" menu's
// scratch rows and the autosave of scratch files. Call Start once the
// window is up.
func Install(s *shell.Shell, b Backend) *Area {
	a := &Area{s: s, b: b, kit: controls.NewKit(s.Theme, s.UIShaper), fileTimers: map[string]*time.Timer{}}
	a.p = newPanel(a)
	must(s.RegisterTabKind(shell.TabKind{ID: TabKind, Icon: "pencil"}))
	must(s.AddPanel(shell.SidePanel{ID: PanelID, Title: "Scratchpads", Icon: "pencil", Order: 60, Content: a.p,
		Command: &shell.PanelCommand{ID: "view.scratchpads", Keywords: "notes sql consoles"}}))
	s.AddNewTabItems(15, a.newTabItems)
	shell.Subscribe(s.Bus, func(e files.Edited) { a.fileEdited(e.Path) })
	shell.Subscribe(s.Bus, func(e files.Saved) {
		if a.isFile(e.Path) {
			a.reloadFiles()
		}
	})
	shell.Subscribe(s.Bus, func(e files.EditorClosed) { a.stopFileTimer(e.Path) })
	a.publishSession()
	return a
}

func must[T any](_ T, err error) {
	if err != nil {
		panic("scratch: " + err.Error())
	}
}

// Start loads the scratchpads and scratch files (useScratch.load at start).
func (a *Area) Start() { a.Load() }

// Items are the scratchpads; Files the scratch files.
func (a *Area) Items() []scratch.Scratch { return slices.Clone(a.items) }

// Files are the scratch files, newest first.
func (a *Area) Files() []scratch.File { return slices.Clone(a.files) }

type loaded struct {
	items []scratch.Scratch
	files []scratch.File
}

// Load lists the scratchpads and scratch files again.
func (a *Area) Load() {
	shell.Go(a.s, func() (loaded, error) {
		fs, err := a.b.Files()
		return loaded{a.b.List(), fs}, err
	}, func(l loaded, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.items, a.files = l.items, l.files
	})
}

func (a *Area) reloadFiles() {
	shell.Go(a.s, a.b.Files, func(fs []scratch.File, err error) {
		if err == nil {
			a.files = fs
		}
	})
}

func (a *Area) isFile(path string) bool {
	return slices.ContainsFunc(a.files, func(f scratch.File) bool { return f.Path == path })
}

// Template is a file type's starting content, with the platform's keys.
func (a *Area) Template(t FileType) string {
	return strings.ReplaceAll(t.Template, modEnter, a.s.FormatKeys("Mod+Enter"))
}

// CreateFile writes a new scratch file of a type and opens it at the type's
// line (createScratchFile).
func (a *Area) CreateFile(typeID string) {
	t, ok := FileTypeByID(typeID)
	if !ok {
		return
	}
	content := a.Template(t)
	shell.Go(a.s, func() (scratch.File, error) { return a.b.CreateFile(t.FileName, content) }, func(f scratch.File, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.files = append([]scratch.File{f}, slices.DeleteFunc(a.files, func(x scratch.File) bool { return x.Path == f.Path })...)
		a.s.Bus.Publish(files.OpenFileRequest{Path: f.Path, Line: t.Line})
	})
}

// Create adds a scratchpad of a kind ("sql", "markdown", "text") and opens
// it (useScratch.create).
func (a *Area) Create(kind string) {
	shell.Go(a.s, func() (scratch.Scratch, error) { return a.b.Create("", kind, "", "") }, func(sc scratch.Scratch, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		a.items = append([]scratch.Scratch{sc}, a.items...)
		a.Open(sc)
	})
}

// Open shows a scratchpad in its tab (openScratch).
func (a *Area) Open(sc scratch.Scratch) {
	id := TabID(sc.ID)
	if t, ok := a.s.Tab(id); ok {
		a.s.OpenTab(*t)
		return
	}
	a.s.OpenTab(shell.Tab{ID: id, Kind: TabKind, Title: sc.Name, Content: newPad(a, sc)})
}

// Rename renames a scratchpad; its tab follows.
func (a *Area) Rename(id, name string) {
	shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Rename(id, name) }, func(_ struct{}, err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		for i := range a.items {
			if a.items[i].ID == id {
				a.items[i].Name = name
			}
		}
		a.s.SetTabTitle(TabID(id), name)
	})
}

// Remove asks, then deletes a scratchpad and closes its tab.
func (a *Area) Remove(sc scratch.Scratch) {
	a.s.Confirm(`Delete scratchpad "`+sc.Name+`"?`, "Delete", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.Delete(sc.ID) }, func(_ struct{}, err error) {
			if err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			if t, ok := a.s.Tab(TabID(sc.ID)); ok {
				t.Content.(*pad).dirty = false // deleted: nothing to flush
				a.s.CloseTab(t.ID)
			}
			a.items = slices.DeleteFunc(a.items, func(x scratch.Scratch) bool { return x.ID == sc.ID })
		})
	})
}

// RenameFile renames a scratch file (saved first when its tab has edits);
// an open tab is reopened at the new path (renameScratchFile).
func (a *Area) RenameFile(path, name string) {
	rename := func() {
		shell.Go(a.s, func() (scratch.File, error) { return a.b.RenameFile(path, name) }, func(f scratch.File, err error) {
			if err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			if f.Path != path {
				if _, open := a.s.Tab(files.TabID(path)); open {
					a.s.CloseTab(files.TabID(path))
					a.s.Bus.Publish(files.OpenFileRequest{Path: f.Path})
				}
			}
			a.reloadFiles()
		})
	}
	t, ok := a.s.Tab(files.TabID(path))
	sv, saver := shell.Saver(nil), false
	if ok {
		sv, saver = t.Content.(shell.Saver)
	}
	if !ok || !t.Dirty || !saver {
		rename()
		return
	}
	sv.Save(func(err error) {
		if err != nil {
			a.s.Toast(err.Error(), shell.ToastError)
			return
		}
		rename()
	})
}

// DeleteFile asks, then deletes a scratch file and closes its tab
// (deleteScratchFile).
func (a *Area) DeleteFile(f scratch.File) {
	a.s.Confirm(`Delete scratch file "`+f.Name+`"?`, "Delete", func(ok bool) {
		if !ok {
			return
		}
		shell.Go(a.s, func() (struct{}, error) { return struct{}{}, a.b.DeleteFile(f.Path) }, func(_ struct{}, err error) {
			if err != nil {
				a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			a.stopFileTimer(f.Path)
			a.s.CloseTab(files.TabID(f.Path))
			a.reloadFiles()
		})
	})
}

// fileEdited saves a scratch file's tab once typing pauses
// (subscribeScratchAutosave).
func (a *Area) fileEdited(path string) {
	if !a.isFile(path) {
		return
	}
	a.stopFileTimer(path)
	a.fileTimers[path] = time.AfterFunc(FileAutosaveDelay, func() {
		a.s.Post(func() {
			delete(a.fileTimers, path)
			t, ok := a.s.Tab(files.TabID(path))
			if !ok || !t.Dirty {
				return
			}
			if sv, ok := t.Content.(shell.Saver); ok {
				sv.Save(func(err error) {
					if err != nil {
						a.s.Toast("Save failed: "+err.Error(), shell.ToastError)
					}
				})
			}
		})
	})
}

func (a *Area) stopFileTimer(path string) {
	if t := a.fileTimers[path]; t != nil {
		t.Stop()
		delete(a.fileTimers, path)
	}
}

// Flush saves every scratchpad with unsaved edits, at once and on the
// calling goroutine (store/quit.ts: scratchpads are saved before Flint
// quits, without asking). Call it on the UI goroutine when quitting: the
// writes are small local files, and quitting must not outrun them.
func (a *Area) Flush() {
	for _, t := range a.s.TabsOfKind(TabKind) {
		if p, ok := t.Content.(*pad); ok {
			p.flushNow()
		}
	}
}

// newTabItems are the "+" menu's scratch rows (EditorArea.tsx). The SQL
// console is offered there only with the database feature on, which the
// native window doesn't have yet.
func (a *Area) newTabItems() []shell.MenuItem {
	return []shell.MenuItem{
		{Section: true, Label: "Scratch"},
		{Label: "HTTP Request", Run: func() { a.CreateFile("http") }},
		{Label: "Text scratch", Run: func() { a.Create("text") }},
		{Label: "Markdown note", Run: func() { a.Create("markdown") }},
		{Label: "Scratch File…", Hint: "JSON, Go, YAML, …", Run: a.OpenFilePicker},
	}
}

// OpenFilePicker shows the panel with its "+" menu open
// (openScratchFilePicker).
func (a *Area) OpenFilePicker() {
	a.s.FocusPanel(PanelID)
	a.p.menu.Open()
	a.s.Invalidate()
}
