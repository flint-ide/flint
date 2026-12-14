package extensions

import (
	"slices"
	"strings"
	"sync"

	"flint/internal/extensions/host"
	"flint/nativeui/editor"
	"flint/nativeui/shell"
)

// Editor decorations of extensions (documents.ts): the link between the
// file editors and Go's extension host. Go decides which extension hears of
// which file; this side reports the documents Go is interested in (the
// files area's EditorOpened, Edited and EditorClosed) and passes on what Go
// sends, as EditorDecorations, for whoever draws them in the editors.

// maxText: Go passes a document's text on only up to this size
// (host.maxEditorText).
const maxText = 1 << 20

// EditorDecorations is published (on the UI goroutine) whenever what the
// extensions' decoration sets show in an open file changes: every set that
// is on, with its decorations for that file. A publish made for an older
// document version than the editor's is dropped before. This area draws
// them in the file editors (decorations.go, lib/editorDecorations.ts).
type EditorDecorations struct {
	Path string
	// Version is the document's version now (1 when opened, one more with
	// every Edited).
	Version int
	Sets    []DecorationSet
}

// DecorationSet is one set's decorations in one file.
type DecorationSet struct {
	Extension, Set string
	// Version is the document version they were made for (0: not said).
	Version     int
	Decorations []host.Decoration
	Truncated   bool
}

// QuickFixRequest asks for a quick fix the user chose on a decoration:
// with Action.Command the extension's command runs (Done gets no edits);
// otherwise the extension is asked for edits (editor/action), which Done
// gets when they are still for Req.Version. Done runs on the UI goroutine.
type QuickFixRequest struct {
	Extension string
	Action    host.DecorationAction
	// Req says where the decoration is now; Req.Action is set from Action.
	Req  host.ActionRequest
	Done func(edits []host.TextEdit, err error)
}

type document struct {
	ed      *editor.Editor
	version int
}

type documents struct {
	a    *Area
	open map[string]*document                // UI goroutine
	sets map[string]map[string]DecorationSet // path → set → decorations (UI goroutine)
	mu   sync.Mutex                          // guards tracked
	trk  map[string]host.DocumentInterest    // documents Go follows
	q    chan func()                         // calls to Go, in order
}

func newDocuments(a *Area) *documents {
	d := &documents{a: a, open: map[string]*document{}, sets: map[string]map[string]DecorationSet{},
		trk: map[string]host.DocumentInterest{}, q: make(chan func(), 1024)}
	go func() {
		for f := range d.q {
			f()
		}
	}()
	return d
}

// enqueue runs f off the UI goroutine after the calls before it, so calls
// about one document arrive in order.
func (d *documents) enqueue(f func()) {
	select {
	case d.q <- f:
	default:
		go func() { d.q <- f }() // full: wait without blocking the frame
	}
}

func (d *documents) tracked(path string) (host.DocumentInterest, bool) {
	d.mu.Lock()
	defer d.mu.Unlock()
	t, ok := d.trk[path]
	return t, ok
}

// textFor is what EditorOpened and EditorChanged get: the text only when
// Go wants it and it fits.
func textFor(text string, wanted bool) (string, bool) {
	if !wanted || len(text) > maxText {
		return "", false
	}
	return text, true
}

func (d *documents) opened(path string, ed *editor.Editor) {
	d.open[path] = &document{ed: ed, version: 1}
	d.sync(path)
}

// sync asks Go whether anyone decorates the document and reports it, or
// takes it back.
func (d *documents) sync(path string) {
	doc := d.open[path]
	if doc == nil {
		return
	}
	text, version := doc.ed.Text(), doc.version
	b := d.a.b
	d.enqueue(func() {
		in := b.EditorInterest(path)
		d.mu.Lock()
		_, was := d.trk[path]
		if in.Tracked {
			d.trk[path] = in
		} else {
			delete(d.trk, path)
		}
		d.mu.Unlock()
		switch {
		case in.Tracked:
			t, has := textFor(text, in.Text)
			_ = b.EditorOpened(path, version, t, has)
		case was:
			b.EditorClosed(path)
		}
	})
}

