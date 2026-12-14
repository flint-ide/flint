// Package sessiontest records what areas publish for the session
// (session.Kind, session.Part) and runs it without the platform area, for
// the areas' tests.
package sessiontest

import (
	"encoding/json"
	"sync"
	"testing"

	"flint/nativeui/session"
	"flint/nativeui/shell"
	"flint/nativeui/shell/shelltest"
)

// Rec holds what was published.
type Rec struct {
	mu    sync.Mutex
	kinds []session.Kind
	parts []session.Part
}

// Record subscribes to the session's registrations; call it before the
// area installs.
func Record(s *shell.Shell) *Rec {
	r := &Rec{}
	shell.Subscribe(s.Bus, func(k session.Kind) { r.mu.Lock(); r.kinds = append(r.kinds, k); r.mu.Unlock() })
	shell.Subscribe(s.Bus, func(p session.Part) { r.mu.Lock(); r.parts = append(r.parts, p); r.mu.Unlock() })
	return r
}

// Wait waits until kinds Kinds and parts Parts were published.
func (r *Rec) Wait(t testing.TB, h *shelltest.Host, kinds, parts int) {
	t.Helper()
	h.Eventually(t, func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		return len(r.kinds) >= kinds && len(r.parts) >= parts
	})
}

// Parts are the Parts published.
func (r *Rec) Parts() []session.Part {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]session.Part(nil), r.parts...)
}

// Save asks the Kinds about the open tabs, in order, and returns the saved
// tabs as JSON. Call it on the UI goroutine (h.Do).
func (r *Rec) Save(s *shell.Shell, f session.Folders) []string {
	r.mu.Lock()
	kinds := append([]session.Kind(nil), r.kinds...)
	r.mu.Unlock()
	var out []string
	for _, id := range s.Tabs() {
		t, _ := s.Tab(id)
		for _, k := range kinds {
			if k.Tab != t.Kind || k.Save == nil {
				continue
			}
			if p := k.Save(t, f); p != nil {
				if v := p(); v != nil {
					raw, _ := json.Marshal(v)
					out = append(out, string(raw))
				}
				break
			}
		}
	}
	return out
}

// Restore restores saved tabs (JSON) as the platform area does: Prepare
// for each Kind, then Restore in order, then the tab of index active is
// activated. It returns
// the tab ids. Call it on the UI goroutine (h.Do).
func (r *Rec) Restore(s *shell.Shell, tabs []string, f session.Folders, active int) []string {
	r.mu.Lock()
	kinds := append([]session.Kind(nil), r.kinds...)
	r.mu.Unlock()
	kindOf := func(raw json.RawMessage) int { return session.Match(kinds, raw) }
	mine := map[int][]json.RawMessage{}
	for _, t := range tabs {
		if i := kindOf(json.RawMessage(t)); i >= 0 {
			mine[i] = append(mine[i], json.RawMessage(t))
		}
	}
	prep := map[int]any{}
	for i, ts := range mine {
		if kinds[i].Prepare != nil {
			prep[i] = kinds[i].Prepare(ts, f)
		}
	}
	ids := make([]string, len(tabs))
	for n, t := range tabs {
		if i := kindOf(json.RawMessage(t)); i >= 0 {
			ids[n] = kinds[i].Restore(json.RawMessage(t), prep[i], f)
		}
	}
	if active >= 0 && active < len(ids) && ids[active] != "" {
		s.ActivateTab(ids[active])
	}
	return ids
}
