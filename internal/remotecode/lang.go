package remotecode

import (
	"context"
	"strings"
	"time"

	"flint/internal/lsp"
	"flint/internal/remoteproto"
)

// diagState is the diagnostics of one open document waiting to be sent: the
// first goes at once, then at most one per DiagnosticsEvery, the latest
// winning.
type diagState struct {
	last    time.Time
	pending []remoteproto.Diagnostic
	has     bool
	timer   bool
}

// status maps a server's status to the wire: a refusal by Restricted Mode is
// its own state, and the message is the remote's sentence, cleaned.
func status(st lsp.Status) remoteproto.LSPStatus {
	state := st.State
	switch state {
	case lsp.StateStarting, lsp.StateReady, lsp.StateUnavailable, lsp.StateFailed:
	default:
		state = remoteproto.StateFailed
	}
	if strings.HasPrefix(st.Message, "Restricted Mode") {
		state = remoteproto.StateRestricted
	}
	return remoteproto.LSPStatus{Language: clean(st.Language, 64), State: state, Message: clean(machineTrustHint(st.Message), remoteproto.MaxMessageText)}
}

func (s *Service) open(p remoteproto.DocText) (any, error) {
	abs, err := Abs(p.Folder, p.Path)
	if err != nil {
		return nil, refused("%v", err)
	}
	if st := lsp.Explain(abs); st.State != "" {
		return remoteproto.OpenResult{Status: status(st)}, nil
	}
	language, _, _ := lsp.LanguageOf(abs)
	dk, sk := docKey{p.Folder, p.Path}, serverKey{p.Folder, language}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return nil, refused("the session is closed")
	}
	if _, open := s.docs[dk]; !open {
		if len(s.docs) >= remoteproto.MaxCodeDocs {
			s.mu.Unlock()
			return nil, busy("too many open documents on the machine")
		}
		if _, running := s.servers[sk]; !running && len(s.servers) >= remoteproto.MaxCodeServers {
			s.mu.Unlock()
			return nil, busy("too many language servers on the machine")
		}
	}
	first := true
	for k, l := range s.docs {
		if k != dk && k.folder == sk.folder && l == sk.language {
			first = false
			break
		}
	}
	s.docs[dk], s.byAbs[abs], s.servers[sk] = language, dk, struct{}{}
	s.mu.Unlock()
	if first {
		// Trust is read on every start: a folder trusted on the machine since
		// this server was held back starts it now.
		s.langs.Retrust(p.Folder)
	}
	st := s.langs.Open(p.Folder, abs, p.Text)
	return remoteproto.OpenResult{Served: true, Status: status(st)}, nil
}

// doc is the absolute path of an open document.
func (s *Service) doc(folder, rel string) (string, error) {
	abs, err := Abs(folder, rel)
	if err != nil {
		return "", refused("%v", err)
	}
	s.mu.Lock()
	_, open := s.docs[docKey{folder, rel}]
	s.mu.Unlock()
	if !open {
		return "", refused("that document is not open")
	}
	return abs, nil
}

func (s *Service) change(p remoteproto.DocText) (any, error) {
	abs, err := s.doc(p.Folder, p.Path)
	if err != nil {
		return nil, err
	}
	s.langs.Change(abs, p.Text)
	return struct{}{}, nil
}

func (s *Service) saved(p remoteproto.DocRef) (any, error) {
	abs, err := s.doc(p.Folder, p.Path)
	if err != nil {
		return nil, err
	}
	s.langs.Saved(abs)
	return struct{}{}, nil
}

func (s *Service) closeDoc(p remoteproto.DocRef) (any, error) {
	abs, err := Abs(p.Folder, p.Path)
	if err != nil {
		return nil, refused("%v", err)
	}
	dk := docKey{p.Folder, p.Path}
	s.mu.Lock()
	language, open := s.docs[dk]
	if !open {
		s.mu.Unlock()
		return struct{}{}, nil
	}
	delete(s.docs, dk)
	delete(s.byAbs, abs)
	delete(s.diags, dk)
	sk := serverKey{p.Folder, language}
	used := false
	for k, l := range s.docs {
		if k.folder == sk.folder && l == sk.language {
			used = true
			break
		}
	}
	s.mu.Unlock()
	s.langs.Close(abs)
	if !used {
		s.idle(sk)
	}
	return struct{}{}, nil
}

// idle stops sk's server after ServerIdle without a document.
func (s *Service) idle(sk serverKey) {
	go func() {
		select {
		case <-s.clock.After(remoteproto.ServerIdle):
		case <-s.done:
			return
		}
		s.mu.Lock()
		if s.closed {
			s.mu.Unlock()
			return
		}
		for k, l := range s.docs {
			if k.folder == sk.folder && l == sk.language {
				s.mu.Unlock()
				return
			}
		}
		delete(s.servers, sk)
		s.mu.Unlock()
		s.langs.StopUnused()
	}()
}