func (d *documents) changed(path string) {
	doc := d.open[path]
	if doc == nil {
		return
	}
	doc.version++
	in, ok := d.tracked(path)
	if !ok {
		return
	}
	text, version := doc.ed.Text(), doc.version
	if !in.Text {
		text = ""
	}
	b := d.a.b
	d.enqueue(func() {
		if _, still := d.tracked(path); still {
			t, has := textFor(text, in.Text)
			b.EditorChanged(path, version, t, has)
		}
	})
	if len(d.sets[path]) > 0 {
		d.emit(path) // the version moved on
	}
}

func (d *documents) closed(path string) {
	delete(d.open, path)
	if len(d.sets[path]) > 0 {
		delete(d.sets, path)
		d.a.s.Bus.Publish(EditorDecorations{Path: path})
	}
	b := d.a.b
	d.enqueue(func() {
		d.mu.Lock()
		_, was := d.trk[path]
		delete(d.trk, path)
		d.mu.Unlock()
		if was {
			b.EditorClosed(path)
		}
	})
}

// resync reports every open document again: the extensions, their sets or
// the trusted folders changed.
func (d *documents) resync() {
	for path := range d.open {
		d.sync(path)
	}
}

// Documents are the open documents' paths and versions (tests).
func (a *Area) Documents() map[string]int {
	out := map[string]int{}
	for p, doc := range a.docs.open {
		out[p] = doc.version
	}
	return out
}

// publish is extensions:decorations: only a set of the extension that sent
// it, for an open document, made for its version (or no version).
func (d *documents) publish(e DecorationsEvent) {
	if !strings.HasPrefix(e.Set, e.Extension+".") {
		return
	}
	doc := d.open[e.Path]
	if doc == nil || e.Version != 0 && e.Version != doc.version {
		return
	}
	m := d.sets[e.Path]
	if m == nil {
		m = map[string]DecorationSet{}
		d.sets[e.Path] = m
	}
	m[e.Set] = DecorationSet{Extension: e.Extension, Set: e.Set, Version: e.Version, Decorations: e.Decorations, Truncated: e.Truncated}
	d.emit(e.Path)
}

// clear is extensions:decorationsCleared: a set ("" every set of the
// extension) in a file ("" every file).
func (d *documents) clear(e DecorationsCleared) {
	for path, m := range d.sets {
		if e.Path != "" && path != e.Path {
			continue
		}
		n := len(m)
		for set := range m {
			if strings.HasPrefix(set, e.Extension+".") && (e.Set == "" || set == e.Set) {
				delete(m, set)
			}
		}
		if len(m) != n {
			d.emit(path)
		}
	}
}

// republish sends every file's decorations again (a set was turned on or
// off, an extension went).
func (d *documents) republish() {
	for path := range d.sets {
		d.emit(path)
	}
}

// emit publishes a file's decorations: the sets of contributing
// extensions that are on.
func (d *documents) emit(path string) {
	doc := d.open[path]
	if doc == nil {
		return
	}
	e := EditorDecorations{Path: path, Version: doc.version}
	for _, set := range d.sets[path] {
		if d.a.setOn(set.Extension, set.Set) {
			e.Sets = append(e.Sets, set)
		}
	}
	slices.SortFunc(e.Sets, func(x, y DecorationSet) int { return strings.Compare(x.Set, y.Set) })
	d.a.s.Bus.Publish(e)
}

// setOn: the set's extension contributes and the set is on (the user's
// choice, else its default).
func (a *Area) setOn(ext, set string) bool {
	i, ok := a.info(ext)
	if !ok || !contributes(i) {
		return false
	}
	for _, s := range i.DecorationSets {
		if s.ID == set {
			return setEnabled(a.settings, set, s.Default)
		}
	}
	return false
}

// quickFix serves a QuickFixRequest (store.ts quickFix, model.ts command).
func (d *documents) quickFix(r QuickFixRequest) {
	done := r.Done
	if done == nil {
		done = func([]host.TextEdit, error) {}
	}
	if c := r.Action.Command; c != nil {
		d.a.run(r.Extension, c.ID, c.Args)
		done(nil, nil)
		return
	}
	req := r.Req
	req.Action = r.Action.ID
	shell.Go(d.a.s, func() (host.ActionResult, error) { return d.a.b.EditorAction(r.Extension, req) },
		func(res host.ActionResult, err error) {
			if err != nil || res.Version != req.Version {
				done(nil, err)
				return
			}
			done(res.Edits, nil)
		})
}
