package main

// A synthetic byte source for the terminal (-synth): it feeds the emulator and the renderer
// the same kind of output as `seq 1 N` or `cat bigfile`, with no shell and no pty, so the
// same benchmark runs on Windows (no pty) and measures only parser + renderer + GPU.
//
//	seq:N     the lines "1\n2\n...N\n" (like `seq 1 N`)
//	dense:MB  MB megabytes of dense, source-code-like lines (like `cat` of a big text file)
//	file:PATH the contents of a file

import (
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
)

type synthSource struct {
	r io.Reader
}

// Write discards the emulator's replies (device attributes and so on).
func (s *synthSource) Write(b []byte) (int, error) { return len(b), nil }
func (s *synthSource) Read(b []byte) (int, error)  { return s.r.Read(b) }

func newSynth(spec string) (*synthSource, error) {
	kind, arg, _ := strings.Cut(spec, ":")
	switch kind {
	case "seq":
		n, err := strconv.Atoi(arg)
		if err != nil || n < 1 {
			return nil, fmt.Errorf("synth seq:N needs a number, got %q", arg)
		}
		return &synthSource{&lineGen{n: n, line: func(i int) string { return strconv.Itoa(i) + "\n" }}}, nil
	case "dense":
		mb, err := strconv.Atoi(arg)
		if err != nil || mb < 1 {
			return nil, fmt.Errorf("synth dense:MB needs a number, got %q", arg)
		}
		g := &lineGen{n: 1 << 30, limit: int64(mb) << 20, line: func(i int) string {
			return fmt.Sprintf("\tif err := parse%d(buf[%d:], &opts); err != nil { return fmt.Errorf(\"line %d: %%w\", err) } // dense text\n", i%97, i%4096, i)
		}}
		return &synthSource{g}, nil
	case "file":
		f, err := os.Open(arg)
		if err != nil {
			return nil, err
		}
		return &synthSource{f}, nil
	}
	return nil, fmt.Errorf("unknown -synth %q (seq:N, dense:MB, file:PATH)", spec)
}

type lineGen struct {
	n     int
	limit int64 // stop after this many bytes (0: no limit)
	line  func(i int) string
	i     int
	sent  int64
	buf   []byte
}

func (g *lineGen) Read(b []byte) (int, error) {
	n := 0
	for n < len(b) {
		if len(g.buf) == 0 {
			if g.i >= g.n || (g.limit > 0 && g.sent >= g.limit) {
				break
			}
			g.i++
			g.buf = []byte(g.line(g.i))
		}
		c := copy(b[n:], g.buf)
		g.buf = g.buf[c:]
		n += c
		g.sent += int64(c)
	}
	if n == 0 {
		return 0, io.EOF
	}
	return n, nil
}
