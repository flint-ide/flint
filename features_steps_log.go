package main

import (
	"bytes"
	"fmt"
	"slices"
	"strings"
	"sync"
	"unicode/utf8"

	"flint/internal/mcptools"
	"flint/internal/redact"
)

// A script step's whole output (docs/design/script-output.md, "Capturing the
// output"): what the run printed, kept while it runs as its beginning and
// its end, so a failure early in a long output and the summary at its end
// both reach the workflow.

const (
	// maxStepLogHead is how much of the beginning is kept.
	maxStepLogHead = 128 << 10
	// maxStepLog bounds the tail kept while the run prints (trimmed back to
	// it past twice as much) and the text Text returns.
	maxStepLog = 1 << 20
	// leftOutRoom is what the line between the beginning and the end takes.
	leftOutRoom = 64
)

// stepLog keeps the raw output of one run: its first maxStepLogHead bytes
// and its last maxStepLog to 2*maxStepLog bytes, with a count of the bytes
// dropped between them.
type stepLog struct {
	mu      sync.Mutex
	head    []byte
	tail    []byte
	dropped int64
}

// Write appends output; past twice the bound the oldest part of the tail
// is dropped, so a write only appends.
func (l *stepLog) Write(data []byte) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if room := maxStepLogHead - len(l.head); room > 0 {
		n := min(room, len(data))
		l.head = append(l.head, data[:n]...)
		data = data[n:]
	}
	l.tail = append(l.tail, data...)
	if len(l.tail) > 2*maxStepLog {
		drop := len(l.tail) - maxStepLog
		l.dropped += int64(drop)
		l.tail = slices.Clone(l.tail[drop:])
	}
}

// leftOutMark stands between the beginning and the end while the text is
// redacted: PlainText drops NUL bytes, so no output can forge it.
const leftOutMark = "\x00left out\x00"

// Text is what the run printed as plain text, redacted, at most maxStepLog
// bytes: all of it, or its beginning and its end with a line saying how
// much was left out between them (cut).
func (l *stepLog) Text() (text string, cut bool) {
	l.mu.Lock()
	head, tail, dropped := slices.Clone(l.head), slices.Clone(l.tail), l.dropped
	l.mu.Unlock()
	if dropped == 0 {
		s := redact.Secrets(mcptools.PlainText(append(head, tail...)))
		if len(s) <= maxStepLog {
			return s, false
		}
		h := s[:lineCut(s, maxStepLogHead)]
		return fitLog(h, s[len(h):], 0)
	}
	// The tail from its first newline: a cut escape sequence or half line
	// is dropped with what came before it.
	if i := bytes.IndexByte(tail, '\n'); i >= 0 {
		dropped += int64(i + 1)
		tail = tail[i+1:]
	}
	// Redacted as one text: a secret is never split at a boundary made here.
	s := redact.Secrets(mcptools.PlainText(head) + "\n" + leftOutMark + "\n" + mcptools.PlainText(tail))
	h, rest, ok := strings.Cut(s, "\n"+leftOutMark+"\n")
	if !ok {
		h, rest = s[:lineCut(s, maxStepLogHead)], s[lineCut(s, maxStepLogHead):]
	}
	return fitLog(h, rest, dropped)
}

// fitLog joins the beginning h and the end rest of a text with a line
// saying how much was left out (leftOut bytes, and what is cut from rest
// here), within maxStepLog.
func fitLog(h, rest string, leftOut int64) (string, bool) {
	h = h[:lineCut(h, maxStepLogHead)]
	if room := maxStepLog - len(h) - leftOutRoom; len(rest) > room {
		t := keepEnd(rest, room)
		if i := strings.IndexByte(t, '\n'); i >= 0 {
			t = t[i+1:]
		}
		leftOut += int64(len(rest) - len(t))
		rest = t
	}
	return strings.TrimRight(h, "\n") + "\n" + leftOutLine(leftOut) + "\n" + strings.TrimLeft(rest, "\n"), true
}

// leftOutLine says how much of an output was left out.
func leftOutLine(n int64) string {
	return fmt.Sprintf("… %d KiB left out …", max(1, (n+512)>>10))
}

// lineCut is the length of the beginning of s to keep within n bytes: up
// to its last newline, else at a rune.
func lineCut(s string, n int) int {
	if len(s) <= n {
		return len(s)
	}
	if i := strings.LastIndexByte(s[:n], '\n'); i > 0 {
		return i + 1
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return n
}

// capture keeps the output of run id from now until it ends (call it
// before the run starts); the step reads it with Text after the end.
func (e *runEvents) capture(id string) *stepLog {
	e.mu.Lock()
	defer e.mu.Unlock()
	l := &stepLog{}
	if e.logs == nil {
		e.logs = map[string]*stepLog{}
	}
	e.logs[id] = l
	return l
}

// stepLogOf is the capture of run id, nil when none.
func (e *runEvents) stepLogOf(id string) *stepLog {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.logs[id]
}
