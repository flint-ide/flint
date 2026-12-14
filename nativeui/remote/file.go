package remote

import (
	"strings"

	"gioui.org/layout"

	"flint/nativeui/editor"
	"flint/nativeui/editor/syntax"
	"flint/nativeui/shell"
	"flint/nativeui/widgets/controls"
)

// A file of a remote workspace's folder (RemoteFileView.tsx): the editor
// with the base of a local file (theme, find, language by file name), read
// once the link is up, saved with the version it is based on, and a bar
// when the machine's copy changed, went away or can no longer be edited.

// FileTabID is a remote file's tab ("remote-file:<uri>", remoteFileTabId).
func FileTabID(uri string) string { return FileKind + ":" + uri }

type barKind uint8

const (
	barNone barKind = iota
	barChanged
	barGone
	barUnavailable
)

type fileTab struct {
	a     *Area
	u     *ui
	t     Target
	path  string
	id    string
	title string

	ed      *editor.Editor
	file    *File // what was read: size, binary, read-only
	err     string
	loading bool
	line    int // to reveal once loaded (1-based)
	crlf    bool

	saved string // the text the buffer is based on (\n line ends)
	base  string // its version
	dirty bool
	bar   barKind
	over  string // the machine's version for Overwrite

	saving bool
	queued *string // a save asked for while one runs: its Overwrite version

	code *lspDoc // the document on the machine's language server
}

// OpenFile opens (or shows) a remote file; line (1-based, 0 for none) is
// revealed (openRemoteFile).
func (a *Area) OpenFile(addr Address, line int) { a.openFile(addr, line, false) }

// openFile opens a remote file; in the background when asked (a session
// restore).
func (a *Area) openFile(addr Address, line int, background bool) {
	uri := URI(addr)
	if uri == "" {
		return
	}
	id := FileTabID(uri)
	if t, ok := a.s.Tab(id); ok {
		if !background {
			a.s.ActivateTab(id)
		}
		if ft, ok := t.Content.(*fileTab); ok && line > 0 {
			ft.reveal(line)
		}
		return
	}
	name := AddressName(addr)
	f := &fileTab{a: a, u: newUI(a.s), t: Target{addr.Machine, addr.Folder}, path: addr.Path, id: id, title: name, line: line}
	tab := shell.Tab{ID: id, Kind: FileKind, Title: name, Tip: a.MachineName(addr.Machine) + " ▸ " + addr.Folder + "/" + addr.Path,
		Status: a.MachineName(addr.Machine) + " ▸ " + addr.Path, Content: f}
	if background {
		a.s.AddTab(tab)
	} else {
		a.s.OpenTab(tab)
	}
	a.s.SetTabBadge(id, MachineBadge(a.MachineName(addr.Machine)), "")
	if !background {
		a.followActive(id)
	}
	f.linkUp()
}

func (f *fileTab) machineName() string { return f.a.MachineName(f.t.Machine) }

func (f *fileTab) connected() bool { return ActionsEnabled(f.a.Link(f.t.Machine)) }

func (f *fileTab) known() bool { _, ok := f.a.machine(f.t.Machine); return ok }

func (f *fileTab) reveal(line int) {
	if f.ed != nil {
		f.ed.ScrollToLine(line - 1)
		return
	}
	f.line = line
}

// linkUp reads the file once the link is up (a restored tab waits for Connect).
func (f *fileTab) linkUp() {
	if f.file == nil && !f.loading && f.connected() {
		f.load()
		return
	}
	f.syncLSP()
}

func (f *fileTab) load() {
	f.loading = true
	b, t, p := f.a.b, f.t, f.path
	shell.Go(f.a.s, func() (File, error) { return b.ReadFile(t.Machine, t.Folder, p) }, func(file File, err error) {
		f.loading = false
		if err != nil {
			f.err = err.Error()
			return
		}
		f.err = ""
		f.setFile(file)
	})
}

func (f *fileTab) setFile(file File) {
	f.file = &file
	f.crlf = strings.Contains(file.Content, "\r\n")
	text := strings.ReplaceAll(file.Content, "\r\n", "\n")
	f.saved, f.base = text, file.Version
	f.closeLSP()
	if file.Binary {
		if f.ed != nil {
			f.editorGone()
		}
		f.ed = nil
		return
	}
	s := f.a.s
	f.ed = editor.New(editor.Config{Theme: s.Theme, Face: s.MonoFace, Shaper: s.MonoShaper, Glyphs: s.Glyphs, Highlighter: syntax.ForFile(f.title)})
	f.ed.ReadOnly = file.ReadOnly
	f.ed.SetText(text)
	f.ed.Changed()
	f.setDirty(false)
	if f.line > 0 {
		f.ed.ScrollToLine(f.line - 1)
		f.line = 0
	}
	f.editorMade()
	f.syncLSP()
}

