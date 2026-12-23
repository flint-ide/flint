package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

// Kinds of what the editor draws by itself from a server's answers, for the
// lines the user sees (the outline: for the file). They also name what a Refresh is about.
const (
	KindInlayHints     = "inlayHint"
	KindSemanticTokens = "semanticTokens"
	KindCodeLens       = "codeLens"
	KindOutline        = "documentSymbol"
)

// Refresh says that the answers of a kind from a language's server in a
// folder are out of date although no document changed: the server learned
// something (another file, a finished build), or can now answer at all.
type Refresh struct {
	Language string `json:"language"`
	Root     string `json:"root"`
	Kind     string `json:"kind"`
}

// drawRequest is a request in flight for one kind of drawing of a document.
type drawRequest struct{ cancel context.CancelFunc }

func (d *document) stopDrawing() {
	for _, r := range d.drawing {
		r.cancel()
	}
	d.drawing = nil
}

// retryDelay is how long a server that says its content just changed gets
// before it is asked once more.
const retryDelay = 200 * time.Millisecond

// Errors with which a server drops a request it could answer later.
const (
	codeContentModified = -32801
	codeServerCancelled = -32802
)

// draw runs fn, which asks path's server for something the editor draws by
// itself while the user types and scrolls. Nobody waits for such an answer, so
// a newer one of the same kind, an edit and closing the document cancel it.
// ok is false when there is nothing to draw and nothing to report: no server
// runs for the document (OnStatus tells when one does), it doesn't offer the
// capability (OnRefresh tells when it does), or the request was cancelled.
func (m *Manager) draw(ctx context.Context, path, kind, capability string, fn func(context.Context, *server) error) (ok bool, err error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	m.mu.Lock()
	doc := m.docs[path]
	if doc == nil {
		m.mu.Unlock()
		return false, nil
	}
	if old := doc.drawing[kind]; old != nil {
		old.cancel()
	}
	if doc.drawing == nil {
		doc.drawing = map[string]*drawRequest{}
	}
	own := &drawRequest{cancel: cancel}
	doc.drawing[kind] = own
	m.mu.Unlock()
	defer func() {
		m.mu.Lock()
		if doc.drawing[kind] == own {
			delete(doc.drawing, kind)
		}
		m.mu.Unlock()
	}()

	srv, err := m.serverFor(ctx, path)
	if err != nil {
		if errors.Is(err, context.DeadlineExceeded) {
			return false, err
		}
		return false, nil // cancelled, or no server, which the status bar explains
	}
	if !srv.can(capability) {
		return false, nil
	}
	err = fn(ctx, srv)
	var rpc *RPCError
	if errors.As(err, &rpc) && (rpc.Code == codeContentModified || rpc.Code == codeServerCancelled) {
		select {
		case <-time.After(retryDelay):
			err = fn(ctx, srv)
		case <-ctx.Done():
		}
	}
	if errors.Is(ctx.Err(), context.Canceled) {
		return false, nil
	}
	return err == nil, err
}

func rangeParams(path string, rng Range) map[string]any {
	return map[string]any{"textDocument": map[string]any{"uri": PathToURI(path)}, "range": rng}
}

// Bounds on the inlay hints of one answer.
const (
	maxInlayHints  = 2000
	maxHintLabel   = 40 // characters; the whole text is in the tooltip
	maxHintTooltip = 2000
)

// InlayHint is a short text the server shows inside a line: a parameter's
// name at an argument, the type of a variable.
type InlayHint struct {
	// ID asks for the tooltip with InlayHintTooltip; 0 when there is none to ask for.
	ID       int      `json:"id"`
	Position Position `json:"position"`
	Label    string   `json:"label"`
	Tooltip  string   `json:"tooltip"`
	// PadLeft and PadRight ask for a gap between the hint and the code.
	PadLeft  bool `json:"padLeft"`
	PadRight bool `json:"padRight"`
}