func (s *Service) position(ctx context.Context, method string, p remoteproto.DocPos) (any, error) {
	abs, err := s.doc(p.Folder, p.Path)
	if err != nil {
		return nil, err
	}
	pos := lsp.Position{Line: p.Line, Character: p.Character}
	switch method {
	case remoteproto.MethodLSPCompletion:
		list, err := s.langs.Completion(ctx, abs, pos)
		if err != nil {
			return nil, failure(err)
		}
		return completion(list), nil
	case remoteproto.MethodLSPHover:
		text, err := s.langs.Hover(ctx, abs, pos)
		if err != nil {
			return nil, failure(err)
		}
		return remoteproto.HoverResult{Text: clean(text, remoteproto.MaxHover)}, nil
	case remoteproto.MethodLSPDefinition:
		locs, err := s.langs.Definition(ctx, abs, pos)
		if err != nil {
			return nil, failure(err)
		}
		return s.locations(p.Folder, locs), nil
	}
	locs, err := s.langs.References(ctx, abs, pos)
	if err != nil {
		return nil, failure(err)
	}
	return s.locations(p.Folder, locs), nil
}

func completion(list lsp.CompletionList) remoteproto.CompletionResult {
	out := remoteproto.CompletionResult{Incomplete: list.Incomplete, Items: make([]remoteproto.CompletionItem, 0, min(len(list.Items), remoteproto.MaxCompletionItems))}
	for _, it := range list.Items {
		if len(out.Items) >= remoteproto.MaxCompletionItems {
			out.Incomplete = true
			break
		}
		item := remoteproto.CompletionItem{
			Label: clean(it.Label, remoteproto.MaxCodeText), Kind: max(0, min(it.Kind, 1000)), Detail: clean(it.Detail, remoteproto.MaxCodeText),
			Documentation: clean(it.Documentation, remoteproto.MaxCodeDoc), InsertText: clean(it.InsertText, remoteproto.MaxCodeDoc),
			FilterText: clean(it.FilterText, remoteproto.MaxCodeText), SortText: clean(it.SortText, remoteproto.MaxCodeText),
		}
		if it.Edit != nil {
			if e, ok := textEdit(*it.Edit); ok && len(e.NewText) <= remoteproto.MaxCodeDoc {
				item.Edit = &e
			}
		}
		out.Items = append(out.Items, item)
	}
	return out
}

func textEdit(e lsp.TextEdit) (remoteproto.TextEdit, bool) {
	out := remoteproto.TextEdit{Range: rng(e.Range), NewText: strings.ToValidUTF8(e.NewText, "")}
	return out, out.Range.Check() == nil
}

func rng(r lsp.Range) remoteproto.LSPRange {
	return remoteproto.LSPRange{
		Start: remoteproto.LSPPosition{Line: r.Start.Line, Character: r.Start.Character},
		End:   remoteproto.LSPPosition{Line: r.End.Line, Character: r.End.Character},
	}
}

// locations keeps the locations inside folder (as relative paths) and counts
// the rest; one with an invalid range is dropped and counted too.
func (s *Service) locations(folder string, locs []lsp.Location) remoteproto.LocationsResult {
	out := remoteproto.LocationsResult{Locations: []remoteproto.Location{}}
	for _, l := range locs {
		rel, ok := Rel(folder, l.Path)
		r := rng(l.Range)
		if !ok || r.Check() != nil {
			out.Outside++
			continue
		}
		if len(out.Locations) >= remoteproto.MaxLocations {
			out.Truncated = true
			break
		}
		out.Locations = append(out.Locations, remoteproto.Location{Path: rel, Range: r, Preview: clean(l.Preview, remoteproto.MaxCodeText)})
	}
	return out
}

func (s *Service) format(ctx context.Context, p remoteproto.FormatParams) (any, error) {
	abs, err := s.doc(p.Folder, p.Path)
	if err != nil {
		return nil, err
	}
	edits, err := s.langs.Format(ctx, abs, p.TabSize, p.InsertSpaces)
	if err != nil {
		return nil, failure(err)
	}
	if len(edits) > remoteproto.MaxEdits {
		return nil, &Error{Code: remoteproto.CodeTooLarge, Msg: "the formatter's answer is too large to send"}
	}
	out := remoteproto.FormatResult{Edits: make([]remoteproto.TextEdit, 0, len(edits))}
	total := 0
	for _, e := range edits {
		te, ok := textEdit(e)
		if !ok {
			return nil, refused("the formatter returned an invalid edit")
		}
		total += len(te.NewText)
		if total > remoteproto.MaxEdit {
			return nil, &Error{Code: remoteproto.CodeTooLarge, Msg: "the formatter's answer is too large to send"}
		}
		out.Edits = append(out.Edits, te)
	}
	return out, nil
}

