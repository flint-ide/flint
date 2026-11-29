package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"flint/internal/redact"
	"flint/internal/restore"
)

// SessionAPI saves and restores what was open in a project (tabs, terminals,
// agent chats) so a restart picks up where the user left off.
type SessionAPI struct {
	app *App

	mu    sync.Mutex
	notes map[string]*sessionNotes // by root: what was logged

	// limit is the largest session written; 0 means restore.MaxSize (tests
	// set a small one so a session over it is not megabytes to redact).
	limit int
}

// sizeLimit is the largest session Save writes.
func (s *SessionAPI) sizeLimit() int {
	if s.limit > 0 {
		return min(s.limit, restore.MaxSize)
	}
	return restore.MaxSize
}

// Load returns the saved session of root as JSON, "" when there is none or it
// cannot be read (a broken file must never block opening the project).
func (s *SessionAPI) Load(root string) string {
	data, err := s.app.sessions.Load(root)
	if err != nil {
		log.Printf("session: load %s: %v", root, err)
		return ""
	}
	return data
}

// SessionSaveResult says whether a session was written. A session over the
// limit is a result, not an error: Wails logs every error a bound method
// returns, and the autosave would repeat it every few seconds.
type SessionSaveResult struct {
	Saved bool `json:"saved"`
	Size  int  `json:"size"`  // bytes after redaction
	Limit int  `json:"limit"` // restore.MaxSize
}

// sessionNotes remembers per root what was logged, so the log says once that
// a session is being shortened or cannot be saved instead of on every save.
type sessionNotes struct {
	shortened bool
	refused   bool
}

// Save stores the session of root; data is a JSON document owned by the UI.
// Terminal scrollback in it may show tokens or passwords: credentials are
// removed from every string value before the file is written. A session over
// restore.MaxSize is not written (the last saved one is kept) and returns
// Saved: false; the frontend fits the session under the limit before sending
// it, so this is the hard bound behind it.
func (s *SessionAPI) Save(root, data string) (SessionSaveResult, error) {
	out, fit := redactSession(data)
	res := SessionSaveResult{Size: len(out), Limit: s.sizeLimit()}
	var err error
	if len(out) > res.Limit {
		err = restore.ErrTooLarge
	} else {
		err = s.app.sessions.Save(root, out)
	}
	if errors.Is(err, restore.ErrTooLarge) {
		if s.note(root, func(n *sessionNotes) bool { first := !n.refused; n.refused = true; return first }) {
			log.Printf("session: %s not saved: %d bytes, limit %d; the last saved session is kept", root, res.Size, res.Limit)
		}
		return res, nil
	}
	if err != nil {
		return res, err
	}
	res.Saved = true
	if s.note(root, func(n *sessionNotes) bool {
		first := fit != nil && !n.shortened
		*n = sessionNotes{shortened: fit != nil}
		return first
	}) {
		log.Printf("session: %s shortened to fit %d MB: %d chats, %d terminals", root, restore.MaxSize>>20, fit.Chats, fit.Terminals)
	}
	return res, nil
}

// note updates root's log state under the lock; it returns what change
// returns (whether to log).
func (s *SessionAPI) note(root string, change func(*sessionNotes) bool) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.notes == nil {
		s.notes = map[string]*sessionNotes{}
	}
	n := s.notes[root]
	if n == nil {
		n = &sessionNotes{}
		s.notes[root] = n
	}
	return change(n)
}

// sessionFit is what the frontend removed to fit the session (the top-level
// "fitted" field); only these two counts are read, for a log line.
type sessionFit struct {
	Chats     int `json:"chats"`
	Terminals int `json:"terminals"`
}

// redactSession removes credentials from the string values of a JSON document
// (keys and structure stay) and returns it with the frontend's fit, if any.
// It is encoded without HTML escaping, so code full of <, > and & is not made
// larger than the frontend measured it. Invalid JSON is returned unchanged
// (and refused by the store).
func redactSession(data string) (string, *sessionFit) {
	var doc any
	if json.Unmarshal([]byte(data), &doc) != nil {
		return data, nil
	}
	var fit *sessionFit
	if m, ok := doc.(map[string]any); ok {
		if f, ok := m["fitted"].(map[string]any); ok {
			c, _ := f["chats"].(float64)
			t, _ := f["terminals"].(float64)
			fit = &sessionFit{Chats: int(c), Terminals: int(t)}
		}
	}
	var walk func(v any) any
	walk = func(v any) any {
		switch x := v.(type) {
		case string:
			return redact.Secrets(x)
		case []any:
			for i := range x {
				x[i] = walk(x[i])
			}
		case map[string]any:
			for k := range x {
				x[k] = walk(x[k])
			}
		}
		return v
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if enc.Encode(walk(doc)) != nil {
		return data, fit
	}
	return strings.TrimSuffix(buf.String(), "\n"), fit
}

// Forget drops the saved session of root (and what was logged about it).
func (s *SessionAPI) Forget(root string) error {
	s.mu.Lock()
	delete(s.notes, root)
	s.mu.Unlock()
	return s.app.sessions.Forget(root)
}

// Exists reports whether path is an existing directory (used to skip restoring
// terminals whose folder is gone).
func (s *SessionAPI) Exists(path string) bool {
	if !filepath.IsAbs(path) {
		return false
	}
	info, err := os.Stat(path)
	return err == nil && info.IsDir()
}
