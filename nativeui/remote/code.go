package remote

// Language servers of a remote machine for its files
// (features/remoteworkspace/remoteCode.ts, lib/remoteCode.ts and
// RemoteFileView.tsx's lspExtension): the document is opened on the
// machine while the link is up, edits follow it, and the editor gets
// completion, hover, go to definition, usages and formatting through
// RemoteWorkspaceAPI. Diagnostics live in a map of their own, bounded to
// the open remote documents, and never reach the local diagnostics.

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	ilsp "flint/internal/lsp"
	"flint/internal/remoteproto"
	"flint/nativeui/editor/buffer"
	nlsp "flint/nativeui/lsp"
	"flint/nativeui/shell"
)

type (
	// LSPStatus is main.RemoteLSPStatus, the remote:lspStatus event and
	// LSPOpen's result.
	LSPStatus struct {
		Machine, Folder, Language, State, Message string
		Served                                    bool
	}
	// Diagnostics is main.RemoteDiagnostics, the remote:diagnostics event.
	Diagnostics struct {
		URI         string
		Diagnostics []ilsp.Diagnostic
	}
	// Locations is main.RemoteLocations.
	Locations struct {
		Locations []ilsp.Location
		Outside   int
		Truncated bool
	}
)

// changeDebounce is lib/lsp.ts CHANGE_DEBOUNCE_MS.
const changeDebounce = 200 * time.Millisecond

// tidyTimeout is RemoteFileView.tsx TIDY_TIMEOUT_MS.
const tidyTimeout = 3 * time.Second

// ---- words (lib/remoteCode.ts) -------------------------------------------------

func languageName(language string) string {
	if language == "" {
		return "Language"
	}
	return strings.ToUpper(language[:1]) + language[1:]
}

func machineReason(machine, message string) string {
	return strings.TrimPrefix(message, "On "+machine+": ")
}

// LSPStatusLine is the status bar's words for a remote tab's language
// server (lspStatusLine).
func LSPStatusLine(machine string, st LSPStatus) string {
	lang := languageName(st.Language)
	reason := machineReason(machine, st.Message)
	switch st.State {
	case "ready":
		return lang + " on " + machine + ": ready"
	case "starting":
		return lang + " on " + machine + ": starting…"
	case "unavailable":
		return lang + " not installed on " + machine + ": " + reason
	case "restricted":
		return "Restricted Mode on " + machine + ": " + reason
	case "disconnected":
		return lang + " on " + machine + ": not connected"
	}
	if reason == "" {
		reason = "stopped"
	}
	return lang + " on " + machine + ": " + reason
}

// UnservedLine is the status of a file the machine has no language server
// for (unservedLine).
func UnservedLine(machine, message string) string {
	if reason := machineReason(machine, message); reason != "" {
		return "No language server on " + machine + ": " + reason
	}
	return "No language server on " + machine + " for this file"
}

// OutsideNotice is the editor's words when every definition was outside
// the folder (outsideNotice).
func OutsideNotice(folder, machine string) string {
	return "The definition is outside " + folder + " on " + machine + ", which a remote workspace does not open"
}

// ToAddress parses a flint-remote:// address; false for anything that is
// not one in its canonical form (toAddress).
func ToAddress(uri string) (Address, bool) {
	rest, ok := strings.CutPrefix(uri, Scheme)
	if !ok {
		return Address{}, false
	}
	parts := strings.Split(rest, "/")
	if len(parts) < 2 {
		return Address{}, false
	}
	folder, err := url.PathUnescape(parts[1])
	if err != nil {
		return Address{}, false
	}
	segs := make([]string, 0, len(parts)-2)
	for _, p := range parts[2:] {
		s, err := url.PathUnescape(p)
		if err != nil {
			return Address{}, false
		}
		segs = append(segs, s)
	}
	a := Address{Machine: parts[0], Folder: folder, Path: strings.Join(segs, "/")}
	if !machinePattern.MatchString(a.Machine) || remoteproto.CheckPath(a.Path) != nil || URI(a) != uri {
		return Address{}, false
	}
	return a, true
}

// LocationAddress is the address of a location a server named when it may
// be opened from a tab of (machine, folder) (locationAddress).
func LocationAddress(p, machine, folder string) (Address, bool) {
	a, ok := ToAddress(p)
	if !ok || a.Machine != machine || a.Folder != folder || a.Path == "" {
		return Address{}, false
	}
	return a, true
}

var fencePattern = regexp.MustCompile("```[a-z]*\n?")

// stripFences is lib/lsp.ts stripFences: the hover shows text.
func stripFences(md string) string { return strings.TrimSpace(fencePattern.ReplaceAllString(md, "")) }

// ---- area state ------------------------------------------------------------------

