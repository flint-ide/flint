package vt

import (
	"bytes"
	"fmt"
	"io"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"charm.land/cvt"
)

// syncBuffer collects what the screen sends to the program.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

func (s *syncBuffer) Reset() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.b.Reset()
}

// waitFor waits until the input sent so far is want.
func (s *syncBuffer) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if s.String() == want {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatalf("input = %q, want %q", s.String(), want)
}

func newScreen(t *testing.T, cols, rows int, opt Options) (*Screen, *syncBuffer) {
	t.Helper()
	in := new(syncBuffer)
	s := New(cols, rows, in, opt)
	t.Cleanup(func() { _ = s.Close() })
	return s, in
}

func write(t *testing.T, s *Screen, str string) {
	t.Helper()
	if _, err := s.Write([]byte(str)); err != nil {
		t.Fatal(err)
	}
}

// numbered writes the lines from..to, separated by CR LF as a pty sends
// them, with no newline after the last.
func numbered(from, to int) string {
	var b strings.Builder
	for i := from; i <= to; i++ {
		if i > from {
			b.WriteString("\r\n")
		}
		b.WriteString(strconv.Itoa(i))
	}
	return b.String()
}

func allLines(s *Screen) []string {
	var out []string
	for r := 0; r < s.Rows(); r++ {
		out = append(out, s.LineText(r))
	}
	return out
}

func TestScrollback(t *testing.T) {
	s, _ := newScreen(t, 20, 5, Options{})
	write(t, s, numbered(1, 20))
	if n := s.ScrollbackLen(); n != 15 {
		t.Fatalf("scrollback = %d, want 15", n)
	}
	if got := s.LineText(0); got != "1" {
		t.Errorf("row 0 = %q", got)
	}
	if got := s.LineText(19); got != "20" {
		t.Errorf("row 19 = %q", got)
	}
	f := s.Snapshot(nil)
	if f.Top != 15 || f.Cursor.Row != 4 || f.Cursor.Col != 2 || !f.Cursor.Visible {
		t.Errorf("top %d, cursor %+v", f.Top, f.Cursor)
	}

	ring, _ := newScreen(t, 20, 5, Options{Scrollback: 10})
	write(t, ring, numbered(1, 30))
	if n := ring.ScrollbackLen(); n != 10 {
		t.Fatalf("ring scrollback = %d, want 10", n)
	}
	if got := ring.LineText(0); got != "16" {
		t.Errorf("oldest kept line = %q, want 16", got)
	}
}

// The spike's bug: shrinking from 28 to 13 rows with 60 lines kept lines
// 34-47 and dropped 48-60. Now the top lines go to the scrollback.
func TestResizeShrinkKeepsCursorRow(t *testing.T) {
	s, _ := newScreen(t, 20, 28, Options{})
	write(t, s, numbered(1, 60))
	if !s.Resize(20, 13) {
		t.Fatal("Resize reported no change")
	}
	var want []string
	for i := 1; i <= 60; i++ {
		want = append(want, strconv.Itoa(i))
	}
	if got := allLines(s); strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("lines after shrinking:\n%q\nwant\n%q", got, want)
	}
	f := s.Snapshot(nil)
	if got := f.Row(12)[0].Text + f.Row(12)[1].Text; got != "60" {
		t.Errorf("last viewport row starts %q, want 60", got)
	}
	if f.Cursor.Row != 12 || f.Cursor.Col != 2 {
		t.Errorf("cursor %+v, want row 12 col 2", f.Cursor)
	}
	write(t, s, "X")
	if got := s.LineText(s.Rows() - 1); got != "60X" {
		t.Errorf("after typing: %q", got)
	}
	// Growing back adds blank rows below (TODO(resize-grow)); nothing is lost.
	s.Resize(20, 28)
	if got := s.LineText(47 + 12); got != "60X" {
		t.Errorf("after growing: %q", got)
	}
}

// Like xterm.js, lines below the cursor are dropped before any line goes to
// the scrollback.
func TestResizeShrinkDropsLinesBelowCursor(t *testing.T) {
	s, _ := newScreen(t, 20, 5, Options{})
	write(t, s, "a\r\nb\r\nc\r\nd\x1b[2;1H")
	s.Resize(20, 2)
	if got := allLines(s); strings.Join(got, ",") != "a,b" {
		t.Fatalf("lines %q, want a,b", got)
	}
	if s.ScrollbackLen() != 0 {
		t.Errorf("scrollback %d", s.ScrollbackLen())
	}
}

