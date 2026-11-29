//go:build unix

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

func (f *linkFixture) release() {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.fake, "release"), nil, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// callAsync starts a call and reports its result on the returned channel.
func (f *linkFixture) callAsync(ctx context.Context, args ...string) <-chan error {
	ch := make(chan error, 1)
	go func() {
		_, err := f.link.Call(ctx, "/srv/a", args, nil)
		ch <- err
	}()
	return ch
}

func TestDaemonLinkCallsPastTheLimitWait(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var chans []<-chan error
	for i := 0; i < remoteproto.MaxInFlight*3+1; i++ {
		chans = append(chans, f.callAsync(ctx, "run", "log", "abc"))
	}
	time.Sleep(100 * time.Millisecond) // the first four hold their slots, the rest wait
	f.release()
	for i, ch := range chans {
		if err := <-ch; err != nil {
			t.Errorf("call %d = %v, want it to wait for a slot and succeed", i, err)
		}
	}
}

func TestDaemonLinkInteractiveCallsLeaveRoomForReads(t *testing.T) {
	f := newLinkFixture(t)
	block := make(chan struct{})
	f.link.cfg.Confirm = func(ctx context.Context, _ remoteproto.ConfirmParams) bool {
		select {
		case <-block:
		case <-ctx.Done():
		}
		return true
	}
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var appr []<-chan error
	for i := 0; i < 3; i++ { // two take the interactive places, the third waits
		appr = append(appr, f.callAsync(ctx, "run", "approve", "abcdefgh"))
	}
	time.Sleep(100 * time.Millisecond)
	for i := 0; i < 2; i++ {
		rctx, rcancel := context.WithTimeout(ctx, 5*time.Second)
		if _, err := f.link.Call(rctx, "/srv/a", []string{"run", "list"}, nil); err != nil {
			t.Errorf("read %d with approvals pending = %v", i, err)
		}
		rcancel()
	}
	select {
	case err := <-appr[2]:
		t.Fatalf("the third approval did not wait: %v", err)
	default:
	}
	close(block)
	for i, ch := range appr {
		if err := <-ch; err != nil {
			t.Errorf("approval %d = %v", i, err)
		}
	}
}

func TestDaemonLinkWaitingCallEnds(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	bg, bgCancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer bgCancel()
	for i := 0; i < remoteproto.MaxInFlight; i++ {
		f.callAsync(bg, "run", "log", "abc")
	}
	time.Sleep(100 * time.Millisecond)

	ctx, cancel := context.WithCancel(context.Background())
	w := f.callAsync(ctx, "run", "list")
	time.Sleep(50 * time.Millisecond)
	cancel()
	select {
	case err := <-w:
		if !errors.Is(err, context.Canceled) {
			t.Errorf("a cancelled waiting call = %v, want context.Canceled", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a cancelled waiting call did not return")
	}

	w = f.callAsync(bg, "run", "list")
	time.Sleep(50 * time.Millisecond)
	f.killSSH()
	select {
	case err := <-w:
		if !errors.Is(err, ErrNotConnected) {
			t.Errorf("a waiting call when the link drops = %v, want ErrNotConnected", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("a waiting call did not fail when the link dropped")
	}
}

// TestDaemonLinkLongCallsShareOneBudget takes both long places with every mix
// of interactive and stage (c) calls: a read and a write still go through.
func TestDaemonLinkLongCallsShareOneBudget(t *testing.T) {
	for _, tc := range []struct {
		name       string
		appr, refs int
	}{{"interactive and code", 1, 1}, {"two code", 0, 2}, {"two interactive", 2, 0}} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("FAKE_DAEMON_CODE", "1")
			f := newLinkFixture(t)
			block := make(chan struct{})
			f.link.cfg.Confirm = func(ctx context.Context, _ remoteproto.ConfirmParams) bool {
				select {
				case <-block:
				case <-ctx.Done():
				}
				return true
			}
			if err := f.link.Connect(); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
			defer cancel()
			var chans []<-chan error
			// One more of each kind than fits, so the extras wait for a place.
			for i := 0; i < tc.appr+1; i++ {
				chans = append(chans, f.callAsync(ctx, "run", "approve", "abcdefgh"))
			}
			for i := 0; i < tc.refs+1; i++ {
				ch := make(chan error, 1)
				chans = append(chans, ch)
				go func() {
					ch <- f.link.CodeRequest(ctx, remoteproto.MethodLSPReferences, remoteproto.DocPos{Folder: "/srv/a", Path: "a.go"}, &remoteproto.LocationsResult{})
				}()
			}
			time.Sleep(200 * time.Millisecond)
			if n := len(f.link.long); n != remoteproto.MaxInFlight-2 {
				t.Errorf("long places taken = %d, want %d", n, remoteproto.MaxInFlight-2)
			}
			rctx, rcancel := context.WithTimeout(ctx, 3*time.Second)
			defer rcancel()
			var list remoteproto.ListResult
			if err := f.link.Request(rctx, remoteproto.MethodList, remoteproto.Target{Folder: "/srv/a"}, &list); err != nil {
				t.Errorf("fs.list with both long places taken = %v", err)
			}
			var ver remoteproto.Version
			if err := f.link.Request(rctx, remoteproto.MethodWrite, remoteproto.WriteParams{Folder: "/srv/a", Path: "x", Expect: "sha256:" + strings.Repeat("0", 64)}, &ver); err != nil {
				t.Errorf("fs.write with both long places taken = %v", err)
			}
			close(block)
			f.release()
			for i, ch := range chans {
				if err := <-ch; err != nil {
					t.Errorf("call %d = %v", i, err)
				}
			}
		})
	}
}
