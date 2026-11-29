package dap

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeAdapter answers requests on the other end of a pipe with handle's result.
func fakeAdapter(t *testing.T, handle func(m message) (body any, err string)) (*conn, chan string) {
	t.Helper()
	client, server := net.Pipe()
	events := make(chan string, 8)
	c := newConn(client, client, func(name string, _ json.RawMessage) { events <- name }, nil)
	t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
	go func() {
		r := bufio.NewReader(server)
		seq := 100
		for {
			body, err := readMessage(r)
			if err != nil {
				return
			}
			var m message
			_ = json.Unmarshal(body, &m)
			if m.Type != "request" {
				continue
			}
			res, msg := handle(m)
			ok := msg == ""
			seq++
			_ = write(server, message{Seq: seq, Type: "event", Event: "before-" + m.Command})
			seq++
			_ = write(server, message{Seq: seq, Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &ok, Message: msg, Body: mustJSON(res)})
		}
	}()
	return c, events
}

func write(c net.Conn, m message) error {
	b, _ := json.Marshal(m)
	_, err := c.Write(append([]byte("Content-Length: "+strconv.Itoa(len(b))+"\r\n\r\n"), b...))
	return err
}

func TestRequestDecodesBodyAndDeliversEventsInOrder(t *testing.T) {
	c, events := fakeAdapter(t, func(m message) (any, string) {
		return map[string]any{"threads": []Thread{{ID: 1, Name: "main"}}}, ""
	})
	var out struct {
		Threads []Thread `json:"threads"`
	}
	if err := c.Request(context.Background(), "threads", nil, &out); err != nil {
		t.Fatal(err)
	}
	if len(out.Threads) != 1 || out.Threads[0].Name != "main" {
		t.Fatalf("threads = %+v", out.Threads)
	}
	if got := <-events; got != "before-threads" {
		t.Fatalf("event = %q", got)
	}
}

func TestFailedResponseIsAnError(t *testing.T) {
	c, _ := fakeAdapter(t, func(m message) (any, string) {
		return map[string]any{"error": map[string]any{"format": "could not find breakpoint"}}, "failed"
	})
	err := c.Request(context.Background(), "setBreakpoints", nil, nil)
	var de *Error
	if !errors.As(err, &de) || de.Message != "could not find breakpoint" {
		t.Fatalf("err = %v", err)
	}
}

func TestRequestFailsWhenAdapterGoesAway(t *testing.T) {
	client, server := net.Pipe()
	c := newConn(client, client, func(string, json.RawMessage) {}, nil)
	go func() {
		_, _ = readMessage(bufio.NewReader(server))
		_ = server.Close()
	}()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := c.Request(ctx, "threads", nil, nil); !errors.Is(err, ErrClosed) {
		t.Fatalf("err = %v, want ErrClosed", err)
	}
}

func TestExceptionInfo(t *testing.T) {
	for _, tc := range []struct {
		name    string
		body    any
		errMsg  string
		want    ExceptionInfo
		wantErr bool
	}{
		{
			name: "panic",
			body: map[string]any{"exceptionId": "panic", "description": "runtime error: index out of range [3] with length 2", "breakMode": "unhandled"},
			want: ExceptionInfo{ExceptionID: "panic", Description: "runtime error: index out of range [3] with length 2", BreakMode: "unhandled"},
		},
		{
			name:    "not supported",
			body:    map[string]any{"error": map[string]any{"format": "unsupported command"}},
			errMsg:  "failed",
			wantErr: true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var gotThread float64
			c, _ := fakeAdapter(t, func(m message) (any, string) {
				var args map[string]any
				_ = json.Unmarshal(m.Arguments, &args)
				gotThread, _ = args["threadId"].(float64)
				return tc.body, tc.errMsg
			})
			s := newSession()
			s.conn = c
			got, err := s.ExceptionInfo(context.Background(), 7)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err = %v, wantErr %v", err, tc.wantErr)
			}
			if !tc.wantErr && got != tc.want {
				t.Errorf("ExceptionInfo = %+v, want %+v", got, tc.want)
			}
			if gotThread != 7 {
				t.Errorf("threadId = %v, want 7", gotThread)
			}
		})
	}
}