func TestResizeShrinkKeepsWideCharacters(t *testing.T) {
	s, _ := newScreen(t, 10, 4, Options{})
	write(t, s, "漢x\r\n😀y\r\nz\r\n字")
	s.Resize(10, 2)
	if got := allLines(s); strings.Join(got, ",") != "漢x,😀y,z,字" {
		t.Fatalf("lines %q", got)
	}
	f := s.Snapshot(nil)
	if r := f.Row(1); r[0].Text != "字" || r[0].Width != 2 || r[1].Width != 0 {
		t.Errorf("wide cell after shift: %+v %+v", r[0], r[1])
	}
}

func TestResizeOnAltScreen(t *testing.T) {
	s, _ := newScreen(t, 20, 6, Options{})
	write(t, s, "\x1b[?1049h"+numbered(1, 6))
	s.Resize(20, 3)
	if !s.Modes().AltScreen {
		t.Fatal("not on the alternate screen")
	}
	if s.ScrollbackLen() != 0 {
		t.Errorf("the alternate screen pushed %d lines to the scrollback", s.ScrollbackLen())
	}
	cols, rows := s.Size()
	if cols != 20 || rows != 3 {
		t.Errorf("size %dx%d", cols, rows)
	}
	if s.Resize(20, 3) {
		t.Error("same size reported as a change")
	}
}

func TestViewportStaysWhileScrolledUp(t *testing.T) {
	s, _ := newScreen(t, 20, 5, Options{})
	write(t, s, numbered(1, 50))
	s.Scroll(10)
	top := func() string {
		f := s.Snapshot(nil)
		return s.LineText(f.Top)
	}
	before := top()
	if before != "36" {
		t.Fatalf("top line %q, want 36", before)
	}
	write(t, s, "\r\n"+numbered(51, 55))
	if got := top(); got != before {
		t.Errorf("top line moved from %q to %q", before, got)
	}
	if s.Offset() != 15 {
		t.Errorf("offset %d, want 15", s.Offset())
	}
	s.Scroll(1000)
	if s.Offset() != s.ScrollbackLen() {
		t.Errorf("offset %d past scrollback %d", s.Offset(), s.ScrollbackLen())
	}
	if f := s.Snapshot(nil); f.Cursor.Visible {
		t.Error("cursor visible while scrolled up")
	}
	s.SendText("x")
	if s.Offset() != 0 {
		t.Errorf("typing left the offset at %d", s.Offset())
	}
}

func TestSelectionText(t *testing.T) {
	s, _ := newScreen(t, 10, 3, Options{})
	write(t, s, "one\r\ntwo   \r\n漢字 three\r\nfour")
	// Row 0 is "one" in the scrollback; rows 1-3 are on screen.
	s.SetSelection(Selection{Active: true, Anchor: Pos{2, 3}, Head: Pos{0, 1}})
	if got := s.SelectionText(); got != "ne\ntwo\n漢字" {
		t.Errorf("got %q", got)
	}
	// Starting on the right half of 字 includes it.
	s.SetSelection(Selection{Active: true, Anchor: Pos{2, 3}, Head: Pos{2, 6}})
	if got := s.SelectionText(); got != "字 th" {
		t.Errorf("got %q", got)
	}
	if !s.Snapshot(nil).Row(1)[3].Selected {
		t.Error("selected cell not marked in the frame")
	}
	s.ClearSelection()
	if s.SelectionText() != "" || s.HasSelection() {
		t.Error("selection not cleared")
	}
}

func TestWordAndLineBounds(t *testing.T) {
	s, _ := newScreen(t, 20, 2, Options{})
	write(t, s, "foo bar(baz) 漢字x")
	from, to := s.WordAt(Pos{0, 5})
	if from != (Pos{0, 4}) || to != (Pos{0, 6}) {
		t.Errorf("word at bar: %v-%v", from, to)
	}
	from, to = s.WordAt(Pos{0, 7})
	if from != (Pos{0, 7}) || to != (Pos{0, 7}) {
		t.Errorf("separator: %v-%v", from, to)
	}
	from, to = s.WordAt(Pos{0, 14}) // the right half of 漢
	if from != (Pos{0, 13}) || to != (Pos{0, 17}) {
		t.Errorf("wide word: %v-%v", from, to)
	}
	from, to = s.LineBounds(1)
	if from != (Pos{1, 0}) || to != (Pos{1, 19}) {
		t.Errorf("line: %v-%v", from, to)
	}
}

