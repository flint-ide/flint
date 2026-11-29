//go:build unix

package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/remoteproto"
)

type linkFixture struct {
	*env
	link    *DaemonLink
	clock   *fakeClock
	mu      sync.Mutex
	states  []DaemonStatus
	changed []remoteproto.Changed
	asked   []remoteproto.ConfirmParams
	answer  bool
}

func newLinkFixture(t *testing.T) *linkFixture {
	t.Helper()
	f := &linkFixture{env: newDaemonEnv(t), clock: newFakeClock(), answer: true}
	l, err := NewDaemonLink(DaemonConfig{
		Machine: testMachine(), Version: "test", Clock: f.clock, Jitter: func() float64 { return 0.5 },
		OnStatus: func(s DaemonStatus) { f.mu.Lock(); f.states = append(f.states, s); f.mu.Unlock() },
		OnChanged: func(c remoteproto.Changed) {
			f.mu.Lock()
			f.changed = append(f.changed, c)
			f.mu.Unlock()
		},
		Confirm: func(_ context.Context, q remoteproto.ConfirmParams) bool {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.asked = append(f.asked, q)
			return f.answer
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	f.link = l
	t.Cleanup(func() { _ = l.Close() })
	return f
}

func (f *linkFixture) call(args ...string) (remoteproto.CLIResult, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return f.link.Call(ctx, "/srv/a", args, map[string]string{"task": "fix it"})
}

func (f *linkFixture) waitState(want State) {
	f.t.Helper()
	eventually(f.t, "state "+string(want), func() bool { return f.link.Status().State == want })
}

func TestDaemonLinkConnectsAndCalls(t *testing.T) {
	f := newLinkFixture(t)
	if f.link.Status().State != StateIdle || len(f.pids()) != 0 {
		t.Fatal("a new link must not connect by itself")
	}
	if _, err := f.call("run", "list"); !errors.Is(err, ErrNotConnected) {
		t.Fatalf("a call before Connect = %v", err)
	}
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	st := f.link.Status()
	if st.State != StateConnected || st.Version != "remote-9" {
		t.Errorf("status = %+v", st)
	}
	want, _ := DaemonArgv(testMachine())
	pids := f.pids()
	if len(pids) != 1 || !slices.Equal(f.argv(pids[0]), want[1:]) {
		t.Fatalf("ssh ran as %v with %v, want %v", pids, f.argv(pids[0]), want[1:])
	}
	if h, ok := f.link.Hello(); !ok || len(h.Folders) != 2 || h.Folders[0].Path != "/srv/a" {
		t.Errorf("hello = %+v, %v", h, ok)
	}
	res, err := f.call("workflow", "run", "gate")
	if err != nil || res.Stdout != "started with fix it in /srv/a\n" {
		t.Errorf("call = %+v, %v", res, err)
	}
	if err := f.link.Connect(); err != nil {
		t.Errorf("Connect when connected = %v", err)
	}
	if len(f.pids()) != 1 {
		t.Error("Connect when connected ran ssh again")
	}
	_ = f.link.Close()
	f.noSSHLeft()
	if _, err := f.call("run", "list"); !errors.Is(err, ErrClosed) {
		t.Errorf("a call after Close = %v", err)
	}
}

func TestDaemonLinkExplainsEveryFailure(t *testing.T) {
	for _, tc := range []struct {
		mode     string
		proto    string
		kind     string
		contains []string
		not      []string
	}{
		{mode: "deny", kind: KindSSH, contains: []string{"ssh could not connect", "Permission denied (publickey)."}},
		{mode: "secret", kind: KindSSH, contains: []string{"Permission denied"}, not: []string{"ghp_0123456789", "AKIAABCDEFGHIJKLMNOP"}},
		{mode: "nodaemon", kind: KindNoDaemon, contains: []string{"no daemon runs", "flint daemon --allow-desktop --trust"}},
		{mode: "old", kind: KindTooOld, contains: []string{"too old", "host-only build", "headless build", "Settings ▸ Machines"}},
		{mode: "missing", kind: KindTooOld, contains: []string{"missing, too old"}},
		{mode: "refused", kind: KindRefused, contains: []string{"refused this window", "--allow-desktop", "Start it with"}},
		{proto: "2", kind: KindProtocol, contains: []string{"remote protocol 1", "speaks 2", "update this Flint"}, not: []string{"Update Flint on the machine"}},
		{proto: "0", kind: KindProtocol, contains: []string{"remote protocol 1", "speaks 0", "update Flint on the machine", "Update Flint on the machine"}},
	} {
		t.Run(tc.mode+tc.proto, func(t *testing.T) {
			f := newLinkFixture(t)
			if tc.mode != "" {
				f.setMode(tc.mode)
			}
			if tc.proto != "" {
				t.Setenv("FAKE_DAEMON_PROTOCOL", tc.proto)
			}
			err := f.link.Connect()
			var de *DaemonError
			if !errors.As(err, &de) || de.Kind != tc.kind {
				t.Fatalf("Connect = %v, want kind %s", err, tc.kind)
			}
			for _, want := range tc.contains {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q lacks %q", err, want)
				}
			}
			for _, bad := range tc.not {
				if strings.Contains(err.Error(), bad) || strings.Contains(f.link.Status().Stderr, bad) || strings.Contains(f.link.Status().Err, bad) {
					t.Errorf("%q reached the user", bad)
				}
			}
			if st := f.link.Status(); st.State != StateFailed || st.Kind != tc.kind || st.Err == "" {
				t.Errorf("status = %+v", st)
			}
			// A failed first attempt does not retry by itself: Retry is the user's.
			f.clock.noneAsked(t)
			f.noSSHLeft()
		})
	}
}

func TestDaemonLinkReconnects(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	f.killSSH()
	f.waitState(StateReconnecting)
	if d := f.clock.nextAsked(t); d != time.Second {
		t.Fatalf("first retry in %v, want 1s", d)
	}
	st := f.link.Status()
	if !strings.Contains(st.Err, "connection lost") || st.RetryIn != time.Second {
		t.Errorf("status while down = %+v", st)
	}
	// Nothing is queued: a call while down fails.
	if _, err := f.call("run", "list"); !errors.Is(err, ErrNotConnected) {
		t.Errorf("a call while down = %v", err)
	}
	// The next attempt fails like ssh does: the backoff doubles.
	f.setMode("deny")
	f.clock.fire()
	eventually(t, "a failed attempt", func() bool { return f.link.Status().Attempt == 1 })
	// Still supervised: the banner says reconnecting (with why), not failed.
	if st := f.link.Status(); st.State == StateFailed || st.Kind != KindSSH || st.Err == "" {
		t.Errorf("after a failed retry: %+v", st)
	}
	if d := f.clock.nextAsked(t); d != 2*time.Second {
		t.Fatalf("second retry in %v, want 2s", d)
	}
	f.setMode("")
	f.clock.fire()
	f.waitState(StateConnected)
	if res, err := f.call("run", "list"); err != nil || !strings.HasPrefix(res.Stdout, "ran run list") {
		t.Errorf("after reconnecting: %+v, %v", res, err)
	}
	if len(f.pids()) != 3 {
		t.Errorf("ssh ran %d times, want 3", len(f.pids()))
	}
	seen := map[State]bool{}
	f.mu.Lock()
	for _, s := range f.states {
		seen[s.State] = true
	}
	f.mu.Unlock()
	for _, s := range []State{StateConnecting, StateConnected, StateReconnecting} {
		if !seen[s] {
			t.Errorf("state %s was never shown", s)
		}
	}
	_ = f.link.Close()
	f.noSSHLeft()
	f.clock.noneAsked(t)
}

func TestDaemonLinkConfirmOnlyForACallInFlight(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	// A question inside a call goes to the native dialog, cleaned.
	res, err := f.call("run", "approve", "r1")
	if err != nil || res.Stdout != "approved r1\n" {
		t.Fatalf("approve = %+v, %v", res, err)
	}
	f.mu.Lock()
	if len(f.asked) != 1 || f.asked[0].Title != "Approve this step?[31m" || strings.ContainsAny(f.asked[0].Message, "‮") || f.asked[0].OK != "Approve" {
		t.Errorf("asked = %+v", f.asked)
	}
	f.answer = false
	f.asked = nil
	f.mu.Unlock()
	res, err = f.call("run", "approve", "r1")
	if err != nil || res.Exit != 1 || !strings.Contains(res.Stderr, "not approved in Flint") {
		t.Errorf("declined = %+v, %v", res, err)
	}
	// A question the remote asks with nothing in flight is answered no
	// without asking anyone.
	f.mu.Lock()
	f.answer, f.asked = true, nil
	f.mu.Unlock()
	if _, err := f.call("chat", "stop", "abcdefgh"); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(f.fake, "stray.answer")
	eventually(t, "the stray question's answer", func() bool { _, err := os.Stat(path); return err == nil })
	data, _ := os.ReadFile(path)
	if string(data) != "false" {
		t.Errorf("the stray question was answered %q", data)
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.asked) != 0 {
		t.Errorf("a stray question reached the dialog: %+v", f.asked)
	}
}

func TestDaemonLinkDeliversCheckedChanges(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	if _, err := f.call("chat", "list"); err != nil {
		t.Fatal(err)
	}
	eventually(t, "a change", func() bool { f.mu.Lock(); defer f.mu.Unlock(); return len(f.changed) > 0 })
	f.mu.Lock()
	defer f.mu.Unlock()
	c := f.changed[0]
	// The chat id that is not an id was dropped, and the desktop reads the list instead.
	if !c.Runs || c.ChatSeqs["abcdefgh"] != 3 || len(c.ChatSeqs) != 1 || !c.Chats {
		t.Errorf("changed = %+v", c)
	}
}

func TestDaemonLinkRefusesAMachineThatFailsTheChecks(t *testing.T) {
	if _, err := NewDaemonLink(DaemonConfig{Machine: testMachineWith("-oProxyCommand=x")}); err == nil {
		t.Fatal("a target that looks like an option was accepted")
	}
}

// Retry while reconnecting cuts the backoff short instead of failing.
func TestDaemonLinkRetryCutsBackoffShort(t *testing.T) {
	f := newLinkFixture(t)
	if err := f.link.Connect(); err != nil {
		t.Fatal(err)
	}
	f.killSSH()
	f.waitState(StateReconnecting)
	f.clock.nextAsked(t)
	_ = f.link.Connect() // the Retry button: the clock never fires
	f.waitState(StateConnected)
	if len(f.pids()) != 2 {
		t.Errorf("ssh ran %d times, want 2", len(f.pids()))
	}
}

// A failure that retrying cannot fix ends the supervisor: failed, and Connect
// tries again by the user's hand.
func TestDaemonLinkPermanentFailureStopsRetrying(t *testing.T) {
	for _, mode := range []string{"refused", "old"} {
		t.Run(mode, func(t *testing.T) {
			f := newLinkFixture(t)
			if err := f.link.Connect(); err != nil {
				t.Fatal(err)
			}
			f.setMode(mode)
			f.killSSH()
			f.waitState(StateReconnecting)
			f.clock.nextAsked(t)
			f.clock.fire()
			want := map[string]string{"refused": KindRefused, "old": KindTooOld}[mode]
			eventually(t, "a permanent failure", func() bool { return f.link.Status().State == StateFailed && f.link.Status().Kind == want })
			f.clock.noneAsked(t)
			f.setMode("")
			if err := f.link.Connect(); err != nil {
				t.Fatalf("Retry after a permanent failure = %v", err)
			}
			f.waitState(StateConnected)
		})
	}
}
