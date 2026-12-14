// Command notes is an example Flint extension with declarative views: a list
// panel of notes with a New button in its toolbar and a filter, and a form tab
// per note (title and text, saved with the Save shortcut). Flint draws both
// from the answers to view/resolve; a click on a note runs the
// example.notes.open command, which opens its tab with window/openTab; a
// change sends view/refresh so the list shows it. Notes live in memory.
//
// Build it next to its manifest and install the folder from Flint
// (Install Extension from Folder…):
//
//	go build -o notes .
package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"
)

const (
	listView = "example.notes.list"
	noteView = "example.notes.note"

	// maxText is the longest note Flint lets a multiline field hold.
	maxText = 262144
)

type note struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Text  string `json:"text"`
}

type ext struct {
	c *conn

	mu    sync.Mutex
	notes []note
	next  int
}

func main() {
	log.SetFlags(0)
	log.SetPrefix("notes: ")
	e := newExt(newConn(os.Stdout))
	if err := e.c.serve(os.Stdin, e.handle, func(string, json.RawMessage) {}); err != nil {
		log.Fatal(err)
	}
}

func newExt(c *conn) *ext {
	return &ext{c: c, notes: []note{{ID: "1", Title: "Welcome", Text: "Notes are a list panel and form tabs drawn by Flint.\nEdit this one and press ⌘S (Ctrl+S) to save it."}}, next: 2}
}

