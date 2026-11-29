package hostmode

import (
	"sync/atomic"
	"testing"
	"time"
)

func TestIdleWatch(t *testing.T) {
	const d = 80 * time.Millisecond
	var idle atomic.Bool
	fired := make(chan struct{}, 4)
	w := newIdleWatch(d, idle.Load, func() { fired <- struct{}{} })
	defer w.Stop()

	expectNo := func(why string) {
		t.Helper()
		select {
		case <-fired:
			t.Fatalf("fired: %s", why)
		case <-time.After(3 * d):
		}
	}
	expectFire := func(why string) {
		t.Helper()
		select {
		case <-fired:
		case <-time.After(10 * time.Second):
			t.Fatalf("did not fire: %s", why)
		}
	}

	expectNo("the host was busy from the start") // idle is false at creation
	idle.Store(true)
	w.Poke()
	expectFire("nothing left to serve")

	idle.Store(false)
	w.Poke()
	idle.Store(true)
	w.Poke()
	idle.Store(false)
	w.Poke()
	expectNo("a client came back within the time")

	idle.Store(true)
	w.Poke()
	w.Stop()
	expectNo("stopped")
}

// A host that starts with nothing to do exits too: the spawner is expected to
// connect within the time.
func TestIdleWatchArmsAtCreationWhenIdle(t *testing.T) {
	fired := make(chan struct{}, 1)
	w := newIdleWatch(50*time.Millisecond, func() bool { return true }, func() { fired <- struct{}{} })
	defer w.Stop()
	select {
	case <-fired:
	case <-time.After(10 * time.Second):
		t.Fatal("an idle host never exited")
	}
}

// If the host got busy just as the timer fired, it stays.
func TestIdleWatchChecksAgainWhenTheTimerFires(t *testing.T) {
	var idle atomic.Bool
	idle.Store(true)
	fired := make(chan struct{}, 1)
	w := newIdleWatch(50*time.Millisecond, idle.Load, func() { fired <- struct{}{} })
	defer w.Stop()
	idle.Store(false) // no Poke: the timer fires on a stale view
	select {
	case <-fired:
		t.Fatal("fired although the host was busy")
	case <-time.After(300 * time.Millisecond):
	}
}
