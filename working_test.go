package main

import (
	"sync/atomic"
	"testing"
	"time"
)

// Work that begins while a test waits is no data race, and the wait lasts
// until nothing runs. The race detector is what checks the first half.
func TestWorkingWait(t *testing.T) {
	var w working
	w.wait() // nothing runs
	var ended atomic.Int32
	work := func() { time.Sleep(2 * time.Millisecond); ended.Add(1) }
	started := make(chan struct{})
	go func() {
		defer close(started)
		for range 50 {
			w.run(work)
			time.Sleep(time.Millisecond)
		}
	}()
	for range 20 {
		w.wait()
		time.Sleep(time.Millisecond)
	}
	<-started
	w.wait()
	if n := ended.Load(); n != 50 {
		t.Errorf("%d of 50 had ended", n)
	}
}
