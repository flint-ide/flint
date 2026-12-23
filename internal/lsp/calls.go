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

type wireCallItem struct {
	Name           string `json:"name"`
	Detail         string `json:"detail"`
	Kind           int    `json:"kind"`
	URI            string `json:"uri"`
	SelectionRange *Range `json:"selectionRange"`
}

// callItem decodes a server's item; ok is false for one that names no file.
func callItem(raw json.RawMessage) (item CallItem, ok bool) {
	var w wireCallItem
	if json.Unmarshal(raw, &w) != nil || w.Name == "" || w.SelectionRange == nil {
		return item, false
	}
	path := URIToPath(w.URI)
	return CallItem{
		Name: clip(w.Name, maxNameLen), Detail: clip(w.Detail, maxCallDetail), Kind: w.Kind,
		Definition: Location{Path: path, Range: *w.SelectionRange}, Sites: []Location{},
	}, path != ""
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

// CallHierarchy starts a hierarchy at the function at pos (several for
// overloads, none when there is no function). It replaces the one started
// before in path, whose ids stop working.
func (m *Manager) CallHierarchy(ctx context.Context, path string, pos Position) ([]CallItem, error) {
	srv, err := m.serverFor(ctx, path)
	if err != nil {
		return []CallItem{}, err
	}
	if !srv.can("callHierarchyProvider") {
		return []CallItem{}, unsupported(srv.language, "show a call hierarchy")
	}
	var raw []json.RawMessage
	if err := m.request(ctx, path, "textDocument/prepareCallHierarchy", positionParams(path, pos), &raw); err != nil {
		return []CallItem{}, err
	}
	out := []CallItem{}
	items := []json.RawMessage{}
	for _, r := range raw {
		if item, ok := callItem(r); ok && len(out) < maxCallItems {
			out = append(out, item)
			items = append(items, r)
		}
	}
	for i, id := range m.keep(path, keptCalls, srv, items) {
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
	method := "callHierarchy/incomingCalls"
	if outgoing {
		method = "callHierarchy/outgoingCalls"
	}
	// Edits queued before this request must reach the server first.
	if err := parent.srv.out.barrier(ctx); err != nil {
		return none, err
	}
	var raw []struct {
		From       json.RawMessage `json:"from"`
		To         json.RawMessage `json:"to"`
		FromRanges []Range         `json:"fromRanges"`
	}
	if err := parent.srv.conn.Call(ctx, method, map[string]any{"item": parent.raw}, &raw); err != nil {
		return none, err
	}
	caller, _ := callItem(parent.raw)
	list := none
	items := []json.RawMessage{}
	for _, call := range raw {
		wire := call.From
		if outgoing {
			wire = call.To
		}
		item, ok := callItem(wire)
		if !ok {
			continue
		}
		list.Total++
		if len(list.Items) == maxCallItems {
			continue
		}
		in := item.Definition.Path
		if outgoing {
			in = caller.Definition.Path
		}
		seen := map[Range]bool{} // some servers list a call twice
		for _, rng := range call.FromRanges {
			if !seen[rng] && len(item.Sites) < maxCallSites {
				seen[rng] = true
				item.Sites = append(item.Sites, Location{Path: in, Range: rng})
			}
		}
		list.Items = append(list.Items, item)
		if strings.HasPrefix(filepath.Base(parent.srv.cmd.Path), "vtsls") {
			wire = withDataOf(wire, parent.raw)
		}
		items = append(items, wire)
	}
	ids, err := m.keepMore(path, keptCalls, parent.srv, items, maxKeptCalls)
	if err != nil {
		return none, err
	}
	var sites []Location
	for i := range list.Items {
		list.Items[i].ID = ids[i]
		sites = append(sites, list.Items[i].Sites...)
	}
	sites = m.withPreviews(sites) // together, so a file is read once
	for i := range list.Items {
		n := copy(list.Items[i].Sites, sites)
		sites = sites[n:]
	}
	return list, nil
}
