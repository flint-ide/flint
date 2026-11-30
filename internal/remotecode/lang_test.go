//go:build unix

package remotecode

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"flint/internal/jsonrpc"
	"flint/internal/lsp"
	"flint/internal/remoteproto"
)

func code(err error) int {
	var c interface{ RPC() (int, any) }
	if errors.As(err, &c) {
		n, _ := c.RPC()
		return n
	}
	var rpc *jsonrpc.Error
	if errors.As(err, &rpc) {
		return rpc.Code
	}
	return 0
}

func TestLanguageRoundTrip(t *testing.T) {
	t.Setenv("FLINT_FAKE_HOVER", "5")
	r := newRig(t, options{trusted: true})
	res := r.open("a.fk", "first line of a\nsecond\n")
	if !res.Served {
		t.Fatalf("open = %+v", res)
	}
	var comp remoteproto.CompletionResult
	if err := r.call(remoteproto.MethodLSPCompletion, r.pos("a.fk"), &comp); err != nil || len(comp.Items) != 3 || comp.Items[0].Label != "item0" {
		t.Fatalf("completion = %+v, %v", comp, err)
	}
	var hover remoteproto.HoverResult
	if err := r.call(remoteproto.MethodLSPHover, r.pos("a.fk"), &hover); err != nil || hover.Text != "hhhhh" {
		t.Fatalf("hover = %+v, %v", hover, err)
	}
	var fmtRes remoteproto.FormatResult
	if err := r.call(remoteproto.MethodLSPFormat, remoteproto.FormatParams{Folder: r.folder, Path: "a.fk", TabSize: 4}, &fmtRes); err != nil || len(fmtRes.Edits) != 1 {
		t.Fatalf("format = %+v, %v", fmtRes, err)
	}
	// The fake publishes diagnostics on open; they arrive for the open document, as relative paths.
	eventually(t, "diagnostics", func() bool { return len(r.notesOf(remoteproto.NotifyDiagnostics)) > 0 })
	var d remoteproto.DiagnosticsNotice
	if err := json.Unmarshal(r.notesOf(remoteproto.NotifyDiagnostics)[0], &d); err != nil || d.Path != "a.fk" || d.Folder != r.folder || len(d.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %+v, %v", d, err)
	}
	// A file nobody opened has its diagnostics dropped.
	for _, raw := range r.notesOf(remoteproto.NotifyDiagnostics) {
		var n remoteproto.DiagnosticsNotice
		_ = json.Unmarshal(raw, &n)
		if n.Path != "a.fk" {
			t.Errorf("diagnostics of %q reached the desktop", n.Path)
		}
	}
	// A request for a document that is not open is refused.
	if err := r.call(remoteproto.MethodLSPHover, r.pos("b.fk"), nil); code(err) != remoteproto.CodeRefused {
		t.Errorf("hover of a document that is not open: %v", err)
	}
}

func TestDefinitionDropsLocationsOutsideTheFolder(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "first line of a\nsecond\n")
	var res remoteproto.LocationsResult
	if err := r.call(remoteproto.MethodLSPDefinition, r.pos("a.fk"), &res); err != nil {
		t.Fatal(err)
	}
	// The fake answers with six: in the folder, /etc/passwd, behind a link out,
	// in .git, untitled: and a file: URI of another host. The manager's own
	// decoder drops untitled: (not a file), so four reach the service.
	if len(res.Locations) != 1 || res.Locations[0].Path != "a.fk" || res.Outside != 4 {
		t.Fatalf("result = %+v", res)
	}
	if res.Locations[0].Preview != "first line of a" {
		t.Errorf("preview = %q", res.Locations[0].Preview)
	}
	// No line of a file outside the folder was read for a preview.
	r.mu.Lock()
	raw := r.rawDefs
	r.mu.Unlock()
	if len(raw) == 0 {
		t.Fatal("the manager returned no locations")
	}
	for _, l := range raw {
		if !strings.HasSuffix(l.Path, "a.fk") && l.Preview != "" {
			t.Errorf("a preview was read from %s: %q", l.Path, l.Preview)
		}
	}
	// And the same for references.
	var refs remoteproto.LocationsResult
	if err := r.call(remoteproto.MethodLSPReferences, r.pos("a.fk"), &refs); err != nil || len(refs.Locations) != 1 || refs.Outside != 4 {
		t.Fatalf("references = %+v, %v", refs, err)
	}
}