func (f *fileTab) setDirty(d bool) {
	f.dirty = d
	f.a.s.SetTabDirty(f.id, d)
}

// applyText replaces the buffer with text from the machine.
func (f *fileTab) applyText(text string) {
	f.ed.SetText(strings.ReplaceAll(text, "\r\n", "\n"))
	f.ed.Changed()
}

// Save writes the buffer with the version it is based on (Saver).
// Format on save runs first (tidyBeforeSave).
func (f *fileTab) Save(done func(error)) {
	if f.ed == nil || f.file == nil || f.file.ReadOnly || f.file.Binary {
		f.save("", done)
		return
	}
	f.tidyBeforeSave(func() { f.save("", done) })
}

// save chains writes so two cannot land out of order; over is the
// machine's version when the user chose Overwrite.
func (f *fileTab) save(over string, done func(error)) {
	if f.ed == nil || f.file == nil || f.file.ReadOnly || f.file.Binary {
		if done != nil {
			done(nil)
		}
		return
	}
	if f.saving {
		f.queued = &over
		if done != nil {
			done(nil)
		}
		return
	}
	f.saving = true
	text := f.ed.Text()
	out := text
	if f.crlf {
		out = strings.ReplaceAll(text, "\n", "\r\n")
	}
	expect := f.base
	if over != "" {
		expect = over
	}
	b, t, p := f.a.b, f.t, f.path
	name := f.machineName()
	shell.Go(f.a.s, func() (string, error) { return b.WriteFile(t.Machine, t.Folder, p, out, expect) }, func(version string, err error) {
		f.saving = false
		if err != nil {
			o := SaveOutcomeOf(err.Error())
			if o.Kind == SaveConflict {
				f.bar, f.over = barChanged, o.Text
			}
			f.a.s.Toast(SaveFailure(o, name), shell.ToastError)
		} else {
			f.lspSaved()
			f.saved, f.base, f.bar = text, version, barNone
			if f.ed.Text() == text {
				f.setDirty(false)
			}
			f.a.refreshChangesIfShown(f.t)
		}
		if done != nil {
			done(nil) // the tab says what went wrong itself
		}
		if q := f.queued; q != nil {
			f.queued = nil
			f.save(*q, nil)
		}
	})
}

// SetActive: the tab asks the machine for the file's version when it
// becomes active (check).
func (f *fileTab) SetActive(active bool) {
	if active {
		f.check()
	}
}

// check: a clean buffer is reloaded in place, a dirty one gets the bar.
func (f *fileTab) check() {
	if f.ed == nil || f.file == nil || f.file.Binary || f.file.ReadOnly || f.base == "" {
		return
	}
	b, t, p := f.a.b, f.t, f.path
	type result struct {
		r    Reported
		skip bool
	}
	shell.Go(f.a.s, func() (result, error) {
		st, err := b.StatFile(t.Machine, t.Folder, p)
		if err != nil {
			if IsNotConnected(err.Error()) || !strings.Contains(err.Error(), "no such file") {
				return result{skip: true}, nil // keeps the buffer and the bar as they are
			}
			return result{r: Reported{Missing: true}}, nil
		}
		return result{r: ReportedFromStat(st)}, nil
	}, func(res result, _ error) {
		if res.skip || f.ed == nil {
			return
		}
		dirty := f.ed.Text() != f.saved
		switch ConflictDecision(f.base, res.r, dirty) {
		case ConflictSame:
			f.bar = barNone
		case ConflictGone:
			f.bar = barGone
		case ConflictUnavailable:
			f.bar = barUnavailable
		case ConflictAsk:
			f.bar, f.over = barChanged, res.r.Version
		case ConflictReload:
			shell.Go(f.a.s, func() (File, error) { return b.ReadFile(t.Machine, t.Folder, p) }, func(fresh File, err error) {
				if err != nil || fresh.Binary || fresh.ReadOnly || f.ed.Text() != f.saved {
					return
				}
				f.saved, f.base = strings.ReplaceAll(fresh.Content, "\r\n", "\n"), fresh.Version
				f.applyText(fresh.Content)
				f.setDirty(false)
			})
		}
	})
}

// compare opens the machine's copy against the buffer.
func (f *fileTab) compare() {
	b, t, p := f.a.b, f.t, f.path
	cur := f.ed.Text()
	shell.Go(f.a.s, func() (File, error) { return b.ReadFile(t.Machine, t.Folder, p) }, func(fresh File, err error) {
		switch {
		case err != nil:
			f.a.s.Toast(err.Error(), shell.ToastError)
		case fresh.Binary || fresh.ReadOnly:
			f.a.s.Toast("The file on the machine is too large or binary to compare", shell.ToastError)
		default:
			f.a.OpenDiff(f.title, DiffData{Path: f.path, Base: fresh.Content, Current: cur, BaseLabel: f.machineName(), Label: "This tab"})
		}
	})
}