// InlayHints returns the hints of a range (the visible lines), in document
// order. ok is false when the server has none to offer.
func (m *Manager) InlayHints(ctx context.Context, path string, rng Range) (hints []InlayHint, ok bool, err error) {
	hints = []InlayHint{}
	ok, err = m.draw(ctx, path, KindInlayHints, "inlayHintProvider", func(ctx context.Context, srv *server) error {
		var raw []json.RawMessage
		if err := m.request(ctx, path, "textDocument/inlayHint", rangeParams(path, rng), &raw); err != nil {
			return err
		}
		var items []json.RawMessage
		hints, items = decodeInlayHints(raw, srv.canSub("inlayHintProvider", "resolveProvider"))
		if ctx.Err() != nil {
			return ctx.Err() // a newer list is on its way: keep its ids, not these
		}
		for i, id := range m.keep(path, KindInlayHints, srv, items) {
			hints[i].ID = id
		}
		return nil
	})
	return hints, ok, err
}

// InlayHintTooltip asks the server for the tooltip of a hint InlayHints listed.
func (m *Manager) InlayHintTooltip(ctx context.Context, path string, id int) (string, error) {
	it, err := m.keptItem(path, KindInlayHints, id)
	if err != nil {
		return "", err
	}
	var w wireInlayHint
	if err := it.srv.conn.Call(ctx, "inlayHint/resolve", it.raw, &w); err != nil {
		return "", err
	}
	_, tooltip := w.text()
	return tooltip, nil
}

type wireInlayHint struct {
	Position     *Position       `json:"position"`
	Label        json.RawMessage `json:"label"`
	Tooltip      json.RawMessage `json:"tooltip"`
	PaddingLeft  bool            `json:"paddingLeft"`
	PaddingRight bool            `json:"paddingRight"`
}

// text is the hint's label in one line and its tooltip, with what the label
// lost when it was cut.
func (w wireInlayHint) text() (label, tooltip string) {
	tooltip = markupText(w.Tooltip)
	if json.Unmarshal(w.Label, &label) != nil {
		var parts []struct {
			Value   string          `json:"value"`
			Tooltip json.RawMessage `json:"tooltip"`
		}
		_ = json.Unmarshal(w.Label, &parts)
		for _, p := range parts {
			label += p.Value
			if tooltip == "" {
				tooltip = markupText(p.Tooltip)
			}
		}
	}
	label = strings.Join(strings.Fields(label), " ")
	if short := []rune(label); len(short) > maxHintLabel {
		if tooltip == "" {
			tooltip = label
		}
		label = string(short[:maxHintLabel-1]) + "…"
	}
	return label, clip(tooltip, maxHintTooltip)
}

// decodeInlayHints returns the hints and, for those whose tooltip the server
// can still fill in, the object to resolve (nil for the others).
func decodeInlayHints(raw []json.RawMessage, resolve bool) ([]InlayHint, []json.RawMessage) {
	hints := []InlayHint{}
	items := []json.RawMessage{}
	for _, item := range raw {
		if len(hints) == maxInlayHints {
			break
		}
		var w wireInlayHint
		if json.Unmarshal(item, &w) != nil || w.Position == nil {
			continue
		}
		label, tooltip := w.text()
		if label == "" {
			continue
		}
		hints = append(hints, InlayHint{Position: *w.Position, Label: label, Tooltip: tooltip, PadLeft: w.PaddingLeft, PadRight: w.PaddingRight})
		if !resolve || tooltip != "" {
			item = nil
		}
		items = append(items, item)
	}
	return hints, items
}

// Outline returns the document's symbols for the breadcrumbs and sticky
// headers, in the server's order. Unlike DocumentSymbols, which answers a
// command, it is asked again after every pause in typing, so an edit cancels
// it and a server that has none to offer is no error (ok is false).
func (m *Manager) Outline(ctx context.Context, path string) (symbols []Symbol, ok bool, err error) {
	ok, err = m.draw(ctx, path, KindOutline, "documentSymbolProvider", func(ctx context.Context, _ *server) (err error) {
		symbols, err = m.documentSymbols(ctx, path)
		return err
	})
	return symbols, ok, err
}