func TestBoundedResults(t *testing.T) {
	t.Run("completion is cut to 1000 and incomplete", func(t *testing.T) {
		t.Setenv("FLINT_FAKE_ITEMS", "5000")
		r := newRig(t, options{trusted: true})
		r.open("a.fk", "x")
		var res remoteproto.CompletionResult
		if err := r.call(remoteproto.MethodLSPCompletion, r.pos("a.fk"), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Items) != remoteproto.MaxCompletionItems || !res.Incomplete {
			t.Errorf("items = %d, incomplete = %v", len(res.Items), res.Incomplete)
		}
	})
	t.Run("hover of 1 MiB is cut", func(t *testing.T) {
		t.Setenv("FLINT_FAKE_HOVER", "1048576")
		r := newRig(t, options{trusted: true})
		r.open("a.fk", "x")
		var res remoteproto.HoverResult
		if err := r.call(remoteproto.MethodLSPHover, r.pos("a.fk"), &res); err != nil {
			t.Fatal(err)
		}
		if len(res.Text) != remoteproto.MaxHover {
			t.Errorf("hover = %d bytes", len(res.Text))
		}
	})
	t.Run("formatting over the edit limit is too large", func(t *testing.T) {
		t.Setenv("FLINT_FAKE_EDITS", "10001")
		r := newRig(t, options{trusted: true})
		r.open("a.fk", "x")
		// internal/lsp refuses more than its own maxEdits first; either way the answer does not cross.
		err := r.call(remoteproto.MethodLSPFormat, remoteproto.FormatParams{Folder: r.folder, Path: "a.fk"}, nil)
		if err == nil {
			t.Fatal("10001 edits crossed")
		}
	})
	t.Run("diagnostics are cut to 1000", func(t *testing.T) {
		t.Setenv("FLINT_FAKE_DIAGS", "5000")
		r := newRig(t, options{trusted: true})
		r.open("a.fk", "x")
		eventually(t, "diagnostics", func() bool { return len(r.notesOf(remoteproto.NotifyDiagnostics)) > 0 })
		var d remoteproto.DiagnosticsNotice
		_ = json.Unmarshal(r.notesOf(remoteproto.NotifyDiagnostics)[0], &d)
		if len(d.Diagnostics) != remoteproto.MaxDiagnostics {
			t.Errorf("diagnostics = %d", len(d.Diagnostics))
		}
	})
	t.Run("a document over MaxEdit is refused", func(t *testing.T) {
		r := newRig(t, options{trusted: true})
		err := r.call(remoteproto.MethodLSPOpen, remoteproto.DocText{Folder: r.folder, Path: "a.fk", Text: strings.Repeat("x", remoteproto.MaxEdit+1)}, nil)
		if code(err) != remoteproto.CodeTooLarge {
			t.Errorf("err = %v", err)
		}
		r.open("a.fk", "x")
		err = r.call(remoteproto.MethodLSPChange, remoteproto.DocText{Folder: r.folder, Path: "a.fk", Text: strings.Repeat("x", remoteproto.MaxEdit+1)}, nil)
		if code(err) != remoteproto.CodeTooLarge {
			t.Errorf("change err = %v", err)
		}
	})
}

