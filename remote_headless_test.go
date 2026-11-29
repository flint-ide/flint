//go:build headless

package main

import (
	"context"
	"encoding/json"
	"flint/internal/jsonrpc"
	"io"
	"strings"
	"testing"
	"time"

	as "flint/internal/agentsession"
	"flint/internal/cli"
	"flint/internal/cli/clisock"
	"flint/internal/orchestrate"
	"flint/internal/remoteproto"
	"flint/internal/remotesession"
)

func shortenDesktopTimings(t *testing.T) {
	t.Helper()
	g, p := desktopGrace, desktopPoll
	desktopGrace, desktopPoll = 120*time.Millisecond, 10*time.Millisecond
	t.Cleanup(func() { desktopGrace, desktopPoll = g, p })
}

// With no console, an open question stays open while a desktop session is
// attached, survives a short absence (a reconnect) and is refused after
// desktopGrace; with no session at all it is refused at once (as before).
func TestHeadlessQuestionWithoutConsoleWaitsForTheDesktop(t *testing.T) {
	shortenDesktopTimings(t)
	req := permission(allowOnce, rejectOnce)
	for _, tc := range []struct {
		name       string
		sessions   int
		reconnect  bool // a session is back before the grace ends
		wantRefuse bool
	}{
		{"no session", 0, false, true},
		{"a session stays", 1, false, false},
		{"the session leaves for good", 1, false, true},
		{"the session reconnects in time", 1, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			withHeadless(t, nil, false)
			agents := &permAgents{}
			a := &App{agents: agents, orch: orchestrate.New()}
			feed := remotesession.NewFeed(nil)
			a.remoteFeed.Store(feed)
			var sessions []*remotesession.Session
			attach := func() {
				s := remotesession.New(remotesession.Config{
					RPC: nopRPC(), Feed: feed, Hello: func() remoteproto.HelloResult { return remoteproto.HelloResult{} },
				})
				// A session counts as a desktop once it has said hello.
				hello, _ := json.Marshal(remoteproto.HelloParams{Protocol: remoteproto.Protocol, Version: "test"})
				if _, err := s.Request(context.Background(), remoteproto.MethodHello, hello); err != nil {
					t.Fatal(err)
				}
				sessions = append(sessions, s)
			}
			for i := 0; i < tc.sessions; i++ {
				attach()
			}
			a.headlessEvent(as.Event{SessionID: "s1", Kind: as.KindPermission, Permission: req})
			time.Sleep(60 * time.Millisecond)
			switch r, _ := agents.answers(); {
			case tc.sessions == 0 && len(r) != 1:
				t.Fatalf("no session: responded %v", r)
			case tc.sessions > 0 && len(r) != 0:
				t.Fatalf("answered while a desktop was attached: %v", r)
			}
			if tc.sessions == 0 {
				return
			}
			if tc.name != "a session stays" {
				for _, s := range sessions {
					s.Close()
				}
			}
			if tc.reconnect {
				time.Sleep(40 * time.Millisecond)
				attach()
			}
			time.Sleep(300 * time.Millisecond)
			r, _ := agents.answers()
			if got := len(r) == 1; got != tc.wantRefuse {
				t.Errorf("refused = %v, want %v (responded %v)", got, tc.wantRefuse, r)
			}
			for _, s := range sessions {
				s.Close()
			}
		})
	}
}

func TestRemoteOptionsOnlyWithTheFlag(t *testing.T) {
	withHeadless(t, nil, false)
	var o clisock.Options
	(&App{}).remoteOptions(nil, &o)
	if o.Remote != nil || o.RemoteOff != clisock.RefusedNoFlag {
		t.Errorf("without the flag: %+v", o)
	}
	if !strings.Contains(o.RemoteOff, "--allow-desktop") {
		t.Error("the refusal does not say how to start the daemon")
	}
	headless.allowDesktop = true
	o = clisock.Options{}
	a := &App{}
	reg, _ := cli.NewRegistry(nil)
	a.remoteOptions(reg, &o)
	if o.Remote == nil || o.RemoteWho == nil || a.remoteFeed.Load() == nil || a.transcript.Load() == nil {
		t.Errorf("with the flag: %+v", o)
	}
}

func TestRemoteHelloNamesFoldersAndTrust(t *testing.T) {
	withHeadless(t, nil, false)
	a := &App{roots: []string{"/srv/a", "/srv/b"}}
	h := a.remoteHello()
	if len(h.Folders) != 2 || h.Folders[0].Path != "/srv/a" || h.Folders[0].Trusted || h.Console || h.Version == "" {
		t.Errorf("hello = %+v", h)
	}
}

// nopRPC is a connection nobody reads: enough for a session that only
// counts as open.
func nopRPC() *jsonrpc.Conn { return jsonrpc.New(io.Discard, jsonrpc.Options{}) }