func (a *Area) lspStatus(st LSPStatus) {
	for uri, d := range a.lspDocs {
		if d.Machine != st.Machine {
			continue
		}
		if st.State == "disconnected" {
			d.State, d.Message = "disconnected", st.Message
		} else if d.Folder == st.Folder && d.Language == st.Language {
			d.State, d.Message = st.State, st.Message
		}
		a.lspDocs[uri] = d
	}
	a.s.Invalidate()
}

// diagnostics: only open documents keep any.
func (a *Area) diagnostics(e Diagnostics) {
	for _, f := range a.fileTabs() {
		if f.code != nil && f.code.uri == e.URI {
			f.code.diags = e.Diagnostics
			f.applyDiagnostics()
		}
	}
}

// lspStatusText is the status bar item of the active remote tab's
// language server (RemoteLspStatusItem).
func (a *Area) lspStatusText() string {
	t, ok := a.s.Tab(a.s.ActiveTab())
	if !ok {
		return ""
	}
	f, ok := t.Content.(*fileTab)
	if !ok || f.code == nil {
		return ""
	}
	d, ok := a.lspDocs[f.code.uri]
	if !ok {
		return ""
	}
	name := f.machineName()
	if !d.Served {
		return UnservedLine(name, d.Message)
	}
	return LSPStatusLine(name, d)
}

// serial runs a machine's document notifications one after another, in
// order; requests wait for the ones queued before them (lib/lsp.ts awaits
// flush() before each request).
type serial struct {
	mu   sync.Mutex
	cond *sync.Cond
	jobs []func()
	on   bool
}

func (q *serial) do(f func()) {
	q.mu.Lock()
	if q.cond == nil {
		q.cond = sync.NewCond(&q.mu)
	}
	q.jobs = append(q.jobs, f)
	if !q.on {
		q.on = true
		go q.loop()
	}
	q.cond.Signal()
	q.mu.Unlock()
}

func (q *serial) loop() {
	for {
		q.mu.Lock()
		if len(q.jobs) == 0 {
			q.on = false
			q.mu.Unlock()
			return
		}
		f := q.jobs[0]
		q.jobs = q.jobs[1:]
		q.mu.Unlock()
		f()
	}
}

// wait returns once everything queued before it ran (off the UI goroutine).
func (q *serial) wait() {
	done := make(chan struct{})
	q.do(func() { close(done) })
	<-done
}

// ---- a file tab's document ---------------------------------------------------------

// lspDoc is a remote file tab's document on the machine's language server.
type lspDoc struct {
	uri     string
	served  bool
	opening bool
	closed  bool
	pending bool // edits not sent yet
	timer   *time.Timer
	diags   []ilsp.Diagnostic
}

// lspWanted: only while the link is up and for a document the machine can
// take (lspOn).
func (f *fileTab) lspWanted() bool {
	return f.connected() && f.ed != nil && f.file != nil && !f.file.Binary
}

// syncLSP opens or closes the document as the link and the file say.
func (f *fileTab) syncLSP() {
	switch want := f.lspWanted(); {
	case want && f.code == nil:
		f.openLSP()
	case !want && f.code != nil:
		f.closeLSP()
	}
}

func (f *fileTab) wire() string {
	if f.crlf {
		return strings.ReplaceAll(f.ed.Text(), "\n", "\r\n")
	}
	return f.ed.Text()
}

func (f *fileTab) openLSP() {
	uri := URI(Address{f.t.Machine, f.t.Folder, f.path})
	if uri == "" {
		return
	}
	d := &lspDoc{uri: uri, opening: true}
	f.code = d
	f.setHooks(d)
	a, b, t, p, text, name := f.a, f.a.b, f.t, f.path, f.wire(), f.machineName()
	shell.Go(a.s, func() (LSPStatus, error) {
		var st LSPStatus
		var err error
		done := make(chan struct{})
		a.lspQueue.do(func() { st, err = b.LSPOpen(t.Machine, t.Folder, p, text); close(done) })
		<-done
		return st, err
	}, func(st LSPStatus, err error) {
		d.opening = false
		if err != nil {
			d.served = false
			st = LSPStatus{Machine: t.Machine, Folder: t.Folder, State: "failed", Message: ErrorText(err)}
			if IsTooOld(err) {
				st.State, st.Message = "unavailable", TooOldNotice(name)
			}
		} else {
			d.served = st.Served
			st.Machine, st.Folder = t.Machine, t.Folder
		}
		if d.closed {
			if d.served {
				a.lspQueue.do(func() { _ = b.LSPClose(t.Machine, t.Folder, p) })
			}
			return
		}
		a.lspDocs[uri] = st
		f.flush() // what was typed while the open was in flight
	})
}