func (e *ext) handle(method string, params json.RawMessage) (any, error) {
	switch method {
	case "initialize":
		return map[string]any{"contract": 2, "capabilities": map[string]any{}}, nil
	case "shutdown":
		return nil, nil
	case "command/execute":
		var p struct {
			ID   string `json:"id"`
			Args struct {
				ID string `json:"id"`
			} `json:"args"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		switch p.ID {
		case "example.notes.new":
			return nil, e.open(e.add())
		case "example.notes.open":
			n, ok := e.find(p.Args.ID)
			if !ok {
				return nil, errors.New("choose a note in the Notes panel")
			}
			return nil, e.open(n)
		}
		return nil, &rpcError{Code: -32602, Message: "unknown command " + p.ID}
	case "view/resolve":
		var p struct {
			View string `json:"view"`
			Key  string `json:"key"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		if p.View == listView {
			return e.list(), nil
		}
		return e.form(p.Key), nil
	case "view/action":
		var p struct {
			View   string `json:"view"`
			Item   string `json:"item"`
			Action string `json:"action"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return nil, e.action(p.Item, p.Action)
	case "form/submit":
		var p struct {
			Key    string `json:"key"`
			Values struct {
				Title string `json:"title"`
				Text  string `json:"text"`
			} `json:"values"`
		}
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		return e.save(p.Key, p.Values.Title, p.Values.Text)
	}
	return nil, &rpcError{Code: -32601, Message: "method not found: " + method}
}

// list is the panel: a toolbar with New and a filter (Flint filters the
// loaded items itself), and one item per note; a click opens it.
func (e *ext) list() any {
	e.mu.Lock()
	defer e.mu.Unlock()
	items := []any{}
	for _, n := range e.notes {
		items = append(items, map[string]any{
			"id": n.ID, "label": n.Title, "description": firstLine(n.Text), "tooltip": preview(n.Text), "icon": "pencil",
			"command": map[string]any{"id": "example.notes.open", "args": map[string]string{"id": n.ID}},
			"actions": []any{
				map[string]any{"id": "open", "label": "Open"},
				map[string]any{"id": "delete", "label": "Delete", "separator": true, "danger": true},
			},
		})
	}
	return map[string]any{"kind": "list",
		"toolbar": []any{
			map[string]any{"id": "new", "type": "button", "label": "New Note", "icon": "plus"},
			map[string]any{"id": "filter", "type": "filter", "label": "Filter notes"},
		},
		"items": items,
	}
}

// form is a note's tab: its title becomes the tab's, the text field holds
// up to 256 KiB, and the Save shortcut submits.
func (e *ext) form(key string) any {
	n, ok := e.find(key)
	if !ok {
		return map[string]any{"kind": "message", "text": "This note no longer exists (notes are kept in memory until the extension stops)."}
	}
	return map[string]any{"kind": "form", "title": n.Title, "submit": "Save", "save": true,
		"fields": []any{
			map[string]any{"id": "title", "type": "string", "title": "Title", "maxLength": 200, "required": true, "value": n.Title},
			map[string]any{"id": "text", "type": "string", "title": "Text", "multiline": true, "maxLength": maxText, "value": n.Text},
		}}
}

func (e *ext) action(item, action string) error {
	switch {
	case item == "" && action == "new":
		return e.open(e.add())
	case action == "open":
		n, ok := e.find(item)
		if !ok {
			return fmt.Errorf("no note %q", item)
		}
		return e.open(n)
	case action == "delete":
		n, ok := e.find(item)
		if !ok {
			return fmt.Errorf("no note %q", item)
		}
		// Flint draws "danger" entries in red but asks nothing: the extension asks.
		var answer struct {
			Action string `json:"action"`
		}
		if err := e.c.call("window/showMessageRequest", map[string]any{"type": "warning", "message": "Delete the note “" + n.Title + "”?", "actions": []string{"Delete"}}, &answer); err != nil {
			return err
		}
		if answer.Action != "Delete" {
			return nil
		}
		e.mu.Lock()
		e.notes = slices.DeleteFunc(e.notes, func(x note) bool { return x.ID == item })
		e.mu.Unlock()
		e.refresh(item)
		return nil
	}
	return &rpcError{Code: -32602, Message: "unknown action " + action}
}

// save takes a submitted note; Flint has already checked the fields' rules.
func (e *ext) save(key, title, text string) (any, error) {
	if strings.TrimSpace(title) == "" {
		return map[string]any{"errors": map[string]string{"title": "is required"}}, nil
	}
	e.mu.Lock()
	i := slices.IndexFunc(e.notes, func(n note) bool { return n.ID == key })
	if i >= 0 {
		e.notes[i].Title, e.notes[i].Text = title, text
	}
	e.mu.Unlock()
	if i < 0 {
		return map[string]any{"error": "This note no longer exists."}, nil
	}
	log.Printf("saved note %s", key)
	e.refresh("")
	return map[string]any{"message": "Saved."}, nil
}

// refresh makes Flint resolve the list again, and a deleted note's tab.
func (e *ext) refresh(deleted string) {
	e.c.notify("view/refresh", map[string]any{"view": listView})
	if deleted != "" {
		e.c.notify("view/refresh", map[string]any{"view": noteView, "key": deleted})
	}
}

func (e *ext) add() note {
	e.mu.Lock()
	n := note{ID: strconv.Itoa(e.next), Title: "Note " + strconv.Itoa(e.next)}
	e.next++
	e.notes = append(e.notes, n)
	e.mu.Unlock()
	e.refresh("")
	return n
}

func (e *ext) find(id string) (note, bool) {
	e.mu.Lock()
	defer e.mu.Unlock()
	i := slices.IndexFunc(e.notes, func(n note) bool { return n.ID == id })
	if i < 0 {
		return note{}, false
	}
	return e.notes[i], true
}

// open shows the note's tab (window/openTab: Flint opens or focuses it).
func (e *ext) open(n note) error {
	return e.c.call("window/openTab", map[string]any{"view": noteView, "key": n.ID, "title": n.Title}, nil)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return truncate(line, 80)
}

// preview is the first lines of a note, for the item's tooltip (Flint keeps
// its line breaks).
func preview(s string) string {
	lines := strings.Split(s, "\n")
	if len(lines) > 8 {
		lines = append(lines[:8], "…")
	}
	return truncate(strings.Join(lines, "\n"), 1000)
}

func truncate(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
