//go:build unix

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

// codeFixture is a link to a fake daemon that serves stage (c).
type codeFixture struct {
	*env
	link *DaemonLink
	mu   sync.Mutex
	lang []LanguageEvent
	deb  map[string][]remoteproto.DebugEvent
	ask  int
}

func newCodeFixture(t *testing.T, served bool) *codeFixture {
	t.Helper()
	e := newDaemonEnv(t)
	if served {
		t.Setenv("FAKE_DAEMON_CODE", "1")
	}
	f := &codeFixture{env: e, deb: map[string][]remoteproto.DebugEvent{}}
	l, err := NewDaemonLink(DaemonConfig{
		Machine: testMachine(), Version: "test",
		OnLanguage: func(ev LanguageEvent) { f.mu.Lock(); f.lang = append(f.lang, ev); f.mu.Unlock() },
		Confirm: func(context.Context, remoteproto.ConfirmParams) bool {
			f.mu.Lock()
			f.ask++
			f.mu.Unlock()
			return true
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.link = l
	t.Cleanup(func() { _ = l.Close() })
	if err := l.Connect(); err != nil {
		t.Fatal(err)
	}
	return f
}

func (f *codeFixture) register(id string) func() {
	f.t.Helper()
	unreg, err := f.link.RegisterDebug(id, func(ev remoteproto.DebugEvent) {
		f.mu.Lock()
		f.deb[id] = append(f.deb[id], ev)
		f.mu.Unlock()
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return unreg
}

func (f *codeFixture) events(id string) []remoteproto.DebugEvent {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]remoteproto.DebugEvent(nil), f.deb[id]...)
}

func (f *codeFixture) start(id, config string) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	var res remoteproto.DebugStartResult
	return f.link.CodeRequest(ctx, remoteproto.MethodDapStart, remoteproto.DebugStartParams{Folder: "/srv/a", Session: id, Config: config}, &res)
}

func names(evs []remoteproto.DebugEvent) []string {
	var out []string
	for _, e := range evs {
		out = append(out, e.Name)
	}
	return out
}

func TestDaemonLinkCodeHasMethods(t *testing.T) {
	f := newCodeFixture(t, true)
	if !f.link.HasLanguages() || !f.link.HasDebug() {
		t.Error("a daemon that lists the methods has languages and debugging")
	}
	if err := f.start("s1", "x"); err != nil {
		t.Fatal(err)
	}
}

func TestDaemonLinkOlderDaemonServesNoCode(t *testing.T) {
	f := newCodeFixture(t, false)
	if f.link.HasLanguages() || f.link.HasDebug() {
		t.Error("an older daemon has neither")
	}
	err := f.link.CodeRequest(context.Background(), remoteproto.MethodLSPHover, remoteproto.DocPos{Folder: "/srv/a", Path: "a.go"}, &remoteproto.HoverResult{})
	if !errors.Is(err, ErrNoCode) {
		t.Errorf("err = %v", err)
	}
	// Everything else still works.
	if _, err := f.link.Call(context.Background(), "/srv/a", []string{"run", "list"}, nil); err != nil {
		t.Errorf("run list = %v", err)
	}
	if err := f.link.CodeRequest(context.Background(), remoteproto.MethodRead, nil, nil); err == nil {
		t.Error("a stage (b) method went through CodeRequest")
	}
}

func TestDaemonLinkCodeRequestsHoldTwoPlaces(t *testing.T) {
	f := newCodeFixture(t, true)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var waits []chan error
	for range 4 { // two get a place, two wait on the desktop
		ch := make(chan error, 1)
		waits = append(waits, ch)
		go func() {
			ch <- f.link.CodeRequest(ctx, remoteproto.MethodLSPReferences, remoteproto.DocPos{Folder: "/srv/a", Path: "a.go"}, &remoteproto.LocationsResult{})
		}()
	}
	time.Sleep(200 * time.Millisecond)
	// A read, and a write, still go through.
	rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
	defer rcancel()
	var list remoteproto.ListResult
	if err := f.link.Request(rctx, remoteproto.MethodList, remoteproto.Target{Folder: "/srv/a"}, &list); err != nil {
		t.Errorf("fs.list with two references waiting = %v", err)
	}
	var ver remoteproto.Version
	if err := f.link.Request(rctx, remoteproto.MethodWrite, remoteproto.WriteParams{Folder: "/srv/a", Path: "x", Expect: "sha256:" + strings.Repeat("0", 64)}, &ver); err != nil {
		t.Errorf("fs.write with two references waiting = %v", err)
	}
	if err := os.WriteFile(filepath.Join(f.fake, "release"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for i, ch := range waits {
		if err := <-ch; err != nil {
			t.Errorf("references %d = %v", i, err)
		}
	}
}

func TestDaemonLinkCodeCallsAreNeverInteractive(t *testing.T) {
	f := newCodeFixture(t, true)
	var res remoteproto.HoverResult
	if err := f.link.CodeRequest(context.Background(), remoteproto.MethodLSPHover, remoteproto.DocPos{Folder: "/srv/a", Path: "asks"}, &res); err != nil {
		t.Fatal(err)
	}
	if res.Text != "false" {
		t.Errorf("the question was answered %q, want no", res.Text)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.ask != 0 {
		t.Errorf("%d dialogs were shown for a stage (c) call", f.ask)
	}
}

func TestDaemonLinkLanguageNoticesAreCheckedAndBounded(t *testing.T) {
	f := newCodeFixture(t, true)
	var res remoteproto.HoverResult
	if err := f.link.CodeRequest(context.Background(), remoteproto.MethodLSPHover, remoteproto.DocPos{Folder: "/srv/a", Path: "notices"}, &res); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the valid notices", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		return len(f.lang) >= 2
	})
	time.Sleep(200 * time.Millisecond)
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.lang) != 2 {
		t.Fatalf("%d language events, want 2 (the others are dropped): %+v", len(f.lang), f.lang)
	}
	if d := f.lang[0].Diagnostics; d == nil || d.Path != "a.go" || d.Diagnostics[0].Message != "m[31m" {
		t.Errorf("diagnostics = %+v", f.lang[0])
	}
	if s := f.lang[1].Status; s == nil || s.State != remoteproto.StateRestricted || s.Message != "Restricted [31mMode" {
		t.Errorf("status = %+v", f.lang[1])
	}
}

func TestDaemonLinkDebugEventsAreRoutedBySession(t *testing.T) {
	f := newCodeFixture(t, true)
	f.register("s1")
	if err := f.start("s1", "x"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the session's events", func() bool { return len(f.events("s1")) >= 2 })
	time.Sleep(200 * time.Millisecond)
	evs := f.events("s1")
	if got := strings.Join(names(evs), ","); got != "stopped,output" {
		t.Errorf("events = %s (another session's, an unknown event and a bad body are dropped)", got)
	}
	if len(f.events("someoneelse")) != 0 {
		t.Error("an unregistered session got events")
	}
	if !strings.Contains(string(evs[1].Body), `"hi[31m\n"`) {
		t.Errorf("output = %s", evs[1].Body)
	}
	if _, err := f.link.RegisterDebug("s1", func(remoteproto.DebugEvent) {}); err == nil {
		t.Error("a session registered twice")
	}
	if _, err := f.link.RegisterDebug("../x", func(remoteproto.DebugEvent) {}); err == nil {
		t.Error("an invalid session id was registered")
	}
}

func TestDaemonLinkEndedUnregistersTheSession(t *testing.T) {
	f := newCodeFixture(t, true)
	f.register("s1")
	if err := f.start("s1", "ends"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "ended", func() bool { return strings.Contains(strings.Join(names(f.events("s1")), ","), "ended") })
	time.Sleep(200 * time.Millisecond)
	if got := strings.Join(names(f.events("s1")), ","); !strings.HasSuffix(got, "terminated,ended") {
		t.Errorf("events = %s: nothing follows ended", got)
	}
}

func TestDaemonLinkEventFloodEndsTheSession(t *testing.T) {
	f := newCodeFixture(t, true)
	f.register("s1")
	if err := f.start("s1", "flood"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the session to end", func() bool { return strings.Contains(strings.Join(names(f.events("s1")), ","), "ended") })
	evs := f.events("s1")
	last := evs[len(evs)-1]
	if last.Name != "ended" || !strings.Contains(string(last.Body), ReasonFlood) {
		t.Errorf("last = %+v", last)
	}
	if len(evs) > remoteproto.MaxDebugEvents+1 {
		t.Errorf("%d events delivered", len(evs))
	}
	// The daemon is told to stop the session.
	eventually(t, "dap.stop", func() bool { _, err := os.Stat(filepath.Join(f.fake, "stop.s1")); return err == nil })
}

func TestDaemonLinkOutputIsBounded(t *testing.T) {
	f := newCodeFixture(t, true)
	f.register("s1")
	if err := f.start("s1", "outputflood"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(time.Second)
	total := 0
	for _, ev := range f.events("s1") {
		total += len(ev.Body)
	}
	if total > remoteproto.MaxOutputRate+8<<10 {
		t.Errorf("%d bytes of output delivered in a second, the limit is %d", total, remoteproto.MaxOutputRate)
	}
	if total < remoteproto.MaxOutputRate/2 {
		t.Errorf("only %d bytes delivered", total)
	}
}

func TestDaemonLinkDroppedLinkEndsTheSessions(t *testing.T) {
	f := newCodeFixture(t, true)
	f.register("s1")
	f.killSSH()
	eventually(t, "ended", func() bool { return strings.Contains(strings.Join(names(f.events("s1")), ","), "ended") })
	evs := f.events("s1")
	if last := evs[len(evs)-1]; !strings.Contains(string(last.Body), ReasonDropped) {
		t.Errorf("last = %+v", last)
	}
	eventually(t, "the language handler to hear of it", func() bool {
		f.mu.Lock()
		defer f.mu.Unlock()
		for _, ev := range f.lang {
			if ev.Disconnected {
				return true
			}
		}
		return false
	})
}