func TestPerSessionLimits(t *testing.T) {
	t.Run("the 33rd document is busy", func(t *testing.T) {
		r := newRig(t, options{trusted: true})
		for i := 0; i < remoteproto.MaxCodeDocs; i++ {
			r.open("f"+string(rune('a'+i%26))+string(rune('a'+i/26))+".fk", "x")
			r.clock.Advance(time.Second) // the rate limit is not what this tests
		}
		err := r.call(remoteproto.MethodLSPOpen, remoteproto.DocText{Folder: r.folder, Path: "one-more.fk", Text: "x"}, nil)
		if code(err) != remoteproto.CodeBusy {
			t.Errorf("err = %v", err)
		}
		// A document that is open can be opened again.
		r.clock.Advance(time.Second)
		r.open("faa.fk", "y")
	})
	t.Run("the 5th server is busy", func(t *testing.T) {
		r := newRig(t, options{trusted: true})
		var folders []string
		for i := 0; i < remoteproto.MaxCodeServers+1; i++ {
			dir, _ := filepath.EvalSymlinks(t.TempDir())
			folders = append(folders, dir)
		}
		r.svc.cfg.Notify = func(string, any) {}
		for i, f := range folders {
			raw, _ := json.Marshal(remoteproto.DocText{Folder: f, Path: "a.fk", Text: "x"})
			_, err := r.svc.Call(context.Background(), remoteproto.MethodLSPOpen, raw, func(string) bool { return true })
			if i < remoteproto.MaxCodeServers && err != nil {
				t.Fatalf("server %d: %v", i, err)
			}
			if i == remoteproto.MaxCodeServers && code(err) != remoteproto.CodeBusy {
				t.Errorf("server %d: err = %v", i, err)
			}
		}
	})
	t.Run("the 41st request in a second is busy", func(t *testing.T) {
		r := newRig(t, options{trusted: true})
		r.open("a.fk", "x")
		busy := 0
		for i := 0; i < 50; i++ {
			if err := r.call(remoteproto.MethodLSPHover, r.pos("a.fk"), nil); code(err) == remoteproto.CodeBusy {
				busy++
			}
		}
		// One request (the open) and 39 hovers fit into the burst of 40.
		if busy != 11 {
			t.Errorf("busy = %d, want 11", busy)
		}
		r.clock.Advance(time.Second)
		if err := r.call(remoteproto.MethodLSPHover, r.pos("a.fk"), nil); err != nil {
			t.Errorf("after a second: %v", err)
		}
		// State-keeping requests are never dropped.
		for i := 0; i < 100; i++ {
			if err := r.call(remoteproto.MethodLSPChange, remoteproto.DocText{Folder: r.folder, Path: "a.fk", Text: "y"}, nil); err != nil {
				t.Fatalf("change %d: %v", i, err)
			}
		}
	})
}

func TestDiagnosticsAreMergedPerDocument(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "x")
	eventually(t, "the first diagnostics", func() bool { return len(r.notesOf(remoteproto.NotifyDiagnostics)) == 1 })
	for i := 0; i < 100; i++ {
		if err := r.call(remoteproto.MethodLSPChange, remoteproto.DocText{Folder: r.folder, Path: "a.fk", Text: "c" + string(rune('A'+i%26)) + string(rune('a'+i/26))}, nil); err != nil {
			t.Fatal(err)
		}
	}
	last := "c" + string(rune('A'+99%26)) + string(rune('a'+99/26))
	dk := docKey{r.folder, "a.fk"}
	eventually(t, "the server's last diagnostics", func() bool {
		r.svc.mu.Lock()
		defer r.svc.mu.Unlock()
		d := r.svc.diags[dk]
		return d != nil && d.has && len(d.pending) == 1 && d.pending[0].Message == last
	})
	if n := len(r.notesOf(remoteproto.NotifyDiagnostics)); n != 1 {
		t.Fatalf("%d notifications within the interval, want 1 (the rest merged)", n)
	}
	r.clock.Advance(remoteproto.DiagnosticsEvery)
	eventually(t, "the merged diagnostics", func() bool { return len(r.notesOf(remoteproto.NotifyDiagnostics)) == 2 })
	var d remoteproto.DiagnosticsNotice
	_ = json.Unmarshal(r.notesOf(remoteproto.NotifyDiagnostics)[1], &d)
	if len(d.Diagnostics) != 1 || d.Diagnostics[0].Message != last {
		t.Errorf("the merged notification = %+v, want the last one's (%s)", d, last)
	}
}

func TestCancellationReachesTheServer(t *testing.T) {
	t.Setenv("FLINT_FAKE_SLOW", "1")
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "x")
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.callCtx(ctx, remoteproto.MethodLSPHover, r.pos("a.fk"), nil) }()
	eventually(t, "the server to hold the request", func() bool { return r.logHas("lsp hover waiting") })
	start := time.Now()
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Error("a cancelled hover succeeded")
		}
		if time.Since(start) > 5*time.Second {
			t.Error("the method did not return at once")
		}
	case <-time.After(15 * time.Second):
		t.Fatal("the cancelled hover never returned")
	}
	eventually(t, "$/cancelRequest at the server", func() bool { return r.logHas("lsp cancel") })
}

