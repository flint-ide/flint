// Package vt is the screen model of Flint's native terminal: a VT emulator
// (charm.land/cvt) with scrollback, a scrollable viewport, selection, link
// lookup and resizing, fed by any byte stream. It does not depend on Gio, so
// it can be tested and benchmarked without a window; package terminal draws
// it.
//
// Rows are addressed in two ways. Viewport rows (Frame, Cursor) count from
// the top of what is shown. Absolute rows (Pos, Selection, LinkAt) count from
// the oldest scrollback line: rows 0 to ScrollbackLen-1 are the scrollback,
// the screen follows. Absolute rows stay put while output scrolls lines into
// the scrollback, until the scrollback is full (see the TODO on Write).
package vt

import (
	"image/color"
	"io"
	"strings"
	"sync"
	"sync/atomic"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// DefaultScrollback is the number of scrollback lines kept when
// Options.Scrollback is 0, as in Flint's xterm.js terminal.
const DefaultScrollback = 10000

// Minimum grid size; cvt needs at least one cell, and a one-column terminal
// is of no use.
const (
	minCols = 2
	minRows = 1
)

// Options configure a Screen.
type Options struct {
	// Scrollback is the number of lines kept above the screen; 0 means
	// DefaultScrollback.
	Scrollback int
}

// Modes are the terminal modes a program set that matter to the widget.
type Modes struct {
	// Mouse reporting: X10 (?9), normal (?1000), button-event (?1002) and
	// any-event (?1003) tracking, and the SGR encoding (?1006).
	MouseX10, MouseNormal, MouseButtonEvent, MouseAnyEvent, MouseSGR bool
	// BracketedPaste is ?2004, AppCursor is DECCKM (?1), FocusEvents ?1004.
	BracketedPaste, AppCursor, FocusEvents bool
	// AltScreen is true while the alternate screen is active.
	AltScreen bool
}

// MouseTracking reports whether the program asked for mouse events.
func (m Modes) MouseTracking() bool {
	return m.MouseX10 || m.MouseNormal || m.MouseButtonEvent || m.MouseAnyEvent
}

// Screen is a terminal screen model. It is safe for concurrent use: output is
// usually written by one goroutine while the UI takes snapshots and sends
// input from another.
//
// Input (keys, pastes, mouse reports) and the emulator's replies to queries
// (device attributes, cursor position) are written to the io.Writer given to
// New, from a goroutine of the Screen, so neither the UI nor the parser ever
// waits for the program to read its input.
type Screen struct {
	mu    sync.Mutex
	em    *cvt.Emulator
	cols  int
	rows  int
	off   int // viewport offset: lines scrolled up from the bottom
	sel   Selection
	modes Modes
	title string

	gen atomic.Uint64
	in  *inputQueue
}

// New returns a screen of cols × rows cells whose input goes to input (nil
// discards it). Close stops its goroutines.
func New(cols, rows int, input io.Writer, opt Options) *Screen {
	cols, rows = max(cols, minCols), max(rows, minRows)
	s := &Screen{cols: cols, rows: rows}
	s.em = cvt.NewEmulator(cols, rows)
	sb := opt.Scrollback
	if sb <= 0 {
		sb = DefaultScrollback
	}
	s.em.SetScrollbackSize(sb)
	// The emulator calls these from inside Write, Resize and the Send
	// methods, which all run under s.mu.
	s.em.SetCallbacks(cvt.Callbacks{
		EnableMode:  func(m ansi.Mode) { s.setMode(m, true) },
		DisableMode: func(m ansi.Mode) { s.setMode(m, false) },
		Title:       func(t string) { s.title = t },
	})
	s.in = newInputQueue(input)
	go s.in.run()
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := s.em.Read(buf)
			if n > 0 {
				s.in.push(append([]byte(nil), buf[:n]...))
			}
			if err != nil {
				s.in.close()
				return
			}
		}
	}()
	return s
}

func (s *Screen) setMode(m ansi.Mode, on bool) {
	switch m {
	case ansi.ModeMouseX10:
		s.modes.MouseX10 = on
	case ansi.ModeMouseNormal:
		s.modes.MouseNormal = on
	case ansi.ModeMouseButtonEvent:
		s.modes.MouseButtonEvent = on
	case ansi.ModeMouseAnyEvent:
		s.modes.MouseAnyEvent = on
	case ansi.ModeMouseExtSgr:
		s.modes.MouseSGR = on
	case ansi.ModeBracketedPaste:
		s.modes.BracketedPaste = on
	case ansi.ModeCursorKeys:
		s.modes.AppCursor = on
	case ansi.ModeFocusEvent:
		s.modes.FocusEvents = on
	}
}

