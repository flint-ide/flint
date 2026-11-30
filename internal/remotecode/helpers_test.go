//go:build unix

package remotecode

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"flint/internal/dap"
	"flint/internal/lsp"
	"flint/internal/remotecode/codetest"
	"flint/internal/remoteproto"
)

func TestMain(m *testing.M) {
	if codetest.MaybeRun() {
		return
	}
	os.Exit(m.Run())
}

// script writes an executable shell script that runs this test binary as the
// fake named by env ("FLINT_FAKE_LSP=1").
func script(t *testing.T, dir, name, env string) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte("#!/bin/sh\nexec env "+env+" "+exe+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return p
}

// rig is a service over a folder with a fake language server and a fake
// debug adapter.
type rig struct {
	t      *testing.T
	svc    *Service
	clock  *fakeClock
	folder string
	log    string
	bin    string

	mu    sync.Mutex
	notes []note
	// rawDefs are the locations the language manager returned, before the
	// service translated them.
	rawDefs []lsp.Location

	trusted bool
}

type note struct {
	method string
	params json.RawMessage
}

type fakeClock struct {
	mu      sync.Mutex
	now     time.Time
	waiters []waiter
}

type waiter struct {
	at time.Time
	ch chan time.Time
}

func newClock() *fakeClock { return &fakeClock{now: time.Unix(1_000_000, 0)} }

func (c *fakeClock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *fakeClock) After(d time.Duration) <-chan time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	ch := make(chan time.Time, 1)
	c.waiters = append(c.waiters, waiter{at: c.now.Add(d), ch: ch})
	return ch
}

// waiting is how many timers wait.
func (c *fakeClock) waiting() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return len(c.waiters)
}

func (c *fakeClock) Advance(d time.Duration) {
	c.mu.Lock()
	c.now = c.now.Add(d)
	var keep []waiter
	for _, w := range c.waiters {
		if !w.at.After(c.now) {
			w.ch <- c.now
		} else {
			keep = append(keep, w)
		}
	}
	c.waiters = keep
	c.mu.Unlock()
}

// recording wraps the real manager to see what it returned before the
// service translated it.
type recording struct {
	*lsp.Manager
	r *rig
}

func (m recording) Definition(ctx context.Context, path string, pos lsp.Position) ([]lsp.Location, error) {
	locs, err := m.Manager.Definition(ctx, path, pos)
	m.r.mu.Lock()
	m.r.rawDefs = append([]lsp.Location(nil), locs...)
	m.r.mu.Unlock()
	return locs, err
}

// configs is the fake debugger's run configurations.
type fakeDebugger struct {
	r    *rig
	fail error
	gate chan struct{} // when set, Start waits for it to close first
	// floodFirst: Start sends the service more events than it relays before
	// the manager starts (and tracks) the adapter.
	floodFirst bool
}

func (d fakeDebugger) Configs(context.Context, string) remoteproto.RunConfigsResult {
	return remoteproto.RunConfigsResult{Configs: []remoteproto.RunConfig{{ID: "py", Name: "app", Type: "python", Debug: "debugpy"}}}
}

func (d fakeDebugger) Start(ctx context.Context, mgr *dap.Manager, req StartRequest) (string, error) {
	if d.fail != nil {
		return "debugpy", d.fail
	}
	if d.gate != nil {
		<-d.gate
	}
	req.Out("console", "Starting "+req.Config+"\n")
	if d.floodFirst {
		for range remoteproto.MaxDebugEvents + 1 {
			d.r.svc.onEvent(req.ID, dap.Event{Name: "continued", Body: json.RawMessage(`{"threadId":1}`)})
		}
		mgr.Stop(req.ID) // what the flood's Stop does now: nothing is tracked yet
	}
	a := dap.Adapter{Argv: []string{d.r.bin + "/adapter"}, Env: os.Environ(), Dir: req.Folder, ID: "fake"}
	return "debugpy", mgr.StartAdapter(ctx, req.ID, a, json.RawMessage(`{}`), req.Breakpoints)
}

type options struct {
	trusted bool
	debug   error
	noLang  bool
	gate    chan struct{}
	flood   bool
}