func (f *fileTab) closeLSP() {
	d := f.code
	if d == nil {
		return
	}
	f.code = nil
	d.closed = true
	if d.timer != nil {
		d.timer.Stop()
	}
	delete(f.a.lspDocs, d.uri)
	f.clearHooks()
	if f.ed != nil {
		f.ed.SetDiagnostics(nil)
	}
	if !d.opening && d.served {
		b, t, p := f.a.b, f.t, f.path
		f.a.lspQueue.do(func() { _ = b.LSPClose(t.Machine, t.Folder, p) })
	}
}

// edited: the buffer changed; the machine hears of it after a pause.
func (f *fileTab) edited() {
	d := f.code
	if d == nil {
		return
	}
	d.pending = true
	if d.timer != nil {
		d.timer.Stop()
	}
	s := f.a.s
	d.timer = time.AfterFunc(changeDebounce, func() {
		s.Post(func() {
			if f.code == d {
				f.flush()
			}
		})
		s.Invalidate()
	})
}

// flush sends pending edits now; called before every request.
func (f *fileTab) flush() {
	d := f.code
	if d == nil {
		return
	}
	if d.timer != nil {
		d.timer.Stop()
	}
	if !d.pending || !d.served || d.opening || d.closed {
		return
	}
	d.pending = false
	b, t, p, text := f.a.b, f.t, f.path, f.wire()
	f.a.lspQueue.do(func() { _ = b.LSPChange(t.Machine, t.Folder, p, text) })
}

// lspSaved tells the machine's server the document was saved.
func (f *fileTab) lspSaved() {
	if d := f.code; d != nil && d.served {
		b, t, p := f.a.b, f.t, f.path
		f.a.lspQueue.do(func() { _ = b.LSPSaved(t.Machine, t.Folder, p) })
	}
}

// remoteRequest runs work once the pending edits were sent, then done on
// the UI goroutine while d is still the tab's document.
func remoteRequest[T any](f *fileTab, d *lspDoc, work func() (T, error), done func(T, error)) {
	f.flush()
	q := &f.a.lspQueue
	shell.Go(f.a.s, func() (T, error) {
		q.wait()
		return work()
	}, func(v T, err error) {
		if f.code == d {
			done(v, err)
		}
	})
}

func (f *fileTab) setHooks(d *lspDoc) {
	h := &f.ed.Hooks
	h.Definition = func(p buffer.Pos) { f.definition(d, p) }
	h.FindUsages = func(p buffer.Pos) { f.findUsages(d, p) }
	h.Format = func() { f.format(d, false, nil) }
	h.Complete = func(p buffer.Pos, _ bool) { f.complete(d, p) }
	h.Hover = func(p buffer.Pos) { f.hover(d, p) }
}

func (f *fileTab) clearHooks() {
	if f.ed == nil {
		return
	}
	h := &f.ed.Hooks
	h.Definition, h.FindUsages, h.Format, h.Complete, h.Hover = nil, nil, nil, nil, nil
}

func (f *fileTab) applyDiagnostics() {
	if f.code != nil && f.ed != nil {
		f.ed.SetDiagnostics(nlsp.EditorDiagnostics(f.ed, f.code.diags))
	}
}

func (f *fileTab) notify(msg string) { f.a.s.Toast(msg, shell.ToastInfo) }

// unserved is the error of a request the machine has no server for.
func (f *fileTab) unserved(d *lspDoc) string {
	return UnservedLine(f.machineName(), f.a.lspDocs[d.uri].Message)
}

func (f *fileTab) complete(d *lspDoc, p buffer.Pos) {
	if !d.served {
		return
	}
	line, char := f.ed.UTF16Pos(p)
	b, t, path := f.a.b, f.t, f.path
	remoteRequest(f, d, func() (ilsp.CompletionList, error) { return b.LSPCompletion(t.Machine, t.Folder, path, line, char) },
		func(list ilsp.CompletionList, err error) {
			if err != nil || len(list.Items) == 0 {
				return
			}
			f.ed.ShowCompletions(nlsp.CompletionFrom(f.ed, p, list), nlsp.CompletionItems(list), list.Incomplete)
		})
}

func (f *fileTab) hover(d *lspDoc, p buffer.Pos) {
	if !d.served {
		return
	}
	line, char := f.ed.UTF16Pos(p)
	b, t, path := f.a.b, f.t, f.path
	remoteRequest(f, d, func() (string, error) { return b.LSPHover(t.Machine, t.Folder, path, line, char) },
		func(text string, err error) {
			if err == nil && text != "" {
				f.ed.ShowHover(p, stripFences(text))
			}
		})
}

// locations: the ones inside the folder, or why there are none.
func (f *fileTab) locations(res Locations, err error) ([]ilsp.Location, error) {
	if err != nil {
		return nil, err
	}
	if len(res.Locations) == 0 && res.Outside > 0 {
		return nil, errText(OutsideNotice(f.t.Folder, f.machineName()))
	}
	return res.Locations, nil
}

type errText string