func TestLinkAt(t *testing.T) {
	s, _ := newScreen(t, 40, 3, Options{})
	write(t, s, "\x1b]8;;https://osc.example/\x07link\x1b]8;;\x07 after\r\n")
	write(t, s, "see https://a.b/c now\r\n")
	write(t, s, "漢 https://w.example")
	l, ok := s.LinkAt(Pos{0, 2})
	if !ok || l != (Link{URL: "https://osc.example/", Row: 0, Start: 0, End: 4}) {
		t.Errorf("OSC 8: %+v %v", l, ok)
	}
	if f := s.Snapshot(nil); f.Links[f.Row(0)[0].Link] != "https://osc.example/" || f.Row(0)[5].Link != 0 {
		t.Errorf("frame links %q", f.Links)
	}
	l, ok = s.LinkAt(Pos{1, 6})
	if !ok || l != (Link{URL: "https://a.b/c", Row: 1, Start: 4, End: 17}) {
		t.Errorf("plain: %+v %v", l, ok)
	}
	if _, ok := s.LinkAt(Pos{1, 17}); ok {
		t.Error("link past its end")
	}
	l, ok = s.LinkAt(Pos{2, 3})
	if !ok || l.Start != 3 || l.End != 20 {
		t.Errorf("after a wide character: %+v %v", l, ok)
	}
}

func TestInputEncoding(t *testing.T) {
	s, in := newScreen(t, 20, 5, Options{})
	s.SendKey(cvt.KeyPressEvent{Code: cvt.KeyUp})
	in.waitFor(t, "\x1b[A")

	in.Reset()
	write(t, s, "\x1b[?1h") // application cursor keys
	if !s.Modes().AppCursor {
		t.Fatal("DECCKM not seen")
	}
	s.SendKey(cvt.KeyPressEvent{Code: cvt.KeyUp})
	in.waitFor(t, "\x1bOA")

	in.Reset()
	s.SendKey(cvt.KeyPressEvent{Code: 'c', Mod: cvt.ModCtrl})
	in.waitFor(t, "\x03")

	in.Reset()
	s.Paste("hi")
	in.waitFor(t, "hi")
	in.Reset()
	write(t, s, "\x1b[?2004h")
	s.Paste("hi")
	in.waitFor(t, "\x1b[200~hi\x1b[201~")

	// A reply to a query goes to the program too: cursor position report.
	in.Reset()
	write(t, s, "ab\x1b[6n")
	in.waitFor(t, "\x1b[1;3R")
}

func TestMouseAndModes(t *testing.T) {
	s, in := newScreen(t, 20, 5, Options{})
	s.SendMouse(cvt.MouseClick{X: 1, Y: 2, Button: cvt.MouseLeft})
	write(t, s, "\x1b[?1000h\x1b[?1006h\x1b[?1004h\x1b]2;my title\x07\x1b[5 q")
	m := s.Modes()
	if !m.MouseNormal || !m.MouseSGR || !m.MouseTracking() || !m.FocusEvents {
		t.Fatalf("modes %+v", m)
	}
	if s.Title() != "my title" {
		t.Errorf("title %q", s.Title())
	}
	if c := s.Snapshot(nil).Cursor; c.Shape != CursorBar || !c.Blink {
		t.Errorf("cursor %+v", c)
	}
	s.SendMouse(cvt.MouseClick{X: 1, Y: 2, Button: cvt.MouseLeft})
	s.Focus(true)
	in.waitFor(t, "\x1b[<0;2;3M\x1b[I") // nothing for the click before ?1000
	write(t, s, "\x1bc")                // RIS resets the modes
	if m := s.Modes(); m.MouseTracking() || m.MouseSGR {
		t.Errorf("modes after reset %+v", m)
	}
}

