//go:build unix

package remote

import (
	"context"
	"errors"
	"runtime"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

// dialogs stands in for the native dialog, which cannot be taken back: a
// question stays on screen until the test closes it, whatever its ctx says.
type dialogs struct {
	mu      sync.Mutex
	open    int
	maxOpen int
	shown   []string
	close   chan struct{}
}

func newDialogs() *dialogs { return &dialogs{close: make(chan struct{})} }

func (d *dialogs) confirm(_ context.Context, q remoteproto.ConfirmParams) bool {
	d.mu.Lock()
	d.open++
	d.maxOpen = max(d.maxOpen, d.open)
	d.shown = append(d.shown, q.Title)
	d.mu.Unlock()
	<-d.close
	d.mu.Lock()
	d.open--
	d.mu.Unlock()
	return true
}

func (d *dialogs) counts() (shown, maxOpen int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return len(d.shown), d.maxOpen
}

func TestDaemonLinkCancelledQuestionDoesNotStackDialogs(t *testing.T) {
	f := newLinkFixture(t)
	d := newDialogs()
	f.link.cfg.Confirm = d.confirm
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	// The remote asks, cancels its question while the dialog is up, and asks
	// again in the same call: the second is refused (one question per call),
	// and the first dialog stays the only one.
	res, err := f.call("run", "approve", "again")
	if err != nil || res.Stdout != "first=cancelled second=false\n" {
		t.Fatalf("approve = %+v, %v", res, err)
	}
	if shown, _ := d.counts(); shown != 1 {
		t.Fatalf("%d dialogs shown, want 1", shown)
	}
	// A new approval while the cancelled question's dialog is still on
	// screen waits for it to close.
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	done := make(chan remoteproto.CLIResult, 1)
	go func() {
		r, _ := f.link.Call(ctx, "/srv/a", []string{"run", "approve", "r2"}, nil)
		done <- r
	}()
	time.Sleep(300 * time.Millisecond)
	if shown, _ := d.counts(); shown != 1 {
		t.Fatalf("a second dialog was shown while the first was on screen (%d)", shown)
	}
	close(d.close)
	select {
	case r := <-done:
		if r.Stdout != "approved r2\n" {
			t.Errorf("second approval = %+v", r)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the second approval never finished")
	}
	if shown, maxOpen := d.counts(); shown != 2 || maxOpen != 1 {
		t.Errorf("shown %d, at most %d open at once; want 2 and 1", shown, maxOpen)
	}
}

func TestDaemonLinkRefusesAQuestionDuringARead(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	res, err := f.call("run", "show", "r1")
	if err != nil || res.Stdout != "answer=false\n" {
		t.Fatalf("show = %+v, %v", res, err)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) != 0 {
		t.Errorf("a question during a read reached the dialog: %+v", f.asked)
	}
}

func TestDaemonLinkQueuedQuestionOfAnEndedCallIsNotShown(t *testing.T) {
	f := newLinkFixture(t)
	d := newDialogs()
	f.link.cfg.Confirm = d.confirm
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	bg, bgCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer bgCancel()
	first := f.callAsync(bg, "run", "approve", "r1")
	eventually(t, "the first dialog", func() bool { n, _ := d.counts(); return n == 1 })

	ctx, cancel := context.WithCancel(bg)
	second := f.callAsync(ctx, "run", "approve", "r2")
	time.Sleep(200 * time.Millisecond) // its question waits behind the first dialog
	cancel()
	if err := <-second; !errors.Is(err, context.Canceled) {
		t.Fatalf("the cancelled approval = %v", err)
	}
	close(d.close)
	if err := <-first; err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond)
	if shown, _ := d.counts(); shown != 1 {
		t.Errorf("the question of an ended call was shown (%d dialogs)", shown)
	}
}

func TestDaemonLinkCoalescesAFloodOfChanges(t *testing.T) {
	f := newLinkFixture(t)
	var events atomic.Int32
	f.link.cfg.OnChanged = func(c remoteproto.Changed) {
		events.Add(1)
		f.mu.Lock()
		f.changed = append(f.changed, c)
		f.mu.Unlock()
	}
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	before := runtime.NumGoroutine()
	start := time.Now()
	if _, err := f.call("task", "list"); err != nil {
		t.Fatal(err)
	}
	// The last of the burst arrives once, after at most ChangedEvery.
	eventually(t, "the last change", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		n := len(f.changed)
		return n > 0 && f.changed[n-1].ChatSeqs["abcdefgh"] == 999
	})
	elapsed := time.Since(start)
	limit := int32(elapsed/remoteproto.ChangedEvery) + 2
	if n := events.Load(); n > limit {
		t.Errorf("1000 notifications in %v made %d events, want at most %d", elapsed, n, limit)
	}
	// Nothing is left waiting per notification.
	eventually(t, "no goroutine per notification", func() bool { return runtime.NumGoroutine() <= before+5 })
	f.mu.Lock()
	defer f.mu.Unlock()
	var tasks, runs bool
	for _, c := range f.changed {
		tasks, runs = tasks || c.Tasks, runs || c.Runs
	}
	if !tasks || !runs {
		t.Errorf("topics lost in the merge: %+v", f.changed)
	}
}
