package main

import (
	"hash/maphash"
	"image/color"
	"io"
	"os/exec"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"charm.land/cvt"
	uv "github.com/charmbracelet/ultraviolet"
	"github.com/charmbracelet/x/ansi"
)

// Cell is the renderer's copy of one screen cell: plain values, so a frame can be hashed and
// compared without touching the emulator (which only the parser goroutine and short snapshot
// sections may use).
type Cell struct {
	Text string // "" for a wide-character continuation; " " for blank
	Fg   uint32 // 0 = default, else 0xFF000000|rgb
	Bg   uint32
	UL   uint32 // underline colour, 0 = same as Fg
	Attr uint8  // uv.Attr* bits
	Ulin uint8  // ansi.Underline style
	W    uint8  // 1 or 2 (0 for continuation)
	Link uint16 // index into Frame.Links, 0 = none
	Sel  bool
}

// Frame is an immutable copy of what the viewport shows.
type Frame struct {
	Cols, Rows int
	Cells      []Cell   // Rows*Cols
	Hash       []uint64 // per row, includes cursor/selection/hover effects
	Links      []string // 1-based: Links[0] is ""
	CurX, CurY int      // viewport coordinates, -1 when not visible
	CurStyle   cvt.CursorStyle
	SbLen      int // lines in scrollback
	Off        int // viewport offset from the bottom, in lines
	Alt        bool
	Gen        uint64
}

// Selection is in absolute rows (0 = oldest scrollback line), columns in cells.
type Selection struct {
	Active bool
	A, B   [2]int // (row, col) anchor and head
	Rect   bool
}

func (s Selection) norm() (r0, c0, r1, c1 int) {
	a, b := s.A, s.B
	if a[0] > b[0] || (a[0] == b[0] && a[1] > b[1]) {
		a, b = b, a
	}
	return a[0], a[1], b[0], b[1]
}

func (s Selection) contains(row, col int) bool {
	if !s.Active {
		return false
	}
	r0, c0, r1, c1 := s.norm()
	if row < r0 || row > r1 {
		return false
	}
	if row == r0 && col < c0 {
		return false
	}
	if row == r1 && col > c1 {
		return false
	}
	return true
}

// Session owns the pty, the emulator and the goroutines around them.
//
//	pty --read--> readLoop --chunks--> parseLoop --(mu)--> emulator <--(mu)-- UI snapshot
//	emulator replies (DA, CPR...) --> replyLoop --> pty writer
//	UI input --> inputLoop (mu: encode with the emulator's modes) --> emulator pipe --> replyLoop --> pty
type Session struct {
	mu   sync.Mutex
	em   *cvt.Emulator
	cols int
	rows int

	pty    io.ReadWriter // the pty (Unix) or a synthetic source (-synth)
	resize func(cols, rows int)
	cmd    *exec.Cmd

	gen     atomic.Uint64 // bumped after every parsed chunk
	off     int           // viewport offset (lines above the bottom); under mu
	sel     Selection     // under mu
	hover   string        // hovered link URL (under mu)
	hoverOn bool

	// modes the program set (under mu, from the emulator callbacks)
	mouse1000, mouse1002, mouse1003, mouseSGR, bracketed, appCursor bool

	// notifications to the UI
	Invalidate func()
	lastInv    atomic.Int64 // unix nanos of the last Invalidate
	invPending atomic.Bool

	// statistics
	bytes     atomic.Int64
	startT    time.Time
	firstByte atomic.Int64 // ns since start
	lastParse atomic.Int64 // ns since start, time the last chunk finished parsing
	parsedAll atomic.Bool
	Done      chan struct{} // closed when the pty hit EOF and everything is parsed

	inCh  chan func()
	outCh chan []byte
	seed  maphash.Seed

	Title string
}

func NewSession(cols, rows int, argv []string, inv func()) (*Session, error) {
	s := &Session{cols: cols, rows: rows, Invalidate: inv, Done: make(chan struct{}),
		inCh: make(chan func(), 4096), outCh: make(chan []byte, 4096), seed: maphash.MakeSeed()}
	s.em = cvt.NewEmulator(cols, rows)
	s.em.SetScrollbackSize(10000)
	s.em.SetCallbacks(cvt.Callbacks{
		EnableMode:  func(m ansi.Mode) { s.setMode(m, true) },
		DisableMode: func(m ansi.Mode) { s.setMode(m, false) },
		Title:       func(t string) { s.Title = t },
	})
	if argv != nil {
		rw, resize, cmd, err := startPTY(argv, cols, rows)
		if err != nil {
			return nil, err
		}
		s.pty, s.resize, s.cmd = rw, resize, cmd
	}
	s.startT = time.Now()
	return s, nil
}

