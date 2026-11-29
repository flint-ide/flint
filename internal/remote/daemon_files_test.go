//go:build unix

package remote

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

func (f *linkFixture) request(method string, params, result any) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return f.link.Request(ctx, method, params, result)
}

func TestRequestMapsErrorCodes(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.request(remoteproto.MethodRead, remoteproto.Target{Folder: "/srv/a", Path: "x"}, nil); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("before Connect: %v", err)
	}
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	if !f.link.HasFiles() {
		t.Fatal("no files")
	}
	var rr remoteproto.ReadResult
	if err := f.request(remoteproto.MethodRead, remoteproto.Target{Folder: "/srv/a", Path: "x"}, &rr); err != nil {
		t.Fatal(err)
	}
	if b, err := rr.Decode(); err != nil || string(b) != "text" {
		t.Errorf("%q %v", b, err)
	}
	for path, want := range map[string]int{"conflict": remoteproto.CodeConflict, "refused": remoteproto.CodeRefused, "large": remoteproto.CodeTooLarge} {
		err := f.request(remoteproto.MethodWrite, remoteproto.WriteParams{Target: remoteproto.Target{Folder: "/srv/a", Path: path}, Expect: "sha256:" + strings.Repeat("0", 64)}, nil)
		var ref *remoteproto.Refusal
		if !errors.As(err, &ref) || ref.Code != want {
			t.Fatalf("%s: %v", path, err)
		}
		if strings.ContainsRune(ref.Message, 0x1b) {
			t.Errorf("message not cleaned: %q", ref.Message)
		}
		if (want == remoteproto.CodeConflict) != (ref.Version != nil) {
			t.Errorf("%s: version %+v", path, ref.Version)
		}
	}
	if err := f.request(remoteproto.MethodCLI, nil, nil); err == nil {
		t.Error("a request of another kind was sent")
	}
	if err := f.request(remoteproto.MethodSearch, nil, nil); err == nil {
		t.Error("search went through Request")
	}
}

func TestRequestNeverShowsAQuestion(t *testing.T) {
	f := newLinkFixture(t)
	d := newDialogs()
	f.link.cfg.Confirm = d.confirm
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	var rr remoteproto.ReadResult
	if err := f.request(remoteproto.MethodRead, remoteproto.Target{Folder: "/srv/a", Path: "asks"}, &rr); err != nil {
		t.Fatal(err)
	}
	if b, _ := rr.Decode(); string(b) != "false" {
		t.Errorf("answer = %q, want false", b)
	}
	if shown, _ := d.counts(); shown != 0 {
		t.Errorf("%d dialogs shown for a read", shown)
	}
}

func TestOlderDaemonHasNoFiles(t *testing.T) {
	f := newLinkFixture(t)
	t.Setenv("FAKE_DAEMON_NOFILES", "1")
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	if f.link.HasFiles() {
		t.Error("HasFiles")
	}
	if err := f.request(remoteproto.MethodRead, remoteproto.Target{Folder: "/srv/a", Path: "x"}, nil); !errors.Is(err, ErrNoFiles) {
		t.Errorf("= %v", err)
	}
	// The rest still works.
	if _, err := f.call("run", "list"); err != nil {
		t.Errorf("run list: %v", err)
	}
}

func TestSearchRoutesByTokenAndChecksMatches(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var got []remoteproto.Match
	sum, err := f.link.Search(context.Background(), remoteproto.SearchParams{Folder: "/srv/a", Query: "x"}, func(ms []remoteproto.Match) {
		mu.Lock()
		got = append(got, ms...)
		mu.Unlock()
	})
	if err != nil || sum.Matches != 4 {
		t.Fatalf("%+v %v", sum, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(got) != 2 { // the other token's and the control-character match are dropped
		t.Errorf("matches %v", got)
	}
}

func TestSearchFloodIsCancelledAndBounded(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	n, events := 0, 0
	sum, err := f.link.Search(context.Background(), remoteproto.SearchParams{Folder: "/srv/a", Query: "flood"}, func(ms []remoteproto.Match) {
		mu.Lock()
		n += len(ms)
		events++
		mu.Unlock()
	})
	if err != nil || !sum.Truncated {
		t.Fatalf("%+v %v", sum, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if n > remoteproto.MaxSearchResults || events > remoteproto.MaxSearchResults/remoteproto.MaxBatchMatches+1 {
		t.Errorf("%d matches in %d events", n, events)
	}
	// The link still works afterwards.
	if err := f.request(remoteproto.MethodRead, remoteproto.Target{Folder: "/srv/a", Path: "x"}, nil); err != nil {
		t.Errorf("after the flood: %v", err)
	}
}

func TestNewSearchCancelsTheRunningOne(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	first := make(chan error, 1)
	go func() {
		_, err := f.link.Search(context.Background(), remoteproto.SearchParams{Folder: "/srv/a", Query: "hold"}, func([]remoteproto.Match) {})
		first <- err
	}()
	time.Sleep(200 * time.Millisecond)
	sum, err := f.link.Search(context.Background(), remoteproto.SearchParams{Folder: "/srv/a", Query: "x"}, func([]remoteproto.Match) {})
	if err != nil || sum.Matches != 4 {
		t.Fatalf("second: %+v %v", sum, err)
	}
	select {
	case err := <-first:
		if err == nil {
			t.Error("the first search was not cancelled")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first search still runs")
	}
}

func TestLateAndUnknownBatchesAreDropped(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	called := false
	f.link.onSearchBatch([]byte(`{"token":"0123456789abcdef","matches":[{"path":"a","line":1,"text":"x"}]}`))
	_, _ = f.link.Search(context.Background(), remoteproto.SearchParams{Folder: "/srv/a", Query: "x"}, func([]remoteproto.Match) { called = true })
	called = false
	f.link.onSearchBatch([]byte(`{"token":"0123456789abcdef","matches":[{"path":"a","line":1,"text":"x"}]}`))
	if called {
		t.Error("a batch after the search was delivered")
	}
}