// reload discards the edits after asking.
func (f *fileTab) reload() {
	f.a.s.Confirm("Discard your edits to "+f.title+" and reload it from "+f.machineName()+"?", "Reload", func(ok bool) {
		if !ok {
			return
		}
		b, t, p := f.a.b, f.t, f.path
		shell.Go(f.a.s, func() (File, error) { return b.ReadFile(t.Machine, t.Folder, p) }, func(fresh File, err error) {
			if err != nil {
				f.a.s.Toast(err.Error(), shell.ToastError)
				return
			}
			if fresh.Binary || fresh.ReadOnly {
				f.closeLSP()
				f.file, f.ed = nil, nil // shows what it now is
				f.load()
				return
			}
			f.saved, f.base, f.bar = strings.ReplaceAll(fresh.Content, "\r\n", "\n"), fresh.Version, barNone
			f.applyText(fresh.Content)
			f.setDirty(false)
		})
	})
}

// Layout draws the bars and the editor, or why there is none.
func (f *fileTab) Layout(gtx C) D {
	u := f.u
	name := f.machineName()
	place := func(rows ...layout.Widget) D { return u.page(gtx, rows) }
	if !f.known() {
		return place(u.wrap(f.t.Machine+" is no longer in Settings ▸ Machines.", "--danger"))
	}
	if f.file == nil {
		if !f.connected() {
			return place(u.wrap("Not connected to "+name+". "+WorkspaceLine(f.a.Link(f.t.Machine)), ""),
				u.small("connect", "Connect", controls.Primary, false, func() { f.a.Connect(f.t.Machine, nil) }))
		}
		if f.err != "" {
			return place(u.wrap(f.err, "--danger"))
		}
		if !f.loading {
			u.later(f.load)
		}
		return place(u.text("Loading…", "--fg-muted"))
	}
	if f.file.Binary {
		return place(u.wrap(BinaryNotice(name), ""))
	}
	var bars []layout.Widget
	if f.file.ReadOnly {
		bars = append(bars, u.bar(ToneQuiet, u.wrap(ReadOnlyNotice(f.file.Size, name), "")))
	}
	if !f.connected() && !f.file.ReadOnly {
		bars = append(bars, u.bar(ToneQuiet, row(0, u.wrap("Not connected to "+name+": your edits are kept in this tab.", ""),
			u.small("connect", "Connect", controls.Plain, false, func() { f.a.Connect(f.t.Machine, nil) }))))
	}
	switch f.bar {
	case barChanged:
		bars = append(bars, u.bar(ToneError, row(0, u.wrap(ChangedNotice(name), ""),
			u.small("compare", "Compare", controls.Plain, false, f.compare),
			u.small("reload", "Reload", controls.Plain, false, f.reload),
			u.small("overwrite", "Overwrite", controls.Plain, f.over == "", func() { f.save(f.over, nil) }))))
	case barUnavailable:
		bars = append(bars, u.bar(ToneError, u.wrap(UnavailableNotice(name)+": your buffer is kept, and it cannot be saved here.", "")))
	case barGone:
		bars = append(bars, u.bar(ToneError, u.wrap(GoneNotice(name)+": your buffer is kept, and it cannot be saved here.", "")))
	}
	children := make([]layout.FlexChild, 0, len(bars)+1)
	for _, b := range bars {
		b := b
		children = append(children, layout.Rigid(func(gtx C) D { return layout.UniformInset(4).Layout(gtx, b) }))
	}
	children = append(children, layout.Flexed(1, func(gtx C) D {
		d := f.ed.Layout(gtx)
		if f.ed.Changed() {
			f.setDirty(f.ed.Text() != f.saved)
			f.edited()
		}
		return d
	}))
	defer u.flush()
	return layout.Flex{Axis: layout.Vertical}.Layout(gtx, children...)
}

// Focus focuses the editor.
func (f *fileTab) Focus() {
	if f.ed != nil {
		f.ed.Focus()
	}
}

// FocusScope: the editor's shortcuts are its own.
func (f *fileTab) FocusScope() shell.Scope {
	if f.ed != nil && f.ed.Focused() {
		return shell.ScopeEditor
	}
	return 0
}

// RequestClose asks before unsaved edits are lost.
func (f *fileTab) RequestClose(close func()) {
	if !f.dirty {
		close()
		return
	}
	f.a.s.Confirm("Discard unsaved changes in "+f.title+"?", "Discard", func(ok bool) {
		if ok {
			close()
		}
	})
}

// Dispose closes the document on the machine's language server and takes
// the editor from the debugger.
func (f *fileTab) Dispose() {
	f.closeLSP()
	if f.ed != nil {
		f.editorGone()
	}
}
