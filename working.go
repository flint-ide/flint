package main

import "sync"

// working counts work in the background, for tests to wait for. Unlike a
// sync.WaitGroup, it lets work begin while a test already waits: the event
// pipeline starts chats whenever it likes.
type working struct {
	mu   sync.Mutex
	n    int
	idle chan struct{} // closed when n is 0 again; nil when nobody waits
}

// run starts f in the background.
func (w *working) run(f func()) {
	w.mu.Lock()
	w.n++
	w.mu.Unlock()
	go func() {
		defer w.done()
		f()
	}()
}

func (w *working) done() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.n--; w.n == 0 && w.idle != nil {
		close(w.idle)
		w.idle = nil
	}
}

// wait returns when nothing runs.
func (w *working) wait() {
	w.mu.Lock()
	if w.n == 0 {
		w.mu.Unlock()
		return
	}
	if w.idle == nil {
		w.idle = make(chan struct{})
	}
	idle := w.idle
	w.mu.Unlock()
	<-idle
}