func TestServerStopsWhenItsLastDocumentClosed(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "x")
	r.open("b.fk", "y")
	eventually(t, "the server", func() bool { return len(r.pids("lsp start")) == 1 })
	pids := r.pids("lsp start")
	if err := r.call(remoteproto.MethodLSPClose, remoteproto.DocRef{Folder: r.folder, Path: "a.fk"}, nil); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(remoteproto.ServerIdle + time.Second)
	time.Sleep(200 * time.Millisecond)
	if !alive(pids[0]) {
		t.Fatal("the server stopped while a document was still open")
	}
	if err := r.call(remoteproto.MethodLSPClose, remoteproto.DocRef{Folder: r.folder, Path: "b.fk"}, nil); err != nil {
		t.Fatal(err)
	}
	eventually(t, "the idle timer", func() bool { return r.clock.waiting() > 0 })
	r.clock.Advance(remoteproto.ServerIdle - time.Second)
	time.Sleep(200 * time.Millisecond)
	if !alive(pids[0]) {
		t.Fatal("the server stopped before ServerIdle")
	}
	r.clock.Advance(2 * time.Second)
	r.expectGone("language server", pids)
}

func TestCloseStopsEverything(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "x")
	eventually(t, "the server", func() bool { return len(r.pids("lsp start")) == 1 })
	pids := r.pids("lsp start")
	r.svc.Close()
	r.expectGone("language server", pids)
	if err := r.call(remoteproto.MethodLSPHover, r.pos("a.fk"), nil); err == nil {
		t.Error("a closed service answered")
	}
	r.svc.Close() // twice is fine
}

