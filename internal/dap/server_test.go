package dap

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeServer is the test binary as a fake js-debug DAP server (see TestMain):
// it prints where it listens, takes the first connection as the root and
// asks it for child sessions after configurationDone (one, or 17 in mode
// "many"). What happens is written to stderr, which the session keeps.
func fakeServer(mode string) {
	switch mode {
	case "remote":
		fmt.Println("Debug server listening at 10.1.2.3:4711")
		time.Sleep(time.Minute)
		return
	case "silent":
		fmt.Fprintln(os.Stderr, "Cannot find module 'dapDebugServer.js'")
		time.Sleep(time.Minute)
		return
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		os.Exit(1)
	}
	fmt.Println("Starting the server")
	fmt.Printf("Debug server listening at %s\n", ln.Addr())
	for n := 1; ; n++ {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		go fakeServerConn(c, n == 1, mode)
	}
}

func fakeServerConn(c net.Conn, root bool, mode string) {
	role := "child"
	if root {
		role = "root"
	}
	logf := func(format string, args ...any) { fmt.Fprintf(os.Stderr, format+"\n", args...) }
	var writeMu sync.Mutex
	seq := 0
	send := func(m message) int {
		writeMu.Lock()
		defer writeMu.Unlock()
		seq++
		m.Seq = seq
		b, _ := json.Marshal(m)
		fmt.Fprintf(c, "Content-Length: %d\r\n\r\n%s", len(b), b)
		return m.Seq
	}
	ok := true
	reply := func(req message, body any) {
		send(message{Type: "response", RequestSeq: req.Seq, Command: req.Command, Success: &ok, Body: mustJSON(body)})
	}
	var respMu sync.Mutex
	waiting := map[int]chan bool{}
	launched := false // js-debug sends initialized at once: launch must still come first
	r := bufio.NewReader(c)
	for {
		body, err := readMessage(r)
		if err != nil {
			return
		}
		var m message
		_ = json.Unmarshal(body, &m)
		if m.Type == "response" {
			respMu.Lock()
			ch := waiting[m.RequestSeq]
			respMu.Unlock()
			if ch != nil {
				ch <- m.Success != nil && *m.Success
			}
			continue
		}
		switch m.Command {
		case "launch":
			launched = true
		case "setBreakpoints", "setExceptionBreakpoints", "configurationDone":
			if !launched {
				logf("%s before launch on %s", m.Command, role)
			}
		}
		switch m.Command {
		case "initialize":
			var a map[string]any
			_ = json.Unmarshal(m.Arguments, &a)
			if mode == "ok" {
				logf("initialize %s startDebugging=%v", role, a["supportsStartDebuggingRequest"])
			}
			reply(m, map[string]any{"supportsConfigurationDoneRequest": true})
			send(message{Type: "event", Event: "initialized"})
		case "launch":
			if !root && mode == "ok" {
				logf("child launch %s", m.Arguments)
			}
			reply(m, nil)
		case "setBreakpoints":
			var a struct {
				Source      Source             `json:"source"`
				Breakpoints []SourceBreakpoint `json:"breakpoints"`
			}
			_ = json.Unmarshal(m.Arguments, &a)
			if mode == "ok" {
				logf("setBreakpoints %s %s", role, a.Source.Path)
			}
			out := []Breakpoint{}
			for _, b := range a.Breakpoints {
				out = append(out, Breakpoint{Verified: !root, Line: b.Line})
			}
			reply(m, map[string]any{"breakpoints": out})
		case "setExceptionBreakpoints":
			if mode == "ok" {
				logf("setExceptionBreakpoints %s %s", role, m.Arguments)
			}
			reply(m, nil)
		case "configurationDone":
			reply(m, nil)
			if root {
				n := 1
				if mode == "many" {
					n = maxChildren + 1
				}
				go func() {
					for i := 1; i <= n; i++ {
						ch := make(chan bool, 1)
						respMu.Lock()
						id := send(message{Type: "request", Command: "startDebugging", Arguments: mustJSON(map[string]any{
							"request": "launch", "configuration": map[string]any{"__pendingTargetId": fmt.Sprintf("t%d", i)},
						})})
						waiting[id] = ch
						respMu.Unlock()
						if <-ch {
							logf("startDebugging t%d ok", i)
						} else {
							logf("startDebugging t%d failed", i)
						}
					}
				}()
			} else if mode == "ok" {
				send(message{Type: "event", Event: "stopped", Body: mustJSON(StoppedEvent{Reason: "breakpoint", ThreadID: 1})})
			}
		case "stackTrace":
			reply(m, map[string]any{"stackFrames": []StackFrame{{ID: 1, Name: role, Line: 3, Source: &Source{Path: "/p/a.js"}}}})
		case "evaluate":
			reply(m, EvaluateResult{Result: role})
		case "continue":
			reply(m, nil)
			if !root {
				send(message{Type: "event", Event: "terminated"})
			}
		case "disconnect":
			logf("disconnect %s", role)
			reply(m, nil)
			if root {
				os.Exit(0)
			}
		default:
			f := false
			send(message{Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &f, Message: "unsupported"})
		}
	}
}