// NewSessionSource is NewSession with a given byte source instead of a shell on a pty
// (phase 0b: -synth, the only way to drive the terminal on Windows).
func NewSessionSource(cols, rows int, src io.ReadWriter, inv func()) (*Session, error) {
	s, err := NewSession(cols, rows, nil, inv)
	if err != nil {
		return nil, err
	}
	s.pty = src
	return s, nil
}

// Start launches the goroutines. Called after the session is built so benchmarks can set hooks first.
func (s *Session) Start() {
	chunks := make(chan []byte, 32)
	// 1. pty -> chunks (pipelines the kernel read with parsing)
	go func() {
		defer close(chunks)
		for {
			buf := make([]byte, 128<<10)
			n, err := s.pty.Read(buf)
			if n > 0 {
				if s.firstByte.Load() == 0 {
					s.firstByte.Store(int64(time.Since(s.startT)))
				}
				s.bytes.Add(int64(n))
				chunks <- buf[:n]
			}
			if err != nil {
				return
			}
		}
	}()
	// 2. chunks -> emulator
	go func() {
		for c := range chunks {
			s.Feed(c)
		}
		s.parsedAll.Store(true)
		close(s.Done)
		s.kick(true)
	}()
	s.startAux()
}

func (s *Session) startAux() {
	// emulator replies -> pty
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := s.em.Read(buf)
			if n > 0 {
				b := append([]byte(nil), buf[:n]...)
				s.outCh <- b
			}
			if err != nil {
				return
			}
		}
	}()
	go func() {
		for b := range s.outCh {
			if s.pty != nil {
				_, _ = s.pty.Write(b)
			}
		}
	}()
	// input encoder
	go func() {
		for f := range s.inCh {
			s.mu.Lock()
			f()
			s.mu.Unlock()
		}
	}()
}

// Feed parses one chunk. The lock is held for the chunk only, so the UI snapshot waits at most one chunk.
func (s *Session) Feed(c []byte) {
	s.mu.Lock()
	before := s.em.ScrollbackLen()
	_, _ = s.em.Write(c)
	if s.off > 0 {
		if d := s.em.ScrollbackLen() - before; d > 0 {
			s.off += d // keep the scrolled-back text where it is
		}
	}
	s.mu.Unlock()
	s.gen.Add(1)
	s.lastParse.Store(int64(time.Since(s.startT)))
	s.kick(false)
}

// kick asks the UI for a frame, at most every 8 ms.
func (s *Session) kick(force bool) {
	if s.Invalidate == nil {
		return
	}
	now := time.Now().UnixNano()
	if !force && now-s.lastInv.Load() < int64(8*time.Millisecond) {
		if s.invPending.CompareAndSwap(false, true) {
			time.AfterFunc(8*time.Millisecond, func() { s.invPending.Store(false); s.kick(true) })
		}
		return
	}
	s.lastInv.Store(now)
	s.Invalidate()
}

func (s *Session) setMode(m ansi.Mode, on bool) { // called by the emulator inside Write: mu is held
	switch m {
	case ansi.ModeMouseNormal:
		s.mouse1000 = on
	case ansi.ModeMouseButtonEvent:
		s.mouse1002 = on
	case ansi.ModeMouseAnyEvent:
		s.mouse1003 = on
	case ansi.ModeMouseExtSgr:
		s.mouseSGR = on
	case ansi.ModeBracketedPaste:
		s.bracketed = on
	case ansi.ModeCursorKeys:
		s.appCursor = on
	}
}

func (s *Session) mouseTracking() bool { return s.mouse1000 || s.mouse1002 || s.mouse1003 }

func (s *Session) Resize(cols, rows int) {
	if cols < 2 || rows < 1 {
		return
	}
	s.mu.Lock()
	if cols == s.cols && rows == s.rows {
		s.mu.Unlock()
		return
	}
	s.cols, s.rows = cols, rows
	s.em.Resize(cols, rows)
	s.off = 0
	s.mu.Unlock()
	if s.resize != nil {
		s.resize(cols, rows)
	}
	s.gen.Add(1)
}

// Input helpers: they queue work for the input goroutine so the UI never blocks on the pipe.
func (s *Session) post(f func()) {
	s.inCh <- f
}