func TestUntrustedFolderStartsNoCodeRunningServer(t *testing.T) {
	r := newRig(t, options{trusted: false})
	bin := t.TempDir()
	// A built-in Python spec runs the folder's code; a Go one does not.
	script(t, bin, "basedpyright-langserver", "FLINT_FAKE_LSP=1")
	script(t, bin, "gopls", "FLINT_FAKE_LSP=1")
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, rel := range []string{"x.py", "x.go"} {
		if err := os.WriteFile(filepath.Join(r.folder, rel), []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.open("a.fk", "x")                  // a custom server
	r.open("x.py", "x")                  // a built-in server with a trust reason
	res := r.open("x.go", "package x\n") // gopls runs in an untrusted folder, as locally
	if !res.Served {
		t.Fatalf("open = %+v", res)
	}
	eventually(t, "the held-back servers' statuses", func() bool {
		restricted := 0
		for _, raw := range r.notesOf(remoteproto.NotifyLSPStatus) {
			var n remoteproto.StatusNotice
			_ = json.Unmarshal(raw, &n)
			if n.State == remoteproto.StateRestricted && strings.Contains(n.Message, "Restricted Mode") {
				if !strings.Contains(n.Message, "flint daemon --trust") || strings.Contains(n.Message, "Trust Folder") {
					t.Errorf("status message %q must give the machine's trust advice, not the desktop's", n.Message)
				}
				restricted++
			}
		}
		return restricted >= 2
	})
	eventually(t, "gopls", func() bool { return len(r.pids("lsp start")) == 1 })
	time.Sleep(300 * time.Millisecond)
	if n := len(r.pids("lsp start")); n != 1 {
		t.Errorf("%d servers started in an untrusted folder; only gopls may", n)
	}
	// Trust is read on every start: the folder trusted since, a reopened document starts the custom server.
	r.trusted = true
	if err := r.call(remoteproto.MethodLSPClose, remoteproto.DocRef{Folder: r.folder, Path: "a.fk"}, nil); err != nil {
		t.Fatal(err)
	}
	r.clock.Advance(time.Second)
	r.open("a.fk", "x")
	// The reopened custom server starts, and so does Python's, held back until now.
	eventually(t, "the servers after trust", func() bool { return len(r.pids("lsp start")) == 3 })
}

func TestRequestsAreCheckedBeforeAnythingRuns(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.clock.Advance(time.Hour)
	for _, tc := range []struct {
		name, method, params string
	}{
		{"unknown field", remoteproto.MethodLSPOpen, `{"folder":"` + r.folder + `","path":"a.fk","text":"","server":"/bin/sh"}`},
		{"a command", remoteproto.MethodLSPOpen, `{"folder":"` + r.folder + `","path":"a.fk","text":"","command":["sh"]}`},
		{"a folder that is not hello's", remoteproto.MethodLSPOpen, `{"folder":"/etc","path":"passwd","text":""}`},
		{"dotdot", remoteproto.MethodLSPOpen, `{"folder":"` + r.folder + `","path":"../x.fk","text":""}`},
		{"absolute", remoteproto.MethodLSPOpen, `{"folder":"` + r.folder + `","path":"/etc/passwd","text":""}`},
		{".git", remoteproto.MethodLSPOpen, `{"folder":"` + r.folder + `","path":".git/config","text":""}`},
		{"trailing data", remoteproto.MethodLSPClose, `{"folder":"` + r.folder + `","path":"a.fk"} {}`},
		{"a negative position", remoteproto.MethodLSPHover, `{"folder":"` + r.folder + `","path":"a.fk","line":-1,"character":0}`},
		{"a session that is not valid", remoteproto.MethodDapStop, `{"session":"../x"}`},
		{"a step that is not one", remoteproto.MethodDapStep, `{"session":"s1","action":"rm -rf","thread":1}`},
		{"unknown method", "lsp.rename", `{}`},
	} {
		_, err := r.svc.Call(context.Background(), tc.method, json.RawMessage(tc.params), r.inFolder)
		if err == nil {
			t.Errorf("%s: accepted", tc.name)
		}
		r.clock.Advance(time.Second)
	}
	if len(r.pids("lsp start")) != 0 {
		t.Error("a server started for a refused request")
	}
	// A service without a language manager serves no language method.
	bare := newRig(t, options{trusted: true, noLang: true})
	if bare.svc.Serves(remoteproto.MethodLSPOpen) || !bare.svc.Serves(remoteproto.MethodDapStart) {
		t.Error("Serves does not follow the configuration")
	}
}

// A server that asks to edit files, show a document or run a command is
// answered with a refusal, and none of it happens.
func TestServerRequestsAreRefused(t *testing.T) {
	t.Setenv("FLINT_FAKE_REQS", "1")
	r := newRig(t, options{trusted: true})
	target := filepath.Join(r.folder, "b.fk")
	r.open("a.fk", "first line of a\nsecond\n")
	for _, id := range []string{"9001", "9002", "9003"} {
		eventually(t, "the answer to request "+id, func() bool { return r.logHas("lsp answer " + id + " ") })
	}
	answers := map[string]string{}
	for _, l := range r.logLines() {
		if rest, ok := strings.CutPrefix(l, "lsp answer "); ok {
			id, body, _ := strings.Cut(rest, " ")
			answers[id] = body
		}
	}
	if !strings.Contains(answers["9001"], `"applied":false`) {
		t.Errorf("applyEdit answered %s, want applied:false", answers["9001"])
	}
	for _, id := range []string{"9002", "9003"} {
		if !strings.Contains(answers[id], `"code"`) {
			t.Errorf("request %s answered %s, want an error", id, answers[id])
		}
	}
	if b, _ := os.ReadFile(target); string(b) != "b\n" {
		t.Errorf("b.fk = %q: the edit was applied", b)
	}
	// Only diagnostics and status ever reach the desktop: nothing was opened or run.
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, n := range r.notes {
		if n.method != remoteproto.NotifyDiagnostics && n.method != remoteproto.NotifyLSPStatus {
			t.Errorf("unexpected notification %s", n.method)
		}
	}
}

// Diagnostics of a document that now resolves to outside the folder are not relayed.
func TestDiagnosticsOfAnEscapedDocumentAreDropped(t *testing.T) {
	r := newRig(t, options{trusted: true})
	r.open("a.fk", "x\n")
	eventually(t, "diagnostics", func() bool { return len(r.notesOf(remoteproto.NotifyDiagnostics)) > 0 })
	n := len(r.notesOf(remoteproto.NotifyDiagnostics))
	a := filepath.Join(r.folder, "a.fk")
	if err := os.Remove(a); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(r.folder, "escape", "secret.txt"), a); err != nil {
		t.Fatal(err)
	}
	r.svc.onDiagnostics(a, []lsp.Diagnostic{{Message: "late"}})
	r.clock.Advance(time.Minute)
	if got := len(r.notesOf(remoteproto.NotifyDiagnostics)); got != n {
		t.Errorf("%d diagnostics notices, want %d: a path that left the folder was relayed", got, n)
	}
}

// Documents and breakpoints behind a link out of the folder are refused.
func TestSymlinkedPathsAreRefused(t *testing.T) {
	r := newRig(t, options{trusted: true})
	err := r.call(remoteproto.MethodLSPOpen, remoteproto.DocText{Folder: r.folder, Path: "escape/x.fk", Text: "x"}, nil)
	if code(err) != remoteproto.CodeRefused {
		t.Errorf("lsp.open through a link out: %v", err)
	}
	err = r.call(remoteproto.MethodDapBreakpoint, remoteproto.BreakpointsParams{Folder: r.folder, Path: "escape/secret.txt", Session: "s1"}, nil)
	if code(err) != remoteproto.CodeRefused {
		t.Errorf("dap.setBreakpoints through a link out: %v", err)
	}
}
