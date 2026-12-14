// Package shelltest runs a shell without a window, for areas' tests
// (docs/design/native-ui.md, "How to port an area"): a goroutine stands in
// for the window's, so Post, Bus.Subscribe handlers and shell.Go's done run
// one at a time there, as in the app, and tests stay clean under -race.
package shelltest

import (
	"sync"
	"testing"
	"time"

	"flint/nativeui/shell"
	"flint/nativeui/theme"
)

// Host is a shell.Host whose UI goroutine is a goroutine of its own.
type Host struct {
	mu     sync.Mutex
	cond   *sync.Cond
	queue  []func()
	closed bool
	frames int
}

// NewHost starts the host's UI goroutine; it stops when the test ends.
func NewHost(t testing.TB) *Host {
	h := &Host{}
	h.cond = sync.NewCond(&h.mu)
	go h.loop()
	t.Cleanup(func() {
		h.mu.Lock()
		h.closed = true
		h.cond.Broadcast()
		h.mu.Unlock()
	})
	return h
}

func (h *Host) loop() {
	for {
		h.mu.Lock()
		for len(h.queue) == 0 && !h.closed {
			h.cond.Wait()
		}
		if h.closed {
			h.mu.Unlock()
			return
		}
		f := h.queue[0]
		h.queue = h.queue[1:]
		h.mu.Unlock()
		f()
	}
}

// Post queues f for the UI goroutine; safe from any goroutine.
func (h *Host) Post(f func()) {
	h.mu.Lock()
	h.queue = append(h.queue, f)
	h.cond.Signal()
	h.mu.Unlock()
}

// Invalidate counts the frames asked for.
func (h *Host) Invalidate() {
	h.mu.Lock()
	h.frames++
	h.mu.Unlock()
}

// Frames is the number of frames asked for so far.
func (h *Host) Frames() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.frames
}

// Do runs f on the UI goroutine and waits for it.
func (h *Host) Do(f func()) {
	done := make(chan struct{})
	h.Post(func() { f(); close(done) })
	<-done
}

// Eventually waits (up to 5 s) until cond, run on the UI goroutine, is true:
// for what the areas' off-loop work (shell.Go) does.
func (h *Host) Eventually(t testing.TB, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		var ok bool
		h.Do(func() { ok = cond() })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("condition not met in 5s")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// New makes a shell (dark theme) on a test host.
func New(t testing.TB, mac bool) (*shell.Shell, *Host) {
	h := NewHost(t)
	return shell.New(shell.Options{Host: h, Theme: theme.Default(true), Mac: mac}), h
}