func TestReverseRequests(t *testing.T) {
	for _, tc := range []struct {
		name      string
		command   string
		handler   func(string, json.RawMessage) error
		wantOK    bool
		wantError string
	}{
		{"no handler: refused", "startDebugging", nil, false, "not supported"},
		{"handled", "startDebugging", func(cmd string, args json.RawMessage) error {
			if cmd != "startDebugging" || string(args) != `{"request":"launch"}` {
				return errors.New("wrong request")
			}
			return nil
		}, true, ""},
		{"handler fails", "startDebugging", func(string, json.RawMessage) error { return errors.New("too many") }, false, "too many"},
		{"runInTerminal always refused", "runInTerminal", func(string, json.RawMessage) error { return nil }, false, "not supported"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client, server := net.Pipe()
			t.Cleanup(func() { _ = client.Close(); _ = server.Close() })
			_ = newConn(client, client, func(string, json.RawMessage) {}, tc.handler)
			go func() {
				_ = write(server, message{Seq: 1, Type: "request", Command: tc.command, Arguments: json.RawMessage(`{"request":"launch"}`)})
			}()
			body, err := readMessage(bufio.NewReader(server))
			if err != nil {
				t.Fatal(err)
			}
			var m message
			_ = json.Unmarshal(body, &m)
			if m.Type != "response" || m.RequestSeq != 1 || m.Command != tc.command {
				t.Fatalf("response = %+v", m)
			}
			if ok := m.Success != nil && *m.Success; ok != tc.wantOK || m.Message != tc.wantError {
				t.Errorf("success = %v, message = %q; want %v, %q", ok, m.Message, tc.wantOK, tc.wantError)
			}
		})
	}
}

func TestEvaluateFrameZeroIsAFrame(t *testing.T) {
	for _, tc := range []struct {
		frameID int
		want    string
	}{
		{0, `{"context":"repl","expression":"x","frameId":0}`}, // js-debug's top frame
		{1000, `{"context":"repl","expression":"x","frameId":1000}`},
		{-1, `{"context":"repl","expression":"x"}`},
	} {
		var got string
		c, _ := fakeAdapter(t, func(m message) (any, string) {
			got = string(m.Arguments)
			return EvaluateResult{Result: "1"}, ""
		})
		s := newSession()
		s.conn = c
		if _, err := s.Evaluate(context.Background(), "x", tc.frameID); err != nil {
			t.Fatal(err)
		}
		if got != tc.want {
			t.Errorf("frame %d: arguments = %s, want %s", tc.frameID, got, tc.want)
		}
	}
}

// lockedBuffer is a writer whose content can be read while the conn writes.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// start has written the request when it returns (so a request started first
// is on the wire first, Session.launch); wait gives up with its context and
// forgets the request.
func TestStartWritesAndWaitForgets(t *testing.T) {
	r, w := io.Pipe() // the adapter never answers
	t.Cleanup(func() { _ = w.Close() })
	out := &lockedBuffer{}
	c := newConn(r, out, func(string, json.RawMessage) {}, nil)

	cl, err := c.start("launch", map[string]any{"program": "/p/app"})
	if err != nil {
		t.Fatal(err)
	}
	if got := out.String(); !strings.Contains(got, `"command":"launch"`) || !strings.Contains(got, `"program":"/p/app"`) {
		t.Fatalf("start returned before writing; on the wire: %q", got)
	}
	if _, err := c.start("configurationDone", nil); err != nil {
		t.Fatal(err)
	}
	if got := out.String(); strings.Index(got, `"launch"`) > strings.Index(got, `"configurationDone"`) {
		t.Fatalf("written out of order: %q", got)
	}

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if err := cl.wait(ctx, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("wait = %v, want context.Canceled", err)
	}
	c.mu.Lock()
	_, pending := c.pending[cl.seq]
	c.mu.Unlock()
	if pending {
		t.Error("wait left the request pending")
	}
}

// A response read just before the adapter hung up is the answer, not
// ErrClosed (a child answering continue and ending at once).
func TestResponseBeforeCloseWins(t *testing.T) {
	for i := 0; i < 50; i++ {
		client, server := net.Pipe()
		c := newConn(client, client, func(string, json.RawMessage) {}, nil)
		go func() {
			r := bufio.NewReader(server)
			body, err := readMessage(r)
			if err != nil {
				return
			}
			var m message
			_ = json.Unmarshal(body, &m)
			ok := true
			_ = write(server, message{Seq: 1, Type: "response", RequestSeq: m.Seq, Command: m.Command, Success: &ok})
			_ = server.Close()
		}()
		if err := c.Request(context.Background(), "continue", nil, nil); err != nil {
			t.Fatalf("run %d: %v", i, err)
		}
		<-c.Done()
		_ = client.Close()
	}
}
