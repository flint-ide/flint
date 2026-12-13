package syntax

import (
	"slices"

	"flint/nativeui/editor/buffer"
)

// State is a tokenizer's state at a line boundary (inside a block comment,
// a raw string, …). Zero is the state at the start of a document.
type State uint32

// Tokenizer tokenizes one line at a time, given the state the previous line
// ended in. It appends the line's spans to out and returns them with the
// state at the end of the line.
type Tokenizer interface {
	TokenizeLine(line string, start State, out []Span) ([]Span, State)
}

type lineInfo struct {
	spans      []Span
	start, end State
	dirty      bool
}

// Incremental turns a line Tokenizer into a Highlighter. After an edit it
// re-tokenizes the changed lines, then continues while a line's start state
// differs from what it was tokenized with (an opened block comment cascades),
// and stops at the line Update asks for; the rest follows lazily when
// scrolled into view. This is the phase-0 spike's strategy: like
// CodeMirror's incremental parse in spirit (re-parse near the change, stop at
// the viewport), but there is no syntax tree, so no folding ranges, bracket
// matching or structural selection.
type Incremental struct {
	tok   Tokenizer
	src   Lines
	lines []lineInfo
	// minCheck is the first line whose spans or start state may be stale.
	minCheck int
	// maxDirty is the last line marked dirty by an edit.
	maxDirty int
}

// NewIncremental returns a Highlighter running tok.
func NewIncremental(tok Tokenizer) *Incremental { return &Incremental{tok: tok} }

// Reset implements Highlighter.
func (h *Incremental) Reset(src Lines) {
	h.src = src
	h.lines = make([]lineInfo, src.LineCount())
	for i := range h.lines {
		h.lines[i].dirty = true
	}
	h.minCheck = 0
	h.maxDirty = len(h.lines) - 1
}

// Changed implements Highlighter.
func (h *Incremental) Changed(c buffer.Change) {
	if c.New < c.Old {
		h.lines = slices.Delete(h.lines, c.Line+c.New, c.Line+c.Old)
	} else if c.New > c.Old {
		h.lines = slices.Insert(h.lines, c.Line+c.Old, make([]lineInfo, c.New-c.Old)...)
	}
	if c.New != c.Old {
		if h.maxDirty >= c.Line+c.Old {
			h.maxDirty += c.New - c.Old
		}
	}
	for i := c.Line; i < c.Line+c.New; i++ {
		h.lines[i].dirty = true
	}
	h.minCheck = min(h.minCheck, c.Line)
	h.maxDirty = max(h.maxDirty, c.Line+c.New-1)
}

// Update implements Highlighter.
func (h *Incremental) Update(upTo int) int {
	upTo = min(upTo, len(h.lines)-1)
	n := 0
	i := h.minCheck
	for ; i <= upTo; i++ {
		var start State
		if i > 0 {
			start = h.lines[i-1].end
		}
		li := &h.lines[i]
		if !li.dirty && li.start == start {
			if i > h.maxDirty {
				i = len(h.lines) // converged: nothing after this line is stale
				break
			}
			continue
		}
		li.spans, li.end = h.tok.TokenizeLine(h.src.Line(i), start, li.spans[:0])
		li.start, li.dirty = start, false
		n++
	}
	h.minCheck = i
	if h.minCheck >= len(h.lines) {
		h.maxDirty = -1
	}
	return n
}

// Spans implements Highlighter.
func (h *Incremental) Spans(line int) []Span {
	if line < 0 || line >= len(h.lines) {
		return nil
	}
	return h.lines[line].spans
}