func (s *Session) SendText(t string) {
	s.post(func() { s.off = 0; s.sel.Active = false; s.gen.Add(1); s.em.SendText(t) })
}
func (s *Session) SendKey(k uv.KeyPressEvent) {
	s.post(func() { s.off = 0; s.sel.Active = false; s.gen.Add(1); s.em.SendKey(k) })
}
func (s *Session) Paste(t string) {
	s.post(func() { s.off = 0; s.em.Paste(t) })
}
func (s *Session) SendMouse(m cvt.Mouse) {
	s.post(func() { s.em.SendMouse(m) })
}

// Snapshot copies the viewport under the lock (cost ~ rows*cols cell copies) and hashes the rows.
// prev lets the caller reuse buffers.
func (s *Session) Snapshot(prev *Frame, curVisible bool) *Frame {
	s.mu.Lock()
	defer s.mu.Unlock()
	cols, rows := s.cols, s.rows
	f := prev
	if f == nil || f.Cols != cols || f.Rows != rows {
		f = &Frame{Cols: cols, Rows: rows, Cells: make([]Cell, cols*rows), Hash: make([]uint64, rows)}
	}
	f.Links = append(f.Links[:0], "")
	linkIdx := map[string]uint16{}
	sb := s.em.Scrollback()
	sbLen := s.em.ScrollbackLen()
	if s.off > sbLen {
		s.off = sbLen
	}
	if s.em.IsAltScreen() {
		s.off = 0
	}
	f.SbLen, f.Off, f.Alt = sbLen, s.off, s.em.IsAltScreen()
	f.Gen = s.gen.Load()
	cp := s.em.CursorPosition()
	f.CurX, f.CurY = -1, -1
	if !s.em.CursorHidden() && s.off == 0 && curVisible {
		f.CurX, f.CurY = cp.X, cp.Y
	}
	f.CurStyle, _ = s.em.CursorStyle()
	hasSel := s.sel.Active
	for y := 0; y < rows; y++ {
		abs := sbLen - s.off + y
		var line uv.Line
		if abs < sbLen {
			line = sb.Line(abs)
		}
		row := f.Cells[y*cols : (y+1)*cols]
		for x := 0; x < cols; x++ {
			var c *uv.Cell
			if abs < sbLen {
				c = line.At(x)
			} else {
				c = s.em.CellAt(x, abs-sbLen)
			}
			if c == nil {
				row[x] = Cell{Text: " ", W: 1}
				continue
			}
			r := &row[x]
			r.Text = c.Content
			if c.Width == 0 && c.Content == "" {
				r.W = 0
			} else if c.Width >= 2 {
				r.W = 2
			} else {
				r.W = 1
				if r.Text == "" {
					r.Text = " "
				}
			}
			r.Fg, r.Bg, r.UL = encColor(c.Style.Fg), encColor(c.Style.Bg), encColor(c.Style.UnderlineColor)
			r.Attr, r.Ulin = c.Style.Attrs, uint8(c.Style.Underline)
			r.Link = 0
			if c.Link.URL != "" {
				id, ok := linkIdx[c.Link.URL]
				if !ok {
					f.Links = append(f.Links, c.Link.URL)
					id = uint16(len(f.Links) - 1)
					linkIdx[c.Link.URL] = id
				}
				r.Link = id
				if s.hoverOn && c.Link.URL == s.hover {
					r.Ulin = uint8(ansi.UnderlineSingle)
				}
			}
			r.Sel = hasSel && s.sel.contains(abs, x)
		}
	}
	for y := 0; y < rows; y++ {
		var h maphash.Hash
		h.SetSeed(s.seed)
		row := f.Cells[y*cols : (y+1)*cols]
		var b [24]byte
		for i := range row {
			c := &row[i]
			b[0], b[1], b[2], b[3] = byte(c.Fg), byte(c.Fg>>8), byte(c.Fg>>16), byte(c.Fg>>24)
			b[4], b[5], b[6], b[7] = byte(c.Bg), byte(c.Bg>>8), byte(c.Bg>>16), byte(c.Bg>>24)
			b[8], b[9], b[10], b[11] = byte(c.UL), byte(c.UL>>8), byte(c.UL>>16), byte(c.UL>>24)
			b[12], b[13], b[14], b[15] = c.Attr, c.Ulin, c.W, byte(c.Link)
			if c.Sel {
				b[16] = 1
			} else {
				b[16] = 0
			}
			_, _ = h.Write(b[:17])
			_, _ = h.WriteString(c.Text)
		}
		if y == f.CurY {
			var cb [3]byte
			cb[0], cb[1], cb[2] = byte(f.CurX), byte(f.CurX>>8), byte(f.CurStyle)
			_, _ = h.Write(cb[:])
		}
		f.Hash[y] = h.Sum64()
	}
	return f
}

