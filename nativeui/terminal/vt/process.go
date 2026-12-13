package vt

import (
	"errors"
	"io"
	"sync"
	"time"
)

// Process is the program side of a terminal: its output, its input and its
// window size. A PTY (internal/terminal's console on Unix, ConPTY on
// Windows) or a stream such as a container's attach connection fits it.
type Process interface {
	io.Reader // the program's output
	io.Writer // the program's input
	// Resize tells the program the grid size (TIOCSWINSZ, then SIGWINCH).
	Resize(cols, rows int) error
}

// pumpChunk is the most output parsed under one hold of the screen's lock:
// the spike's measure, which kept the UI from ever waiting on the parser.
const pumpChunk = 128 << 10

// Pump feeds r's output to s until r ends, calling notify (if not nil) after
// every chunk. It returns nil at io.EOF and r's error otherwise. Reading
// runs on its own goroutine so the next read overlaps parsing.
func Pump(r io.Reader, s *Screen, notify func()) error {
	chunks := make(chan []byte, 32)
	free := make(chan []byte, cap(chunks)+2)
	var readErr error
	go func() {
		defer close(chunks)
		for {
			var buf []byte
			select {
			case buf = <-free:
			default:
				buf = make([]byte, pumpChunk)
			}
			n, err := r.Read(buf[:pumpChunk])
			if n > 0 {
				chunks <- buf[:n]
			}
			if err != nil {
				if !errors.Is(err, io.EOF) {
					readErr = err
				}
				return
			}
		}
	}()
	for c := range chunks {
		// A closed screen refuses writes; keep reading so the program
		// isn't blocked on a full pipe.
		_, _ = s.Write(c)
		select {
		case free <- c[:cap(c)]:
		default:
		}
		if notify != nil {
			notify()
		}
	}
	return readErr // written before chunks was closed
}

// Throttle returns a function that calls f at most once per d, and always
// once more after the last call, so the final state is shown. It is meant
// for a window's Invalidate in Pump's notify: the spike asked for a frame at
// most every 8 ms, which kept a flood of output from flooding the UI.
func Throttle(d time.Duration, f func()) func() {
	var (
		mu      sync.Mutex
		last    time.Time
		pending bool
	)
	return func() {
		mu.Lock()
		now := time.Now()
		if since := now.Sub(last); since >= d {
			last = now
			mu.Unlock()
			f()
			return
		}
		if pending {
			mu.Unlock()
			return
		}
		pending = true
		wait := d - now.Sub(last)
		mu.Unlock()
		time.AfterFunc(wait, func() {
			mu.Lock()
			pending = false
			last = time.Now()
			mu.Unlock()
			f()
		})
	}
}
