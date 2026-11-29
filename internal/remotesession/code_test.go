package remotesession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/cli"
	"flint/internal/jsonrpc"
	"flint/internal/remoteproto"
)

// fakeCode serves the stage (c) methods it is told to.
type fakeCode struct {
	mu      sync.Mutex
	served  map[string]bool
	calls   []string
	closed  int
	notify  func(string, any)
	block   chan struct{}
	started chan struct{}
	err     error
	ask     func(ctx context.Context) bool
}

func serving(methods ...[]string) map[string]bool {
	m := map[string]bool{}
	for _, list := range methods {
		for _, x := range list {
			m[x] = true
		}
	}
	return m
}

func (f *fakeCode) Serves(method string) bool { return f.served[method] }

func (f *fakeCode) Call(ctx context.Context, method string, params json.RawMessage, inFolder func(string) bool) (any, error) {
	f.mu.Lock()
	f.calls = append(f.calls, method)
	f.mu.Unlock()
	var p struct {
		Folder string `json:"folder"`
	}
	_ = json.Unmarshal(params, &p)
	if !inFolder(p.Folder) {
		return nil, jsonrpc.Errorf(jsonrpc.CodeInvalidParams, "not a folder of this daemon")
	}
	if f.block != nil {
		if f.started != nil {
			f.started <- struct{}{}
		}
		select {
		case <-f.block:
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	if f.ask != nil && !f.ask(ctx) {
		return map[string]bool{"asked": false}, nil
	}
	if method == remoteproto.MethodDapStart && f.notify != nil {
		f.notify(remoteproto.NotifyDapEvent, remoteproto.NewDebugEvent("s1", 1, "terminated", nil))
	}
	return map[string]any{"ok": true}, f.err
}

func (f *fakeCode) Close() { f.mu.Lock(); f.closed++; f.mu.Unlock() }

func (f *fakeCode) count() int { f.mu.Lock(); defer f.mu.Unlock(); return len(f.calls) }

func codeRig(t *testing.T, fc *fakeCode) *rig {
	t.Helper()
	return newRigWith(t, nil, func(notify func(string, any)) CodeService {
		fc.notify = notify
		return fc
	})
}

var codeParams = map[string]any{"folder": "/srv/a", "path": "x.go", "text": "", "line": 0, "character": 0}

func TestCodeRefusedBeforeHelloAndOutsideFolders(t *testing.T) {
	fc := &fakeCode{served: serving(remoteproto.CodeMethods)}
	r := codeRig(t, fc)
	for _, m := range remoteproto.CodeMethods {
		if err := r.call(m, codeParams, nil); err == nil || !strings.Contains(err.Error(), "hello first") {
			t.Errorf("%s before hello: %v", m, err)
		}
	}
	h := r.hello(t)
	if !h.HasLanguages() || !h.HasDebug() {
		t.Errorf("hello lists %v", h.Methods)
	}
	if fc.count() != 0 {
		t.Fatalf("%d calls before hello", fc.count())
	}
	for _, m := range remoteproto.CodeMethods {
		if err := r.call(m, map[string]any{"folder": "/etc"}, nil); err == nil {
			t.Errorf("%s accepted a folder that is not hello's", m)
		}
	}
	if err := r.call(remoteproto.MethodLSPHover, codeParams, nil); err != nil {
		t.Errorf("hover = %v", err)
	}
}

func TestWithoutCodeNoStageCMethodIsListedOrServed(t *testing.T) {
	r := newRig(t)
	h := r.hello(t)
	if h.HasLanguages() || h.HasDebug() {
		t.Errorf("hello lists %v", h.Methods)
	}
	for _, m := range remoteproto.CodeMethods {
		err := r.call(m, codeParams, nil)
		var rpc *jsonrpc.Error
		if err == nil || !strings.Contains(err.Error(), "method not found") {
			t.Errorf("%s = %v, want method not found", m, err)
		}
		_ = rpc
	}
	// A service that serves only one half lists only that half.
	fc := &fakeCode{served: serving(remoteproto.LSPMethods)}
	r2 := codeRig(t, fc)
	h2 := r2.hello(t)
	if !h2.HasLanguages() || h2.HasDebug() {
		t.Errorf("hello lists %v", h2.Methods)
	}
	if err := r2.call(remoteproto.MethodDapStart, map[string]any{"folder": "/srv/a"}, nil); err == nil || !strings.Contains(err.Error(), "method not found") {
		t.Errorf("a method the service does not serve = %v", err)
	}
}

func TestCodeCountsTowardTheFourInFlight(t *testing.T) {
	fc := &fakeCode{served: serving(remoteproto.CodeMethods), block: make(chan struct{}), started: make(chan struct{}, 10)}
	r := codeRig(t, fc)
	r.hello(t)
	var wg sync.WaitGroup
	errs := make(chan error, remoteproto.MaxInFlight+2)
	for i := 0; i < remoteproto.MaxInFlight+1; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			errs <- r.call(remoteproto.MethodLSPReferences, codeParams, nil)
		}()
		time.Sleep(20 * time.Millisecond)
	}
	select {
	case err := <-errs:
		if err == nil || !strings.Contains(err.Error(), "too many requests in flight") {
			t.Errorf("refusal = %v", err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no refusal of the fifth request")
	}
	close(fc.block)
	wg.Wait()
}

func TestCodeNeverAsksTheDesktop(t *testing.T) {
	// A stage (c) call is no command in flight: a question asked from it is answered no, without the desktop being asked.
	fc := &fakeCode{served: serving(remoteproto.CodeMethods)}
	r := codeRig(t, fc)
	r.hello(t)
	var asked bool
	fc.ask = func(ctx context.Context) bool {
		asked = r.sess.confirm(ctx, cli.Question{Title: "t", OK: "ok"})
		return asked
	}
	if err := r.call(remoteproto.MethodLSPHover, codeParams, nil); err != nil {
		t.Fatal(err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if asked || len(r.confirms) != 0 {
		t.Errorf("asked = %v, desktop saw %d questions", asked, len(r.confirms))
	}
}

func TestCodeNotificationsReachTheDesktopAndCloseCallsTheService(t *testing.T) {
	fc := &fakeCode{served: serving(remoteproto.CodeMethods)}
	r := codeRig(t, fc)
	r.hello(t)
	if err := r.call(remoteproto.MethodDapStart, map[string]any{"folder": "/srv/a"}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the event", func() bool {
		r.mu.Lock()
		defer r.mu.Unlock()
		for _, b := range r.batches {
			if strings.HasPrefix(b, "dap:") && strings.Contains(b, "terminated") {
				return true
			}
		}
		return false
	})
	r.sess.Close()
	fc.mu.Lock()
	closed := fc.closed
	fc.mu.Unlock()
	if closed != 1 {
		t.Errorf("Close was called %d times on the service", closed)
	}
	r.sess.Close() // twice is fine
	fc.mu.Lock()
	defer fc.mu.Unlock()
	if fc.closed != 1 {
		t.Errorf("Close was called %d times on the service after a second Close", fc.closed)
	}
}

func TestCodeErrorsKeepTheirCodes(t *testing.T) {
	fc := &fakeCode{served: serving(remoteproto.CodeMethods), err: codedErr{code: remoteproto.CodeBusy}}
	r := codeRig(t, fc)
	r.hello(t)
	err := r.call(remoteproto.MethodLSPHover, codeParams, nil)
	var rpc *jsonrpc.Error
	if !errors.As(err, &rpc) || rpc.Code != remoteproto.CodeBusy {
		t.Errorf("err = %v", err)
	}
	if got := resultKind(codedErr{code: remoteproto.CodeBusy}); got != "busy" {
		t.Errorf("resultKind = %q", got)
	}
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}