func (e errText) Error() string { return string(e) }

func (f *fileTab) definition(d *lspDoc, p buffer.Pos) {
	if !d.served {
		f.notify(f.unserved(d))
		return
	}
	line, char := f.ed.UTF16Pos(p)
	b, t, path := f.a.b, f.t, f.path
	remoteRequest(f, d, func() (Locations, error) { return b.LSPDefinition(t.Machine, t.Folder, path, line, char) },
		func(res Locations, err error) {
			locs, err := f.locations(res, err)
			switch {
			case err != nil:
				f.notify(ErrorText(err))
			case len(locs) == 0:
				f.notify("No definition found")
			case len(locs) == 1:
				f.goTo(locs[0])
			default:
				f.showUsages(locs, nlsp.SymbolAt(f.ed, p))
			}
		})
}

func (f *fileTab) findUsages(d *lspDoc, p buffer.Pos) {
	if !d.served {
		f.notify(f.unserved(d))
		return
	}
	line, char := f.ed.UTF16Pos(p)
	b, t, path := f.a.b, f.t, f.path
	remoteRequest(f, d, func() (Locations, error) { return b.LSPReferences(t.Machine, t.Folder, path, line, char) },
		func(res Locations, err error) {
			locs, err := f.locations(res, err)
			switch {
			case err != nil:
				f.notify(ErrorText(err))
			case len(locs) == 0:
				f.notify("No usages found")
			default:
				f.showUsages(locs, nlsp.SymbolAt(f.ed, p))
			}
		})
}

// goTo opens a location of this machine and folder as a remote file tab;
// any other opens nothing.
func (f *fileTab) goTo(l ilsp.Location) {
	if addr, ok := LocationAddress(l.Path, f.t.Machine, f.t.Folder); ok {
		f.a.OpenFile(addr, l.Range.Start.Line+1)
	}
}

// showUsages lists locations (UsagesModal.tsx: a remote address shows its
// path in the folder).
func (f *fileTab) showUsages(locs []ilsp.Location, symbol string) {
	if symbol == "" {
		symbol = "symbol"
	}
	items := make([]shell.PickItem, 0, len(locs))
	for _, l := range locs {
		shown := l.Path
		if addr, ok := ToAddress(l.Path); ok {
			shown = addr.Path
		}
		detail := strings.TrimSpace(l.Preview)
		if detail != "" {
			detail += "  ·  "
		}
		items = append(items, shell.PickItem{Label: path.Base(shown) + ":" + strconv.Itoa(l.Range.Start.Line+1),
			Detail: detail + shown, Run: func() { f.goTo(l) }})
	}
	word := "usages"
	if len(locs) == 1 {
		word = "usage"
	}
	f.a.s.OpenPicker(shell.Picker{
		Placeholder: strconv.Itoa(len(locs)) + " " + word + " of " + symbol,
		Query:       func(_ string, reply func([]shell.PickItem)) { reply(items) },
	})
}

// format formats with the machine's formatter; quiet drops the error (a
// format on save). done gets whether the edits were applied.
func (f *fileTab) format(d *lspDoc, quiet bool, done func(bool)) {
	finish := func(ok bool) {
		if done != nil {
			done(ok)
		}
	}
	if !d.served {
		if !quiet {
			f.notify(f.unserved(d))
		}
		finish(false)
		return
	}
	v := f.ed.Doc().Buffer().Version()
	tabSize, spaces := nlsp.FormatOptions(f.ed.Text(), f.title)
	b, t, path := f.a.b, f.t, f.path
	f.flush()
	q := &f.a.lspQueue
	shell.Go(f.a.s, func() ([]ilsp.TextEdit, error) {
		q.wait()
		return b.LSPFormat(t.Machine, t.Folder, path, tabSize, spaces)
	}, func(edits []ilsp.TextEdit, err error) {
		ok := false
		switch {
		case f.code != d:
		case err != nil:
			if !quiet {
				f.notify(ErrorText(err))
			}
		case f.ed.Doc().Buffer().Version() != v: // typed meanwhile
		default:
			f.ed.ApplyEdits(nlsp.TextEdits(f.ed, edits))
			ok = true
		}
		finish(ok)
	})
}

// tidyBeforeSave formats with the machine's formatter when format on save
// is on and the document has a server; it never waits long
// (RemoteFileView.tsx tidyBeforeSave).
func (f *fileTab) tidyBeforeSave(next func()) {
	d := f.code
	if d == nil || !d.served || !f.a.formatOnSave {
		next()
		return
	}
	once := false
	run := func() {
		if !once {
			once = true
			next()
		}
	}
	timer := time.AfterFunc(tidyTimeout, func() { f.a.s.Post(run); f.a.s.Invalidate() })
	f.format(d, true, func(bool) {
		timer.Stop()
		run()
	})
}
