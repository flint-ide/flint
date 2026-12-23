package dap

import (
	"context"
	"fmt"
	"path/filepath"
)

// capabilities are the parts of an adapter's initialize answer that say what a
// breakpoint may carry.
type capabilities struct {
	Conditional    bool `json:"supportsConditionalBreakpoints"`
	HitConditional bool `json:"supportsHitConditionalBreakpoints"`
	LogPoints      bool `json:"supportsLogPoints"`
}

// refusal says why an adapter with these capabilities can't take bp ("" when
// it can). Such a breakpoint is not sent at all: without its condition or
// message the program would stop where the user asked it not to.
func (c capabilities) refusal(bp SourceBreakpoint) string {
	switch {
	case bp.LogMessage != "" && !c.LogPoints:
		return "this debugger doesn't support logpoints"
	case bp.Condition != "" && !c.Conditional:
		return "this debugger doesn't support conditions on breakpoints"
	case bp.HitCondition != "" && !c.HitConditional:
		return "this debugger doesn't support hit counts on breakpoints"
	}
	return ""
}

// EventBreakpoints is Flint's own event (no adapter sends it): what the
// adapter didn't set in one file. It comes with every setBreakpoints, those
// before launch included, and replaces what the last one said about the file.
const EventBreakpoints = "breakpoints"

// RejectedBreakpoints is the body of EventBreakpoints.
type RejectedBreakpoints struct {
	Path     string               `json:"path"`
	Rejected []RejectedBreakpoint `json:"rejected"`
}

// RejectedBreakpoint is a requested breakpoint (by its line) and why it isn't
// set. A "breakpoint" event with the same ID may still verify it later.
type RejectedBreakpoint struct {
	ID      int    `json:"id,omitempty"`
	Line    int    `json:"line"`
	Message string `json:"message"`
}

// setBreakpoints replaces the breakpoints of path on c, tells the UI about
// those that weren't set and answers one Breakpoint for each of bps.
func (s *Session) setBreakpoints(ctx context.Context, c *conn, path string, bps []SourceBreakpoint) ([]Breakpoint, error) {
	var caps capabilities
	if got := c.caps.Load(); got != nil {
		caps = *got
	}
	out := make([]Breakpoint, len(bps))
	sent := []SourceBreakpoint{} // never null on the wire
	var at []int                 // sent[i] is bps[at[i]]
	for i, bp := range bps {
		if why := caps.refusal(bp); why != "" {
			out[i] = Breakpoint{Line: bp.Line, Message: why}
			continue
		}
		sent, at = append(sent, bp), append(at, i)
	}
	// dlv keeps a breakpoint whose condition it refused and then refuses every
	// correction of it: such lines are dropped first, then set anew.
	if kept := s.withoutRefused(path, sent); len(kept) < len(sent) {
		if err := c.Request(ctx, "setBreakpoints", map[string]any{"source": Source{Path: path}, "breakpoints": kept}, nil); err != nil {
			return nil, err
		}
	}
	var res struct {
		Breakpoints []Breakpoint `json:"breakpoints"`
	}
	if err := c.Request(ctx, "setBreakpoints", map[string]any{"source": Source{Path: path}, "breakpoints": sent}, &res); err != nil {
		return nil, err
	}
	for i, b := range res.Breakpoints {
		if i >= len(at) {
			break
		}
		if s.lenient && !b.Verified {
			// js-debug answers "unbound" until the script loads, and prints a
			// condition it refuses itself.
			b.Message = ""
		}
		out[at[i]] = b
	}
	s.reportRejected(path, bps, out)
	return out, nil
}

// reportRejected emits EventBreakpoints for path and writes each reason to the
// debug console once: a breakpoint that silently does nothing looks like a
// program that never got there.
func (s *Session) reportRejected(path string, asked []SourceBreakpoint, got []Breakpoint) {
	body := RejectedBreakpoints{Path: path, Rejected: []RejectedBreakpoint{}}
	lines := map[int]bool{}
	for i, b := range got {
		if b.Verified || b.Message == "" {
			continue
		}
		lines[asked[i].Line] = true
		body.Rejected = append(body.Rejected, RejectedBreakpoint{ID: b.ID, Line: asked[i].Line, Message: b.Message})
		note := asked[i]
		note.Line = 0 // edits above move the line, and each move sets the breakpoints again
		if key := fmt.Sprintf("%s\x00%+v\x00%s", path, note, b.Message); s.firstNote(key) {
			text := fmt.Sprintf("Breakpoint %s:%d isn't set: %s\n", filepath.Base(path), asked[i].Line, b.Message)
			s.emit(Event{Name: "output", Body: mustJSON(OutputEvent{Category: "important", Output: text})})
		}
	}
	s.childMu.Lock()
	s.refused[path] = lines
	s.childMu.Unlock()
	s.emit(Event{Name: EventBreakpoints, Body: mustJSON(body)})
}

// withoutRefused is bps without the lines the adapter refused last time.
func (s *Session) withoutRefused(path string, bps []SourceBreakpoint) []SourceBreakpoint {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	kept := []SourceBreakpoint{}
	for _, bp := range bps {
		if !s.refused[path][bp.Line] {
			kept = append(kept, bp)
		}
	}
	return kept
}

// firstNote reports whether key is new to this session.
func (s *Session) firstNote(key string) bool {
	s.childMu.Lock()
	defer s.childMu.Unlock()
	if s.noted[key] {
		return false
	}
	s.noted[key] = true
	return true
}