func newRig(t *testing.T, o options) *rig {
	t.Helper()
	root := t.TempDir()
	folder, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	r := &rig{t: t, clock: newClock(), folder: folder, log: filepath.Join(t.TempDir(), "fake.log"), bin: t.TempDir(), trusted: o.trusted}
	write := func(p, text string) {
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(folder, "a.fk"), "first line of a\nsecond\n")
	write(filepath.Join(folder, "b.fk"), "b\n")
	write(filepath.Join(folder, "app.py"), "print(1)\n")
	write(filepath.Join(folder, ".git", "config"), "[core]\n")
	write(filepath.Join(outside, "secret.txt"), "SECRET-OUTSIDE\n")
	if err := os.Symlink(outside, filepath.Join(folder, "escape")); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLINT_FAKE_LOG", r.log)
	t.Setenv("FLINT_FAKE_FOLDER", folder)

	server := script(t, r.bin, "server", "FLINT_FAKE_LSP=1")
	script(t, r.bin, "adapter", "FLINT_FAKE_DAP=1")
	lsp.SetCustomLanguages([]lsp.CustomLanguage{{Language: "fake", Label: "Fake", Extensions: []string{".fk"}, Command: []string{server}}})
	t.Cleanup(func() { lsp.SetCustomLanguages(nil) })

	cfg := Config{Clock: r.clock, Notify: func(method string, params any) {
		b, _ := json.Marshal(params)
		r.mu.Lock()
		r.notes = append(r.notes, note{method, b})
		r.mu.Unlock()
	}}
	if !o.noLang {
		cfg.Languages = func(h Hooks) Languages {
			m := lsp.NewManager()
			m.Trusted = func(string) bool { return r.trusted }
			m.OnDiagnostics, m.OnStatus, m.PreviewAllowed = h.Diagnostics, h.Status, h.PreviewAllowed
			return recording{m, r}
		}
	}
	cfg.Debugger = fakeDebugger{r: r, fail: o.debug, gate: o.gate, floodFirst: o.flood}
	r.svc = New(cfg)
	t.Cleanup(r.svc.Close)
	return r
}

func (r *rig) inFolder(f string) bool { return f == r.folder }

// call serves a request as remotesession does and decodes the result into out.
func (r *rig) call(method string, params, out any) error {
	r.t.Helper()
	return r.callCtx(context.Background(), method, params, out)
}

func (r *rig) callCtx(ctx context.Context, method string, params, out any) error {
	r.t.Helper()
	raw, err := json.Marshal(params)
	if err != nil {
		r.t.Fatal(err)
	}
	res, err := r.svc.Call(ctx, method, raw, r.inFolder)
	if err != nil {
		return err
	}
	if out != nil {
		b, _ := json.Marshal(res)
		if err := json.Unmarshal(b, out); err != nil {
			r.t.Fatal(err)
		}
	}
	return nil
}

func (r *rig) open(rel, text string) remoteproto.OpenResult {
	r.t.Helper()
	var res remoteproto.OpenResult
	if err := r.call(remoteproto.MethodLSPOpen, remoteproto.DocText{Folder: r.folder, Path: rel, Text: text}, &res); err != nil {
		r.t.Fatalf("lsp.open %s: %v", rel, err)
	}
	return res
}

func (r *rig) pos(rel string) remoteproto.DocPos {
	return remoteproto.DocPos{Folder: r.folder, Path: rel}
}

// notesOf are the notifications of a method so far.
func (r *rig) notesOf(method string) []json.RawMessage {
	r.mu.Lock()
	defer r.mu.Unlock()
	var out []json.RawMessage
	for _, n := range r.notes {
		if n.method == method {
			out = append(out, n.params)
		}
	}
	return out
}

func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(30 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// logLines are the lines the fakes wrote.
func (r *rig) logLines() []string {
	b, _ := os.ReadFile(r.log)
	return strings.Split(strings.TrimSpace(string(b)), "\n")
}

func (r *rig) logHas(prefix string) bool {
	for _, l := range r.logLines() {
		if strings.HasPrefix(l, prefix) {
			return true
		}
	}
	return false
}

// pids are the processes the fake with this log prefix started.
func (r *rig) pids(prefix string) []int {
	var out []int
	for _, l := range r.logLines() {
		if rest, ok := strings.CutPrefix(l, prefix+" "); ok {
			if n, err := strconv.Atoi(rest); err == nil {
				out = append(out, n)
			}
		}
	}
	return out
}

func alive(pid int) bool { return syscall.Kill(pid, 0) == nil }

func (r *rig) expectGone(what string, pids []int) {
	r.t.Helper()
	if len(pids) == 0 {
		r.t.Fatalf("no %s process was started", what)
	}
	eventually(r.t, what+" to exit", func() bool {
		for _, p := range pids {
			if alive(p) {
				// a zombie of this test is not alive for us either way: Kill(0) succeeds on it, so look at its state
				if b, err := os.ReadFile("/proc/" + strconv.Itoa(p) + "/stat"); err == nil && strings.Contains(string(b), ") Z ") {
					continue
				}
				return false
			}
		}
		return true
	})
}