func fakeServerSpec(t *testing.T, mode string) Adapter {
	t.Helper()
	exe, err := os.Executable()
	must(t, err)
	return Adapter{
		Argv: []string{exe}, Env: append(os.Environ(), "FLINT_FAKE_DAP_SERVER="+mode), Dir: t.TempDir(), ID: "pwa-node",
		ExceptionFilters: []string{"uncaught"}, Files: JSFiles,
	}
}

func TestStartServerHandsTheProgramToAChildSession(t *testing.T) {
	events := make(chan Event, 64)
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	bps := map[string][]SourceBreakpoint{"/p/a.js": {{Line: 3}}, "/p/main.go": {{Line: 1}}}
	s, err := StartServer(ctx, fakeServerSpec(t, "ok"), nil, bps, func(e Event) { events <- e })
	must(t, err)
	defer s.Stop()

	// The child's stop reaches the UI; requests go to the child.
	stop := waitEvent[StoppedEvent](t, events, "stopped")
	frames, err := s.StackTrace(ctx, stop.ThreadID, 20)
	must(t, err)
	if len(frames) != 1 || frames[0].Name != "child" {
		t.Fatalf("frames = %+v, want the child's", frames)
	}
	res, err := s.Evaluate(ctx, "x", 1)
	must(t, err)
	if res.Result != "child" {
		t.Errorf("evaluate went to %q", res.Result)
	}
	got, err := s.SetBreakpoints(ctx, "/p/a.js", []SourceBreakpoint{{Line: 4}})
	must(t, err)
	if len(got) != 1 || !got[0].Verified {
		t.Errorf("SetBreakpoints answered %+v, want the child's answer", got)
	}
	if got, err := s.SetBreakpoints(ctx, "/p/main.go", []SourceBreakpoint{{Line: 2}}); err != nil || len(got) != 0 {
		t.Errorf("a Go file's breakpoints reached js-debug: %+v, %v", got, err)
	}

	// The child ends; the session doesn't, and requests go to the root again.
	must(t, s.Continue(ctx, stop.ThreadID))
	deadline := time.Now().Add(10 * time.Second)
	for {
		frames, err = s.StackTrace(ctx, 1, 20)
		if err == nil && len(frames) == 1 && frames[0].Name == "root" {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("requests still go to the ended child: %+v, %v", frames, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case <-s.Done():
		t.Fatal("the child's end ended the session")
	default:
	}
	// The root logs startDebugging's answer on its own goroutine; let it
	// before disconnect makes it exit.
	for !strings.Contains(s.stderrTail(), "startDebugging t1 ") {
		if time.Now().After(deadline) {
			t.Fatalf("startDebugging was not answered:\n%s", s.stderrTail())
		}
		time.Sleep(5 * time.Millisecond)
	}

	s.Stop()
	<-s.Done()
	log := s.stderrTail()
	for _, want := range []string{
		"initialize root startDebugging=true",
		"initialize child startDebugging=<nil>",
		`child launch {"__pendingTargetId":"t1"}`,
		"setBreakpoints child /p/a.js",
		`setExceptionBreakpoints child {"filters":["uncaught"]}`,
		"setBreakpoints root /p/a.js",
		"startDebugging t1 ok",
		"disconnect root",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("server log lacks %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "main.go") {
		t.Errorf("a Go file's breakpoints reached js-debug:\n%s", log)
	}
	if strings.Contains(log, "before launch") {
		t.Errorf("configuration was sent before launch:\n%s", log)
	}
}

func TestStartServerBoundsChildrenAndStopsThemFirst(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	events := make(chan Event, 256)
	s, err := StartServer(ctx, fakeServerSpec(t, "many"), nil, nil, func(e Event) {
		select {
		case events <- e:
		default:
		}
	})
	must(t, err)
	deadline := time.Now().Add(20 * time.Second)
	for strings.Count(s.stderrTail(), "startDebugging t") < maxChildren+1 {
		if time.Now().After(deadline) {
			t.Fatalf("not every child was asked for:\n%s", s.stderrTail())
		}
		time.Sleep(20 * time.Millisecond)
	}
	s.Stop()
	<-s.Done()
	log := s.stderrTail()
	if n := strings.Count(log, "ok\n"); n != maxChildren {
		t.Errorf("%d children started, want %d:\n%s", n, maxChildren, log)
	}
	if strings.Contains(log, "before launch") {
		t.Errorf("configuration was sent before launch:\n%s", log)
	}
	if !strings.Contains(log, fmt.Sprintf("startDebugging t%d failed", maxChildren+1)) {
		t.Errorf("the child over the bound was not refused:\n%s", log)
	}
	lastChild, root := strings.LastIndex(log, "disconnect child"), strings.Index(log, "disconnect root")
	if lastChild < 0 || root < 0 || lastChild > root {
		t.Errorf("children must be disconnected before the root:\n%s", log)
	}
}

func TestStartServerRefusesARemoteAddressAndTimesOut(t *testing.T) {
	for _, tc := range []struct {
		mode, want string
	}{
		{"remote", "loopback"},
		{"silent", "Cannot find module"},
	} {
		t.Run(tc.mode, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), time.Second)
			defer cancel()
			_, err := StartServer(ctx, fakeServerSpec(t, tc.mode), nil, nil, func(Event) {})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestLoopbackAddress(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"127.0.0.1:4711", "127.0.0.1:4711", true},
		{"[::1]:4711", "[::1]:4711", true},
		{"::1:4711", "[::1]:4711", true},
		{"localhost:9229", "localhost:9229", true},
		{"0.0.0.0:4711", "", false},
		{"10.1.2.3:4711", "", false},
		{"127.0.0.1", "", false},
		{"127.0.0.1:0", "", false},
		{"127.0.0.1:x", "", false},
	} {
		got, err := loopbackAddress(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("loopbackAddress(%q) = %q, %v", tc.in, got, err)
		}
	}
}

// The bound is on live children: one that ended frees its slot, so test
// runners starting a worker per file keep the debugger.
func TestStartDebuggingBoundsLiveChildren(t *testing.T) {
	s := newSession()
	var mu sync.Mutex
	var adapters []net.Conn
	s.dial = func() (net.Conn, error) {
		client, server := net.Pipe()
		mu.Lock()
		adapters = append(adapters, server)
		mu.Unlock()
		go fakeServerConn(server, false, "quiet")
		return client, nil
	}
	req := json.RawMessage(`{"request":"launch","configuration":{}}`)
	for i := 0; i < maxChildren; i++ {
		if err := s.startDebugging("startDebugging", req); err != nil {
			t.Fatalf("child %d: %v", i+1, err)
		}
	}
	if err := s.startDebugging("startDebugging", req); err == nil {
		t.Fatal("a child over the bound was started")
	}
	mu.Lock()
	_ = adapters[0].Close() // the first worker ends
	mu.Unlock()
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.childMu.Lock()
		n, live := len(s.children), s.live
		s.childMu.Unlock()
		if n == maxChildren-1 && live == maxChildren-1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("children = %d, live = %d after one ended", n, live)
		}
		time.Sleep(5 * time.Millisecond)
	}
	if err := s.startDebugging("startDebugging", req); err != nil {
		t.Fatalf("a new child after one ended: %v", err)
	}
	s.childMu.Lock()
	live := s.live
	children := slices.Clone(s.children)
	s.dial = nil
	s.childMu.Unlock()
	if live != maxChildren {
		t.Errorf("live = %d, want %d", live, maxChildren)
	}
	for _, ch := range children {
		_ = ch.nc.Close()
	}
}
