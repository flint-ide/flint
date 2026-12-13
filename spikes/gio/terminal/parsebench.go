package main

import (
	"bytes"
	"fmt"
	"image/color"
	"io"
	"os"
	"strconv"
	"time"

	"charm.land/cvt"
)

var defFgAlpha = color.NRGBA{0x80, 0x80, 0x80, 0x90}

// runParseBench feeds data to the emulator exactly as the parser goroutine does (64 KiB chunks),
// without a window or a pty: the same thing node/bench.js measures for xterm.js.
func runParseBench(kind string) {
	var data [][]byte
	switch {
	case kind == "seq":
		var b bytes.Buffer
		for i := 1; i <= 2000000; i++ {
			b.WriteString(strconv.Itoa(i))
			b.WriteString("\r\n")
		}
		data = chunk(b.Bytes(), 64<<10)
	case len(kind) > 4 && kind[:4] == "cat:":
		raw, err := os.ReadFile(kind[4:])
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		raw = bytes.ReplaceAll(raw, []byte("\n"), []byte("\r\n")) // as a pty delivers it
		data = chunk(raw, 64<<10)
	default:
		fmt.Fprintln(os.Stderr, "parsebench: seq | cat:<file>")
		os.Exit(2)
	}
	em := cvt.NewEmulator(149, 43)
	em.SetScrollbackSize(10000)
	go io.Copy(io.Discard, em)
	total := 0
	t0 := time.Now()
	for _, c := range data {
		_, _ = em.Write(c)
		total += len(c)
	}
	fmt.Printf("PARSE kind=%s ms=%.0f bytes=%d scrollback=%d\n", kind, float64(time.Since(t0).Microseconds())/1000, total, em.ScrollbackLen())
}

func chunk(b []byte, n int) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		k := min(n, len(b))
		out = append(out, b[:k])
		b = b[k:]
	}
	return out
}

// runDump runs cmd on a pty without a window, waits for it to exit and prints the screen as text and
// the cells of the given row (for checking wide characters, links and so on).
func runDump(cmd string) {
	s, err := NewSession(100, 30, []string{"bash", "-c", cmd}, nil)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	s.Start()
	<-s.Done
	f := s.Snapshot(nil, true)
	fmt.Println(s.ScreenText())
	for y := 0; y < f.Rows; y++ {
		row := f.Cells[y*f.Cols : (y+1)*f.Cols]
		any := false
		for _, c := range row {
			if c.Text != " " && c.Text != "" {
				any = true
			}
		}
		if !any {
			continue
		}
		fmt.Printf("row %d:", y)
		for x, c := range row {
			if c.Text == " " {
				continue
			}
			fmt.Printf(" [%d %q w%d link%d]", x, c.Text, c.W, c.Link)
		}
		fmt.Println()
	}
	fmt.Println("links:", f.Links)
	fmt.Printf("scrollback=%d first=%q\n", f.SbLen, s.firstScrollbackLine())
}

func (s *Session) firstScrollbackLine() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.em.Scrollback().Line(0).String()
}