// previewAllowed: a location's preview is read only from a file inside the
// folder of an open document.
func (s *Service) previewAllowed(path string) bool {
	for _, f := range s.openFolders() {
		if _, ok := Rel(f, path); ok {
			return true
		}
	}
	return false
}

func (s *Service) openFolders() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	seen := map[string]bool{}
	var out []string
	for k := range s.docs {
		if !seen[k.folder] {
			seen[k.folder] = true
			out = append(out, k.folder)
		}
	}
	return out
}

// onStatus forwards a server's state for a folder of this session.
func (s *Service) onStatus(st lsp.Status) {
	s.mu.Lock()
	_, ours := s.servers[serverKey{st.Root, st.Language}]
	closed := s.closed
	s.mu.Unlock()
	if !ours || closed {
		return
	}
	w := status(st)
	s.cfg.Notify(remoteproto.NotifyLSPStatus, remoteproto.StatusNotice{Folder: st.Root, Language: w.Language, State: w.State, Message: w.Message})
}

// onDiagnostics merges a server's diagnostics for an open document of this
// session and still inside its folder; those of any other file are dropped.
func (s *Service) onDiagnostics(path string, diags []lsp.Diagnostic) {
	s.mu.Lock()
	dk, ok := s.byAbs[path]
	if !ok {
		folders := map[string]bool{}
		for k := range s.docs {
			folders[k.folder] = true
		}
		s.mu.Unlock()
		for f := range folders {
			if rel, found := Rel(f, path); found {
				s.mu.Lock()
				if _, open := s.docs[docKey{f, rel}]; open {
					dk, ok = docKey{f, rel}, true
				}
				s.mu.Unlock()
				if ok {
					break
				}
			}
		}
		s.mu.Lock()
	}
	if ok {
		// A document opened before its path became a link to outside the
		// folder (or into .git) gets no diagnostics relayed either.
		folder, rel := dk.folder, dk.rel
		s.mu.Unlock()
		if r, found := Rel(folder, path); !found || r != rel {
			return
		}
		s.mu.Lock()
	}
	if !ok || s.closed {
		s.mu.Unlock()
		return
	}
	if _, open := s.docs[dk]; !open {
		s.mu.Unlock()
		return
	}
	d := s.diags[dk]
	if d == nil {
		d = &diagState{}
		s.diags[dk] = d
	}
	d.pending, d.has = wireDiagnostics(diags), true
	now := s.clock.Now()
	if wait := remoteproto.DiagnosticsEvery - now.Sub(d.last); !d.last.IsZero() && wait > 0 {
		if !d.timer {
			d.timer = true
			go s.flushLater(dk, d, wait)
		}
		s.mu.Unlock()
		return
	}
	s.flushLocked(dk, d, now)
}

// flushLocked sends d's pending diagnostics and releases s.mu.
func (s *Service) flushLocked(dk docKey, d *diagState, now time.Time) {
	notice := remoteproto.DiagnosticsNotice{Folder: dk.folder, Path: dk.rel, Diagnostics: d.pending}
	d.pending, d.has, d.last = nil, false, now
	s.mu.Unlock()
	s.cfg.Notify(remoteproto.NotifyDiagnostics, notice)
}

func (s *Service) flushLater(dk docKey, d *diagState, wait time.Duration) {
	select {
	case <-s.clock.After(wait):
	case <-s.done:
		return
	}
	s.mu.Lock()
	d.timer = false
	if s.closed || s.diags[dk] != d || !d.has {
		s.mu.Unlock()
		return
	}
	s.flushLocked(dk, d, s.clock.Now())
}

func wireDiagnostics(diags []lsp.Diagnostic) []remoteproto.Diagnostic {
	out := make([]remoteproto.Diagnostic, 0, min(len(diags), remoteproto.MaxDiagnostics))
	for _, d := range diags {
		if len(out) >= remoteproto.MaxDiagnostics {
			break
		}
		r := rng(d.Range)
		if r.Check() != nil {
			continue
		}
		sev := d.Severity
		if sev < 1 || sev > 4 {
			sev = 1
		}
		out = append(out, remoteproto.Diagnostic{Range: r, Severity: sev, Message: clean(d.Message, remoteproto.MaxCodeText), Source: clean(d.Source, 200)})
	}
	return out
}
