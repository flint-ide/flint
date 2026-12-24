package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// CodeLens is a line of text a server shows next to a declaration, with
// something to do when it is clicked.
type CodeLens struct {
	// ID names it in RunCodeLens and CodeLensUsages; 0 for one that is only text.
	ID       int      `json:"id"`
	Position Position `json:"position"`
	Title    string   `json:"title"`
	// Action is what a click does: LensRun, LensUsages or nothing.
	Action string `json:"action"`
}

// What a code lens does.
const (
	LensRun    = "run"    // RunCodeLens has the server run its command
	LensUsages = "usages" // CodeLensUsages lists the places it counts
)

// Bounds on code lenses.
const (
	maxLenses     = 5000 // of one document
	maxLensAnswer = 100  // in one answer to the editor
	maxLensTitle  = 80
	maxLensUsages = 5000
)

const keptLenses = "codeLens"

// documentLenses are a document's lenses as the server listed them: the
// protocol has no way to ask for a range, and a lens gets its text only when
// it is resolved. Never changed in place.
type documentLenses struct {
	srv     *server
	version int
	items   []wireLens
}

type wireLens struct {
	Range    *Range          `json:"range"`
	Command  *lensCommand    `json:"command"`
	raw      json.RawMessage // what codeLens/resolve wants back
	resolved bool
}

type lensCommand struct {
	Title     string          `json:"title"`
	Command   string          `json:"command"`
	Arguments json.RawMessage `json:"arguments"`
}

// CodeLenses returns the lenses of a range (the visible lines). ok is false
// when the server has none to offer. Only those are resolved: a server that
// counts references does it for each.
func (m *Manager) CodeLenses(ctx context.Context, path string, rng Range) (lenses []CodeLens, ok bool, err error) {
	const capability = "codeLensProvider"
	lenses = []CodeLens{}
	ok, err = m.draw(ctx, path, KindCodeLens, capability, func(ctx context.Context, srv *server) error {
		lenses = []CodeLens{}
		doc, err := m.documentLenses(ctx, path, srv)
		if err != nil {
			return err
		}
		resolve := srv.canSub(capability, "resolveProvider")
		commands := srv.commands()
		all := slices.Clone(doc.items)
		var items []json.RawMessage
		for i := range all {
			l := &all[i]
			if l.Range.Start.Line < rng.Start.Line || l.Range.Start.Line > rng.End.Line {
				continue
			}
			if len(lenses) == maxLensAnswer {
				break
			}
			if l.Command == nil && resolve && !l.resolved {
				var full wireLens
				if err := srv.conn.Call(ctx, "codeLens/resolve", l.raw, &full); err != nil {
					var rpc *RPCError
					if !errors.As(err, &rpc) || rpc.Code == codeContentModified || rpc.Code == codeServerCancelled {
						return err
					}
					// It can't be resolved, which must not hide the others.
				}
				l.Command, l.resolved = full.Command, true
			}
			lens, item := decodeLens(*l, commands)
			if lens.Title != "" {
				lenses = append(lenses, lens)
				items = append(items, item)
			}
		}
		if ctx.Err() != nil {
			return ctx.Err() // a newer list is on its way: keep its ids, not these
		}
		m.mu.Lock()
		if d := m.docs[path]; d != nil && d.lenses == doc {
			d.lenses = &documentLenses{srv: doc.srv, version: doc.version, items: all}
		}
		m.mu.Unlock()
		for i, id := range m.keep(path, keptLenses, srv, items) {
			lenses[i].ID = id
		}
		return nil
	})
	return lenses, ok, err
}

// documentLenses returns the document's lenses, from what is kept when the
// text is the same.
func (m *Manager) documentLenses(ctx context.Context, path string, srv *server) (*documentLenses, error) {
	m.mu.Lock()
	doc := m.docs[path]
	if doc == nil {
		m.mu.Unlock()
		return &documentLenses{}, nil
	}
	have, version := doc.lenses, doc.version
	m.mu.Unlock()
	if have != nil && have.srv == srv && have.version == version {
		return have, nil
	}
	var raw []json.RawMessage
	if err := m.request(ctx, path, "textDocument/codeLens", map[string]any{"textDocument": map[string]any{"uri": PathToURI(path)}}, &raw); err != nil {
		return nil, err
	}
	fresh := &documentLenses{srv: srv, version: version}
	for _, r := range raw {
		var l wireLens
		if json.Unmarshal(r, &l) == nil && l.Range != nil && len(fresh.items) < maxLenses {
			l.raw = r
			fresh.items = append(fresh.items, l)
		}
	}
	m.mu.Lock()
	doc.lenses = fresh
	m.mu.Unlock()
	return fresh, nil
}

