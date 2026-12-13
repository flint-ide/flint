package vt

import (
	"bytes"
	"fmt"
	"strconv"
	"testing"
)

// chunked splits b as a pty read loop would hand it over.
func chunked(b []byte, n int) [][]byte {
	var out [][]byte
	for len(b) > 0 {
		k := min(n, len(b))
		out = append(out, b[:k])
		b = b[k:]
	}
	return out
}

// BenchmarkParseSeq is the spike's T2 parse-only measure (parsebench.go,
// "seq"): the output of `seq 1 2000000` as a pty delivers it (CR LF) in
// 64 KiB chunks into a 149×43 screen with 10,000 lines of scrollback, no
// window and no pty. The spike measured 0.75 s (median of 5) for the bare
// emulator; xterm.js took 1.97 s.
func BenchmarkParseSeq(b *testing.B) {
	var buf bytes.Buffer
	for i := 1; i <= 2000000; i++ {
		buf.WriteString(strconv.Itoa(i))
		buf.WriteString("\r\n")
	}
	benchParse(b, buf.Bytes())
}

// BenchmarkParseDense is dense, source-code-like text with some SGR colour,
// like `cat` of a large file (the spike's T2 cat measure used a 50 MB file;
// this is 8 MB to keep the benchmark short).
func BenchmarkParseDense(b *testing.B) {
	var buf bytes.Buffer
	for i := 0; buf.Len() < 8<<20; i++ {
		fmt.Fprintf(&buf, "\x1b[34m%5d\x1b[0m\tif err := parse%d(buf[%d:], &opts); err != nil { return fmt.Errorf(\"line %d: %%w\", err) } // dense text\r\n", i, i%97, i%4096, i)
	}
	benchParse(b, buf.Bytes())
}

func benchParse(b *testing.B, data []byte) {
	chunks := chunked(data, 64<<10)
	b.SetBytes(int64(len(data)))
	b.ReportAllocs()
	for b.Loop() {
		s := New(149, 43, nil, Options{})
		for _, c := range chunks {
			_, _ = s.Write(c)
		}
		_ = s.Close()
	}
}

// BenchmarkSnapshot is the UI's per-frame copy of a full 149×43 screen.
func BenchmarkSnapshot(b *testing.B) {
	s := New(149, 43, nil, Options{})
	defer s.Close()
	var buf bytes.Buffer
	for i := 0; i < 200; i++ {
		fmt.Fprintf(&buf, "\x1b[3%dm%s\x1b[0m https://example.com/%d\r\n", i%8, bytes.Repeat([]byte("x"), 100), i)
	}
	_, _ = s.Write(buf.Bytes())
	var f *Frame
	b.ReportAllocs()
	for b.Loop() {
		f = s.Snapshot(f)
	}
}