// Close stops the screen: later writes fail with io.ErrClosedPipe and
// input is dropped. Input already queued is still delivered.
func (s *Screen) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.Close()
}

// Write parses output of the program. The lock is held for the whole of p,
// so callers that care about UI latency write in chunks (Pump uses 128 KiB).
//
// While the viewport is scrolled up it stays on the same text as new lines
// arrive.
//
// TODO(scrollback-full): once the scrollback is full, every new line drops
// the oldest one; cvt reports no count of dropped lines, so a scrolled-up
// viewport and the selection (absolute rows) then drift by the number of
// lines scrolled. xterm.js moves both. Needs a line counter in cvt's
// Scrollback (or our own scrollback).
func (s *Screen) Write(p []byte) (int, error) {
	s.mu.Lock()
	before := s.em.ScrollbackLen()
	n, err := s.em.Write(p)
	if s.off > 0 {
		if grown := s.em.ScrollbackLen() - before; grown > 0 {
			s.off += grown
		}
	}
	s.clampOffLocked()
	s.mu.Unlock()
	s.gen.Add(1)
	return n, err
}

// Generation increases with every change of what a Snapshot would show.
func (s *Screen) Generation() uint64 { return s.gen.Load() }

// Size returns the grid size in cells.
func (s *Screen) Size() (cols, rows int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.cols, s.rows
}

// Resize changes the grid size and reports whether it changed. The caller
// also tells the program (Process.Resize), which redraws on SIGWINCH.
//
// Shrinking the height keeps the cursor row: as xterm.js does
// (Buffer.resize), lines below the cursor are dropped first and then lines
// from the top go to the scrollback, instead of cvt's plain truncation of the
// bottom lines (the spike's lost-lines bug). This is done on the main screen
// only; see the TODOs below.
//
// TODO(reflow): lines are not reflowed when the width changes. cvt v1.0.0
// keeps no soft-wrap flag per line (autowrap happens inside its print path
// with no callback), so a row that was wrapped cannot be told from one that
// ended in a newline, and rewrapping would join unrelated lines. Narrowing
// cuts the screen rows (scrollback rows keep their cells and show again when
// widened). Needs a wrap flag in cvt or our own screen buffer.
//
// TODO(resize-grow): growing the height does not pull lines back from the
// scrollback as xterm.js does: that needs moving the cursor down, and cvt
// has no API for it other than writing a sequence into the parser, which
// is unsafe while a sequence is half parsed.
//
// TODO(resize-alt): while the alternate screen is active, cvt truncates the
// main screen's bottom rows, which the program can't redraw after it exits;
// cvt gives no access to the inactive screen's cells.
//
// TODO(resize-saved-cursor): a cursor saved with DECSC is not moved with
// the lines.
func (s *Screen) Resize(cols, rows int) bool {
	cols, rows = max(cols, minCols), max(rows, minRows)
	s.mu.Lock()
	if cols == s.cols && rows == s.rows {
		s.mu.Unlock()
		return false
	}
	if rows < s.rows && !s.em.IsAltScreen() {
		if k := s.em.CursorPosition().Y - rows + 1; k > 0 {
			s.scrollUpLocked(k)
			if s.off > 0 {
				s.off += k
			}
		}
	}
	s.em.Resize(cols, rows)
	s.cols, s.rows = cols, rows
	s.clampOffLocked()
	s.mu.Unlock()
	s.gen.Add(1)
	return true
}

// scrollUpLocked moves the top k screen rows into the scrollback and the rest
// up by k, leaving k blank rows at the bottom. The emulator's Resize then
// clamps the cursor row to the new last row, which is where its text now is.
func (s *Screen) scrollUpLocked(k int) {
	k = min(k, s.rows)
	sb := s.em.Scrollback()
	line := make(uv.Line, s.cols)
	for y := 0; y < k; y++ {
		for x := range line {
			if c := s.em.CellAt(x, y); c != nil {
				line[x] = *c
			} else {
				line[x] = uv.EmptyCell
			}
		}
		sb.Push(line) // copies the line
	}
	for y := k; y < s.rows; y++ {
		prevWide := false
		for x := 0; x < s.cols; x++ {
			c := s.em.CellAt(x, y)
			if c != nil && c.Width == 0 && c.Content == "" && prevWide {
				// The second column of a wide character: setting the wide
				// cell already wrote it, and setting it again would blank
				// the wide cell (uv.Line.Set).
				prevWide = false
				continue
			}
			prevWide = c != nil && c.Width > 1
			if c == nil || (c.Width == 0 && c.Content == "") {
				s.em.SetCell(x, y-k, nil)
				continue
			}
			cp := *c
			s.em.SetCell(x, y-k, &cp)
		}
	}
	for y := max(s.rows-k, 0); y < s.rows; y++ {
		for x := 0; x < s.cols; x++ {
			s.em.SetCell(x, y, nil)
		}
	}
}