// decodeLens says what a lens shows and does, and what to keep for its click.
// A command the server doesn't list as its own is for the editor to know
// (rust-analyzer's "Run", say); Flint knows the one that shows references and
// leaves the others out rather than guess.
func decodeLens(l wireLens, commands []string) (lens CodeLens, item json.RawMessage) {
	if l.Command == nil {
		return lens, nil
	}
	title := strings.Join(strings.Fields(l.Command.Title), " ")
	if short := []rune(title); len(short) > maxLensTitle {
		title = string(short[:maxLensTitle-1]) + "…"
	}
	lens = CodeLens{Position: l.Range.Start, Title: title}
	switch name := l.Command.Command; {
	case name == "":
		return lens, nil
	case slices.Contains(commands, name):
		lens.Action = LensRun
	case name == "editor.action.showReferences":
		if len(lensLocations(l.Command.Arguments)) == 0 {
			return lens, nil // "0 references": nothing to open
		}
		lens.Action = LensUsages
	default:
		return CodeLens{}, nil
	}
	item, _ = json.Marshal(l.Command)
	return lens, item
}

// lensLocations are the places in the arguments of
// editor.action.showReferences: a document, a position and the locations.
func lensLocations(arguments json.RawMessage) []Location {
	var args []json.RawMessage
	if json.Unmarshal(arguments, &args) != nil || len(args) < 3 {
		return nil
	}
	locations := decodeLocations(args[2])
	return locations[:min(len(locations), maxLensUsages)]
}

// CodeLensUsages returns the places a lens with LensUsages counts.
func (m *Manager) CodeLensUsages(path string, id int) ([]Location, error) {
	it, err := m.keptItem(path, keptLenses, id)
	if err != nil {
		return []Location{}, err
	}
	var cmd lensCommand
	if err := json.Unmarshal(it.raw, &cmd); err != nil {
		return []Location{}, err
	}
	return m.withPreviews(lensLocations(cmd.Arguments)), nil
}

// LensResult is how the command of a code lens ended.
type LensResult struct {
	Edit WorkspaceEdit `json:"edit"`
	// Running: the server answered without a word about it, so the command may
	// go on; OnMessage hears the server's next one.
	Running bool `json:"running"`
}

// RunCodeLens has the server run the command of a lens CodeLenses listed and
// returns the edits it asked for, like ApplyCodeAction.
//
// A lens can run the project's code (gopls runs `go generate`), so it is
// refused in a folder that isn't trusted.
func (m *Manager) RunCodeLens(ctx context.Context, path string, id int) (LensResult, error) {
	none := LensResult{Edit: WorkspaceEdit{Files: []FileEdit{}}}
	it, err := m.keptItem(path, keptLenses, id)
	if err != nil {
		return none, err
	}
	if m.Trusted != nil && !m.Trusted(it.srv.root) {
		return none, fmt.Errorf("Restricted Mode: this can run the folder's own code. To use it, %s", UITrustAction)
	}
	var cmd lensCommand
	if err := json.Unmarshal(it.raw, &cmd); err != nil {
		return none, err
	}
	if !slices.Contains(it.srv.commands(), cmd.Command) {
		return none, errOutOfDate // taken back since it was listed
	}
	// Edits queued before this request must reach the server first.
	if err := it.srv.out.barrier(ctx); err != nil {
		return none, err
	}
	answered, finish := it.srv.startLens(cmd.Title)
	edit, err := m.runCommand(ctx, it.srv, cmd.Command, cmd.Arguments, answered)
	said, running := finish(err != nil || len(edit.Files) > 0)
	if err != nil {
		return none, fmt.Errorf("%s: %w", cmd.Title, err)
	}
	if said != nil && m.OnMessage != nil {
		m.OnMessage(*said)
	}
	return LensResult{Edit: edit, Running: running}, nil
}