// SelectionText returns the selected text (absolute rows), trailing blanks trimmed per line.
func (s *Session) SelectionText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.sel.Active {
		return ""
	}
	r0, c0, r1, c1 := s.sel.norm()
	sb := s.em.Scrollback()
	sbLen := s.em.ScrollbackLen()
	var out strings.Builder
	for r := r0; r <= r1; r++ {
		var sbd strings.Builder
		for x := 0; x < s.cols; x++ {
			if (r == r0 && x < c0) || (r == r1 && x > c1) {
				continue
			}
			var c *uv.Cell
			if r < sbLen {
				c = sb.CellAt(x, r)
			} else {
				c = s.em.CellAt(x, r-sbLen)
			}
			if c == nil || (c.Width == 0 && c.Content == "") {
				continue
			}
			sbd.WriteString(c.Content)
		}
		out.WriteString(strings.TrimRight(sbd.String(), " "))
		if r != r1 {
			out.WriteByte('\n')
		}
	}
	return out.String()
}

// WordAt returns the [start,end] columns of the word under (absRow, col).
func (s *Session) WordAt(abs, col int) (int, int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	sb := s.em.Scrollback()
	sbLen := s.em.ScrollbackLen()
	get := func(x int) string {
		var c *uv.Cell
		if abs < sbLen {
			c = sb.CellAt(x, abs)
		} else {
			c = s.em.CellAt(x, abs-sbLen)
		}
		if c == nil {
			return " "
		}
		return c.Content
	}
	isW := func(t string) bool {
		return t != "" && t != " " && !strings.ContainsAny(t, " \t\"'`()[]{}<>,;|")
	}
	if !isW(get(col)) {
		return col, col
	}
	a, b := col, col
	for a > 0 && isW(get(a-1)) {
		a--
	}
	for b < s.cols-1 && isW(get(b+1)) {
		b++
	}
	return a, b
}

func (s *Session) SetSel(sel Selection) {
	s.mu.Lock()
	s.sel = sel
	s.mu.Unlock()
	s.gen.Add(1)
}
func (s *Session) Sel() Selection {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sel
}

func (s *Session) Scroll(d int) {
	s.mu.Lock()
	if !s.em.IsAltScreen() {
		s.off += d
		if s.off < 0 {
			s.off = 0
		}
		if m := s.em.ScrollbackLen(); s.off > m {
			s.off = m
		}
	}
	s.mu.Unlock()
	s.gen.Add(1)
}

func (s *Session) SetScrollOff(o int) {
	s.mu.Lock()
	s.off = o
	s.mu.Unlock()
	s.gen.Add(1)
}

func (s *Session) SetHover(url string, on bool) {
	s.mu.Lock()
	ch := s.hover != url || s.hoverOn != on
	s.hover, s.hoverOn = url, on
	s.mu.Unlock()
	if ch {
		s.gen.Add(1)
	}
}

// ModeInfo returns what the program asked for, for the UI's mouse handling.
func (s *Session) ModeInfo() (tracking, alt, appCursor bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mouseTracking(), s.em.IsAltScreen(), s.appCursor
}

// Screen text, for tests.
func (s *Session) ScreenText() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.String()
}

var _ io.Reader = (*cvt.Emulator)(nil)

// theme palette (Flint-like dark)
var palette16 = [16]uint32{
	0x1e1e1e, 0xf14c4c, 0x23d18b, 0xe5c07b, 0x3b8eea, 0xd670d6, 0x29b8db, 0xcccccc,
	0x666666, 0xf55f5f, 0x3be8a0, 0xf5d98b, 0x5aa5ff, 0xe885e8, 0x4fd0ea, 0xffffff,
}

func encColor(c color.Color) uint32 {
	switch v := c.(type) {
	case nil:
		return 0
	case ansi.BasicColor:
		return 0xFF000000 | palette16[v&15]
	case ansi.IndexedColor:
		if v < 16 {
			return 0xFF000000 | palette16[v]
		}
	}
	r, g, b, _ := c.RGBA()
	return 0xFF000000 | uint32(r>>8)<<16 | uint32(g>>8)<<8 | uint32(b>>8)
}