// SetDefaultColors sets the colours the program sees when it asks for the
// default foreground, background and cursor colours (OSC 10, 11, 12), so
// that programs can tell a light theme from a dark one. Nil keeps a colour.
func (s *Screen) SetDefaultColors(fg, bg, cursor color.Color) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if fg != nil {
		s.em.SetDefaultForegroundColor(fg)
	}
	if bg != nil {
		s.em.SetDefaultBackgroundColor(bg)
	}
	if cursor != nil {
		s.em.SetDefaultCursorColor(cursor)
	}
}

// Modes returns the modes the program set.
func (s *Screen) Modes() Modes {
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.modes
	m.AltScreen = s.em.IsAltScreen()
	return m
}

// Title returns the title the program set (OSC 0 / 2).
func (s *Screen) Title() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.title
}

// SendKey sends a key press, encoded for the program's modes (application
// cursor keys and so on). Like typing in xterm.js, it scrolls the viewport
// to the bottom and clears the selection.
func (s *Screen) SendKey(k cvt.KeyPressEvent) {
	s.mu.Lock()
	s.toBottomLocked()
	s.sel = Selection{}
	s.em.SendKey(k)
	s.mu.Unlock()
	s.gen.Add(1)
}

// SendText sends typed text as it is, scrolling to the bottom and clearing
// the selection like SendKey.
func (s *Screen) SendText(t string) {
	s.mu.Lock()
	s.toBottomLocked()
	s.sel = Selection{}
	s.em.SendText(t)
	s.mu.Unlock()
	s.gen.Add(1)
}

// Paste sends pasted text, in bracketed-paste markers when the program
// asked for them (?2004), and scrolls to the bottom.
func (s *Screen) Paste(t string) {
	s.mu.Lock()
	s.toBottomLocked()
	s.em.Paste(t)
	s.mu.Unlock()
	s.gen.Add(1)
}

// SendMouse sends a mouse report in the program's encoding. cvt encodes any
// event while some tracking mode is on, so callers filter motion by mode
// (Modes) first.
func (s *Screen) SendMouse(m cvt.Mouse) {
	s.mu.Lock()
	s.em.SendMouse(m)
	s.mu.Unlock()
}

// Focus reports a focus change to the program when it asked for focus events
// (?1004).
func (s *Screen) Focus(focused bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if focused {
		s.em.Focus()
	} else {
		s.em.Blur()
	}
}

// Offset returns how many lines the viewport is scrolled up.
func (s *Screen) Offset() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.off
}

// ScrollbackLen returns the number of scrollback lines.
func (s *Screen) ScrollbackLen() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.ScrollbackLen()
}

// Scroll moves the viewport up (lines > 0) or down (lines < 0) in the
// scrollback. The alternate screen has no scrollback.
func (s *Screen) Scroll(lines int) {
	s.mu.Lock()
	if !s.em.IsAltScreen() {
		s.off += lines
		s.clampOffLocked()
	}
	s.mu.Unlock()
	s.gen.Add(1)
}

// ScrollTo sets the viewport offset (0: the bottom), clamped to the
// scrollback.
func (s *Screen) ScrollTo(off int) {
	s.mu.Lock()
	s.off = off
	s.clampOffLocked()
	s.mu.Unlock()
	s.gen.Add(1)
}

// ClearScrollback drops the scrollback (and the selection, whose absolute
// rows would point elsewhere).
//
// TODO(clear): xterm.js's clear() (⌘K in Flint) also moves the cursor's
// line to the top of the screen; cvt has no API to move the cursor.
func (s *Screen) ClearScrollback() {
	s.mu.Lock()
	s.em.ClearScrollback()
	s.off = 0
	s.sel = Selection{}
	s.mu.Unlock()
	s.gen.Add(1)
}

func (s *Screen) toBottomLocked() { s.off = 0 }

func (s *Screen) clampOffLocked() {
	if s.em.IsAltScreen() || s.off < 0 {
		s.off = 0
	}
	if n := s.em.ScrollbackLen(); s.off > n {
		s.off = n
	}
}

// cellLocked returns the cell at an absolute row, nil for a blank one.
func (s *Screen) cellLocked(row, col int) *uv.Cell {
	if col < 0 || row < 0 {
		return nil
	}
	n := s.em.ScrollbackLen()
	if row < n {
		return s.em.Scrollback().CellAt(col, row)
	}
	if row-n >= s.rows || col >= s.cols {
		return nil
	}
	return s.em.CellAt(col, row-n)
}

