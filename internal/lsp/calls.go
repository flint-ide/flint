package lsp

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
)

// CallItem is a function of a call hierarchy; ID asks for its own callers or
// calls with Calls.
type CallItem struct {
	ID     int    `json:"id"`
	Name   string `json:"name"`
	Detail string `json:"detail"`
	Kind   int    `json:"kind"`
	// Definition is the function's name where it is declared.
	Definition Location `json:"definition"`
	// Sites are the places of the calls: in this function for a caller, in the
	// function that was asked about for a call it makes.
	Sites []Location `json:"sites"`
}

// CallList is one level of a call hierarchy.
type CallList struct {
	Items []CallItem `json:"items"`
	// Total counts the functions the server found; Items may hold fewer.
	Total int `json:"total"`
}

// Bounds on a call hierarchy.
const (
	maxCallItems  = 500  // in one level
	maxCallSites  = 100  // of one function
	maxKeptCalls  = 5000 // functions of one open hierarchy
	maxCallDetail = 200
)

const keptCalls = "call"

// Function is a function of a call hierarchy with what its server wants back
// to be asked about it.
type Function struct {
	CallItem
	// Body is the whole declaration.
	Body Range
	raw  json.RawMessage
	srv  *server
}

type wireCallItem struct {
	Name           string `json:"name"`
	Detail         string `json:"detail"`
	Kind           int    `json:"kind"`
	URI            string `json:"uri"`
	Range          Range  `json:"range"`
	SelectionRange *Range `json:"selectionRange"`
}

// function decodes a server's item; ok is false for one that names no file.
func (s *server) function(raw json.RawMessage) (fn Function, ok bool) {
	var w wireCallItem
	if json.Unmarshal(raw, &w) != nil || w.Name == "" || w.SelectionRange == nil {
		return fn, false
	}
	path := URIToPath(w.URI)
	return Function{CallItem: CallItem{
		Name: clip(w.Name, maxNameLen), Detail: clip(w.Detail, maxCallDetail), Kind: w.Kind,
		Definition: Location{Path: path, Range: *w.SelectionRange}, Sites: []Location{},
	}, Body: w.Range, raw: raw, srv: s}, path != ""
}

// withDataOf gives a call hierarchy item without data the data of the one it
// was found through. vtsls needs that: it names the provider of an answer
// there, the same for every item, and leaves it out below the first level,
// where its next answer then fails.
func withDataOf(item, parent json.RawMessage) json.RawMessage {
	var fields, from map[string]json.RawMessage
	if json.Unmarshal(item, &fields) != nil || json.Unmarshal(parent, &from) != nil || from["data"] == nil || fields["data"] != nil {
		return item
	}
	fields["data"] = from["data"]
	if out, err := json.Marshal(fields); err == nil {
		return out
	}
	return item
}

// functionsAt are the functions at pos: several for overloads, none when
// there is no function.
func (m *Manager) functionsAt(ctx context.Context, path string, pos Position) (*server, []Function, error) {
	srv, err := m.serverFor(ctx, path)
	if err != nil {
		return nil, nil, err
	}
	if !srv.can("callHierarchyProvider") {
		return nil, nil, unsupported(srv.language, "show a call hierarchy")
	}
	var raw []json.RawMessage
	if err := m.request(ctx, path, "textDocument/prepareCallHierarchy", positionParams(path, pos), &raw); err != nil {
		return nil, nil, err
	}
	var out []Function
	for _, r := range raw {
		if fn, ok := srv.function(r); ok && len(out) < maxCallItems {
			out = append(out, fn)
		}
	}
	return srv, out, nil
}

// calls asks who calls a function or, with outgoing, what it calls. total
// counts what the server found, of which at most maxCallItems are returned.
func (s *server) calls(ctx context.Context, of json.RawMessage, outgoing bool) (out []Function, total int, err error) {
	method := "callHierarchy/incomingCalls"
	if outgoing {
		method = "callHierarchy/outgoingCalls"
	}
	// Edits queued before this request must reach the server first.
	if err := s.out.barrier(ctx); err != nil {
		return nil, 0, err
	}
	var raw []struct {
		From       json.RawMessage `json:"from"`
		To         json.RawMessage `json:"to"`
		FromRanges []Range         `json:"fromRanges"`
	}
	if err := s.conn.Call(ctx, method, map[string]any{"item": of}, &raw); err != nil {
		return nil, 0, err
	}
	asked, _ := s.function(of)
	for _, call := range raw {
		wire := call.From
		if outgoing {
			wire = call.To
		}
		fn, ok := s.function(wire)
		if !ok {
			continue
		}
		total++
		if len(out) == maxCallItems {
			continue
		}
		in := fn.Definition.Path
		if outgoing {
			in = asked.Definition.Path
		}
		seen := map[Range]bool{} // some servers list a call twice
		for _, rng := range call.FromRanges {
			if !seen[rng] && len(fn.Sites) < maxCallSites {
				seen[rng] = true
				fn.Sites = append(fn.Sites, Location{Path: in, Range: rng})
			}
		}
		if strings.HasPrefix(filepath.Base(s.program), "vtsls") {
			fn.raw = withDataOf(wire, of)
		}
		out = append(out, fn)
	}
	return out, total, nil
}

// kept takes what the UI is told about functions and what is kept of them.
func kept(fns []Function) (items []CallItem, raws []json.RawMessage) {
	items = []CallItem{}
	for _, fn := range fns {
		items = append(items, fn.CallItem)
		raws = append(raws, fn.raw)
	}
	return items, raws
}

// CallHierarchy starts a hierarchy at the function at pos (several for
// overloads, none when there is no function). It replaces the one started
// before in path, whose ids stop working.
func (m *Manager) CallHierarchy(ctx context.Context, path string, pos Position) ([]CallItem, error) {
	srv, fns, err := m.functionsAt(ctx, path, pos)
	if err != nil {
		return []CallItem{}, err
	}
	out, raws := kept(fns)
	for i, id := range m.keep(path, keptCalls, srv, raws) {
		out[i].ID = id
	}
	return out, nil
}

// Calls returns who calls the function id of path's hierarchy or, with
// outgoing, what it calls.
func (m *Manager) Calls(ctx context.Context, path string, id int, outgoing bool) (CallList, error) {
	none := CallList{Items: []CallItem{}}
	parent, err := m.keptItem(path, keptCalls, id)
	if errors.Is(err, errOutOfDate) {
		err = errors.New("this call hierarchy is out of date: open it again")
	}
	if err != nil {
		return none, err
	}
	fns, total, err := parent.srv.calls(ctx, parent.raw, outgoing)
	if err != nil {
		return none, err
	}
	items, raws := kept(fns)
	ids, err := m.keepMore(path, keptCalls, parent.srv, raws, maxKeptCalls)
	if err != nil {
		return none, err
	}
	var sites []Location
	for i := range items {
		items[i].ID = ids[i]
		sites = append(sites, items[i].Sites...)
	}
	sites = m.withPreviews(sites) // together, so a file is read once
	for i := range items {
		n := copy(items[i].Sites, sites)
		sites = sites[n:]
	}
	return CallList{Items: items, Total: total}, nil
}
