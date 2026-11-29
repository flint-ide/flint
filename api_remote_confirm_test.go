package main

import (
	"context"
	"sync"
	"testing"
	"time"

	"flint/internal/remoteproto"
	"flint/internal/settings"
)

// fakeDialogs is a.ask for these tests: each dialog stays on screen until
// the test closes it.
type fakeDialogs struct {
	mu      sync.Mutex
	open    int
	maxOpen int
	shown   []string
	close   chan struct{}
}

func (d *fakeDialogs) ask(title, _, _ string) bool {
	d.mu.Lock()
	d.open++
	d.maxOpen = max(d.maxOpen, d.open)
	d.shown = append(d.shown, title)
	d.mu.Unlock()
	<-d.close
	d.mu.Lock()
	d.open--
	d.mu.Unlock()
	return true
}

func (d *fakeDialogs) state() (shown []string, maxOpen int) {
	d.mu.Lock()
	defer d.mu.Unlock()
	return append([]string(nil), d.shown...), d.maxOpen
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var confirmBox = settings.Machine{ID: "box", Name: "Build box"}

// A remote question takes its turn with the local confirmations: the two
// dialogs are never on screen together.
func TestAskRemoteWaitsForLocalDialogs(t *testing.T) {
	d := &fakeDialogs{close: make(chan struct{})}
	a := &App{ask: d.ask}
	local := make(chan bool, 1)
	go func() { local <- a.askUser("Create a pull request?", "…", "Push") }()
	waitFor(t, "the local dialog", func() bool { s, _ := d.state(); return len(s) == 1 })

	remote := make(chan bool, 1)
	go func() {
		remote <- a.askRemote(context.Background(), confirmBox, remoteproto.ConfirmParams{Title: "Approve this step?", OK: "Approve"})
	}()
	time.Sleep(100 * time.Millisecond)
	if s, _ := d.state(); len(s) != 1 {
		t.Fatalf("the remote question was shown over the local one: %v", s)
	}
	close(d.close)
	if !<-local || !<-remote {
		t.Error("an answer was lost")
	}
	shown, maxOpen := d.state()
	if len(shown) != 2 || maxOpen != 1 || shown[1] != "On Build box: Approve this step?" {
		t.Errorf("shown %q, at most %d at once", shown, maxOpen)
	}
}

// A remote question whose call ended while it waited for its turn is never
// shown; one whose ctx ends while it is on screen answers no when it closes,
// and the next dialog waits for that.
func TestAskRemoteCancelled(t *testing.T) {
	d := &fakeDialogs{close: make(chan struct{})}
	a := &App{ask: d.ask}
	local := make(chan bool, 1)
	go func() { local <- a.askUser("local", "…", "OK") }()
	waitFor(t, "the local dialog", func() bool { s, _ := d.state(); return len(s) == 1 })
	ctx, cancel := context.WithCancel(context.Background())
	remote := make(chan bool, 1)
	go func() { remote <- a.askRemote(ctx, confirmBox, remoteproto.ConfirmParams{Title: "queued", OK: "OK"}) }()
	time.Sleep(50 * time.Millisecond)
	cancel()
	close(d.close)
	<-local
	if <-remote {
		t.Error("a cancelled question answered yes")
	}
	if s, _ := d.state(); len(s) != 1 {
		t.Errorf("a cancelled question was shown: %v", s)
	}

	d2 := &fakeDialogs{close: make(chan struct{})}
	a.ask = d2.ask
	ctx, cancel = context.WithCancel(context.Background())
	go func() {
		remote <- a.askRemote(ctx, confirmBox, remoteproto.ConfirmParams{Title: "on screen", OK: "OK"})
	}()
	waitFor(t, "the remote dialog", func() bool { s, _ := d2.state(); return len(s) == 1 })
	cancel()
	go func() { local <- a.askUser("next", "…", "OK") }()
	time.Sleep(100 * time.Millisecond)
	if s, _ := d2.state(); len(s) != 1 {
		t.Fatalf("a dialog was shown over the cancelled question's: %v", s)
	}
	close(d2.close)
	if <-remote {
		t.Error("a question cancelled on screen answered yes")
	}
	<-local
	if _, maxOpen := d2.state(); maxOpen != 1 {
		t.Errorf("%d dialogs at once", maxOpen)
	}
}