// rowLenLocked is the number of cells of an absolute row: the width for a
// screen row, the stored length for a scrollback row (it may be longer than
// the width after the terminal was narrowed).
func (s *Screen) rowLenLocked(row int) int {
	n := s.em.ScrollbackLen()
	if row < n {
		return max(len(s.em.Scrollback().Line(row)), 0)
	}
	if row-n < s.rows {
		return s.cols
	}
	return 0
}

// Rows returns the number of absolute rows: scrollback plus screen.
func (s *Screen) Rows() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.ScrollbackLen() + s.rows
}

// LineText returns the text of an absolute row without trailing blanks.
func (s *Screen) LineText(row int) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var b strings.Builder
	for x, n := 0, s.rowLenLocked(row); x < n; x++ {
		c := s.cellLocked(row, x)
		switch {
		case c == nil:
			b.WriteByte(' ')
		case c.Width == 0 && c.Content == "":
		case c.Content == "":
			b.WriteByte(' ')
		default:
			b.WriteString(c.Content)
		}
	}
	return strings.TrimRight(b.String(), " ")
}

// Snapshot copies the viewport into dst (reusing its memory when the size
// matches; nil allocates) and returns it. It holds the lock for about
// cols × rows cell copies.
func (s *Screen) Snapshot(dst *Frame) *Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := s.cols, s.rows
	f := dst
	if f == nil || f.Cols != cols || f.Rows != rows {
		f = &Frame{Cols: cols, Rows: rows, Cells: make([]Cell, cols*rows)}
	}
	s.clampOffLocked()
	sbLen := s.em.ScrollbackLen()
	f.ScrollbackLen, f.Offset, f.AltScreen = sbLen, s.off, s.em.IsAltScreen()
	f.Top = sbLen - s.off
	f.Generation = s.gen.Load()
	f.Links = append(f.Links[:0], "")
	var linkIdx map[string]uint16
	cp := s.em.CursorPosition()
	shape, blink := s.em.CursorStyle()
	f.Cursor = Cursor{
		Col: cp.X, Row: cp.Y + s.off,
		Visible: !s.em.CursorHidden() && s.off == 0 && cp.Y >= 0 && cp.Y < rows && cp.X >= 0 && cp.X < cols,
		Shape:   cursorShape(shape), Blink: blink,
	}
	sb := s.em.Scrollback()
	from, to := s.sel.Bounds()
	for y := 0; y < rows; y++ {
		abs := f.Top + y
		var line uv.Line
		if abs < sbLen {
			line = sb.Line(abs)
		}
		row := f.Cells[y*cols : (y+1)*cols]
		for x := range row {
			var c *uv.Cell
			if abs < sbLen {
				if x < len(line) {
					c = &line[x]
				}
			} else {
				c = s.em.CellAt(x, abs-sbLen)
			}
			copyCell(&row[x], c)
			if c != nil && c.Link.URL != "" {
				if linkIdx == nil {
					linkIdx = map[string]uint16{}
				}
				id, ok := linkIdx[c.Link.URL]
				if !ok && len(f.Links) < 1<<16-1 {
					f.Links = append(f.Links, c.Link.URL)
					id = uint16(len(f.Links) - 1)
					linkIdx[c.Link.URL] = id
				}
				row[x].Link = id
			}
			if s.sel.Active {
				row[x].Selected = inRange(Pos{abs, x}, from, to)
			}
		}
	}
	return f
}

// inputQueue hands bytes from the emulator's input pipe to the program
// without ever blocking the side that pushes them.
type inputQueue struct {
	w    io.Writer
	mu   sync.Mutex
	buf  [][]byte
	done bool
	wake chan struct{}
}

func newInputQueue(w io.Writer) *inputQueue {
	return &inputQueue{w: w, wake: make(chan struct{}, 1)}
}

func (q *inputQueue) signal() {
	select {
	case q.wake <- struct{}{}:
	default:
	}
}

func (q *inputQueue) push(b []byte) {
	q.mu.Lock()
	q.buf = append(q.buf, b)
	q.mu.Unlock()
	q.signal()
}

func (q *inputQueue) close() {
	q.mu.Lock()
	q.done = true
	q.mu.Unlock()
	q.signal()
}

// run writes queued input until close; write errors (the program is gone)
// drop the input.
func (q *inputQueue) run() {
	for range q.wake {
		q.mu.Lock()
		batch, done := q.buf, q.done
		q.buf = nil
		q.mu.Unlock()
		for _, b := range batch {
			if q.w != nil {
				_, _ = q.w.Write(b)
			}
		}
		if done {
			return
		}
	}
}
