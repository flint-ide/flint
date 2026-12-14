package diff

import "sync"

// task runs one backend call at a time on a goroutine and hands its result
// to the UI goroutine, which polls it in Layout. Starting a new run makes
// the previous one's result be dropped (the web views' `cancelled` flag).
type task[T any] struct {
	mu    sync.Mutex
	gen   int
	busy  bool
	ready bool
	val   T
	err   error
	done  chan struct{}
}

// start runs fn on a new goroutine; invalidate (may be nil) is called when
// it finishes, from that goroutine.
func (t *task[T]) start(invalidate func(), fn func() (T, error)) {
	t.mu.Lock()
	t.gen++
	gen := t.gen
	t.busy, t.ready = true, false
	done := make(chan struct{})
	t.done = done
	t.mu.Unlock()
	go func() {
		v, err := fn()
		t.mu.Lock()
		if gen == t.gen {
			t.val, t.err, t.ready, t.busy = v, err, true, false
		}
		t.mu.Unlock()
		close(done)
		if invalidate != nil {
			invalidate()
		}
	}()
}

// take returns the finished run's result once.
func (t *task[T]) take() (v T, err error, ok bool) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.ready {
		return v, nil, false
	}
	t.ready = false
	return t.val, t.err, true
}

// running reports whether a run is under way.
func (t *task[T]) running() bool {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.busy
}

// wait blocks until the latest run finished (tests).
func (t *task[T]) wait() {
	t.mu.Lock()
	d := t.done
	t.mu.Unlock()
	if d != nil {
		<-d
	}
}