func TestSnapshotStyles(t *testing.T) {
	s, _ := newScreen(t, 20, 2, Options{})
	write(t, s, "\x1b[1;31mR\x1b[0;38;5;200mI\x1b[38;2;1;2;3;4:3mT\x1b[0;7mV")
	r := s.Snapshot(nil).Row(0)
	if r[0].Fg != IndexedColor(1) || r[0].Attrs&AttrBold == 0 {
		t.Errorf("R: %+v", r[0])
	}
	if r[1].Fg != IndexedColor(200) || r[1].Attrs != 0 {
		t.Errorf("I: %+v", r[1])
	}
	if r[2].Fg != RGBColor(1, 2, 3) || r[2].Underline != UnderlineCurly {
		t.Errorf("T: %+v", r[2])
	}
	if r[3].Attrs&AttrReverse == 0 || !r[3].Fg.IsDefault() {
		t.Errorf("V: %+v", r[3])
	}
	if c, ok := r[1].Fg.Index(); !ok || c != 200 {
		t.Errorf("Index() = %d %v", c, ok)
	}
	if rr, g, b, ok := r[2].Fg.RGB(); !ok || rr != 1 || g != 2 || b != 3 {
		t.Errorf("RGB() = %d %d %d %v", rr, g, b, ok)
	}
}

func TestCloseRefusesWrites(t *testing.T) {
	s, _ := newScreen(t, 10, 2, Options{})
	_ = s.Close()
	if _, err := s.Write([]byte("x")); err == nil {
		t.Error("write after Close succeeded")
	}
	s.SendText("ignored") // must not block
}

type slowReader struct {
	chunks []string
}

func (r *slowReader) Read(p []byte) (int, error) {
	if len(r.chunks) == 0 {
		return 0, io.EOF
	}
	n := copy(p, r.chunks[0])
	r.chunks = r.chunks[1:]
	return n, nil
}

func TestPump(t *testing.T) {
	s, _ := newScreen(t, 20, 5, Options{})
	var notified atomic.Int32
	err := Pump(&slowReader{chunks: []string{"hel", "lo\r\n", "world"}}, s, func() { notified.Add(1) })
	if err != nil {
		t.Fatal(err)
	}
	if s.LineText(0) != "hello" || s.LineText(1) != "world" {
		t.Errorf("lines %q", allLines(s))
	}
	if notified.Load() != 3 {
		t.Errorf("notified %d times", notified.Load())
	}
	errBoom := fmt.Errorf("boom")
	if err := Pump(io.MultiReader(strings.NewReader("x"), &errReader{errBoom}), s, nil); err != errBoom {
		t.Errorf("Pump error = %v", err)
	}
}

type errReader struct{ err error }

func (r *errReader) Read([]byte) (int, error) { return 0, r.err }

// Output, snapshots, input and resizes from different goroutines, for -race.
func TestConcurrentUse(t *testing.T) {
	s, _ := newScreen(t, 40, 10, Options{Scrollback: 100})
	pr, pw := io.Pipe()
	done := make(chan error)
	go func() { done <- Pump(pr, s, nil) }()
	go func() {
		for i := 0; i < 2000; i++ {
			fmt.Fprintf(pw, "line %d \x1b[1mbold\x1b[0m https://x.y/%d\r\n", i, i)
		}
		pw.Close()
	}()
	var f *Frame
	for i := 0; i < 200; i++ {
		f = s.Snapshot(f)
		s.SendKey(cvt.KeyPressEvent{Code: 'a', Text: "a"})
		s.Resize(30+i%20, 5+i%10)
		s.Scroll(3)
		s.SetSelection(Selection{Active: true, Anchor: Pos{0, 0}, Head: Pos{5, 3}})
		_ = s.SelectionText()
		_, _ = s.LinkAt(Pos{s.Rows() - 2, 12})
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestThrottle(t *testing.T) {
	var n atomic.Int32
	f := Throttle(50*time.Millisecond, func() { n.Add(1) })
	for i := 0; i < 100; i++ {
		f()
	}
	if got := n.Load(); got != 1 {
		t.Errorf("%d calls at once, want 1", got)
	}
	deadline := time.Now().Add(2 * time.Second)
	for n.Load() < 2 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if got := n.Load(); got != 2 {
		t.Errorf("%d calls after the wait, want 2 (the trailing call)", got)
	}
}
