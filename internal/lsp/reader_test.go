package lsp

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// logDocument appends what the fake server is told about documents to
// FLINT_FAKE_LOG, a line each.
func logDocument(method string, params json.RawMessage) {
	path := os.Getenv("FLINT_FAKE_LOG")
	what, about := strings.CutPrefix(method, "textDocument/did")
	if path == "" || !about && method != "initialize" && method != "shutdown" {
		return
	}
	var p struct {
		TextDocument   struct{ URI, Text string }
		ContentChanges []struct{ Text string }
	}
	_ = json.Unmarshal(params, &p)
	text := p.TextDocument.Text
	if len(p.ContentChanges) > 0 {
		text = p.ContentChanges[0].Text
	}
	if !about {
		what, p.TextDocument.URI = method, "server"
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s %q\n", what, filepath.Base(p.TextDocument.URI), text)
}

func documentLog(t *testing.T) (read func() string) {
	path := filepath.Join(t.TempDir(), "log")
	t.Setenv("FLINT_FAKE_LOG", path)
	return func() string {
		data, _ := os.ReadFile(path)
		return string(data)
	}
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func anyFile(string) error { return nil }

// A Reader opens a file while it looks at it, and an editor that opens or
// closes the same file meanwhile sees nothing of it.
func TestReaderBorrowsFiles(t *testing.T) {
	log := documentLog(t)
	m, root, path := closedManager(t, "full")
	writeFile(t, path, "on disk\n")
	r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
	if _, err := r.Symbols(testCtx(t), path); err != nil {
		t.Fatal(err)
	}
	m.Open(root, path, "in the editor\n")
	if got := r.Line(path, 0); got != "in the editor" {
		t.Errorf("line = %q", got)
	}
	m.Close(path) // the Reader still looks at it
	if _, err := r.Symbols(testCtx(t), path); err != nil {
		t.Fatal(err)
	}
	r.Close()
	want := `initialize server ""
Open main.go "on disk\n"
Change main.go "in the editor\n"
Close main.go ""
`
	waitFor(t, func() bool { return strings.Count(log(), "\n") == 4 })
	if log() != want {
		t.Errorf("log\n%s\nwant\n%s", log(), want)
	}
	if _, err := r.Symbols(testCtx(t), path); !errors.Is(err, ErrClosed) {
		t.Errorf("closed Reader: %v", err)
	}

	// The other way round: the editor keeps what a Reader gives back.
	m.Open(root, path, "in the editor\n")
	r = m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
	if _, err := r.FunctionsAt(testCtx(t), path, Position{}); err != nil {
		t.Fatal(err)
	}
	r.Close()
	if _, err := m.DocumentSymbols(testCtx(t), path); err != nil {
		t.Errorf("the editor lost its document: %v", err)
	}
	if n := strings.Count(log(), "Close "); n != 1 {
		t.Errorf("closed %d times:\n%s", n, log())
	}
}

func TestReaderKeepsFewFilesOpen(t *testing.T) {
	log := documentLog(t)
	m, root, _ := closedManager(t, "full")
	r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
	ctx := testCtx(t)
	var wg sync.WaitGroup
	for w := range 4 {
		wg.Go(func() {
			for i := w; i < maxReaderFiles+20; i += 4 {
				path := filepath.Join(root, fmt.Sprintf("f%d.go", i))
				if err := os.WriteFile(path, []byte("package p\n"), 0o600); err != nil {
					t.Error(err)
				}
				if _, err := r.Symbols(ctx, path); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	m.mu.Lock()
	open := len(m.docs)
	m.mu.Unlock()
	if open > maxReaderFiles {
		t.Errorf("%d files open", open)
	}
	r.Close()
	waitFor(t, func() bool { return strings.Count(log(), "Close ") == maxReaderFiles+20 })
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.docs) != 0 {
		t.Errorf("%d documents left", len(m.docs))
	}
}

func TestReaderRefusesFiles(t *testing.T) {
	log := documentLog(t)
	m, root, path := closedManager(t, "full")
	writeFile(t, path, "package p\n")
	binary, big := filepath.Join(root, "binary.go"), filepath.Join(root, "big.go")
	writeFile(t, binary, "a\x00b")
	writeFile(t, big, strings.Repeat("x", maxReaderFile+1))
	r := m.NewReader(ReaderOptions{Root: root, Allowed: func(p string) error {
		if p == path {
			return errors.New("not this one")
		}
		return nil
	}})
	defer r.Close()
	for file, want := range map[string]string{
		path: "not this one", binary: "not UTF-8", big: "at most 2 MB", root + "/dir.go": "no such file", root + "/a.txt": "no language server",
	} {
		if _, err := r.Symbols(testCtx(t), file); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", filepath.Base(file), err)
		}
	}
	if r.Line(path, 0) != "" {
		t.Error("a line of a refused file")
	}
	if log() != "" {
		t.Errorf("a server was asked:\n%s", log())
	}
}

// A Reader starts Flint's own servers in trusted folders only, and none that
// runs the folder's code.
func TestReaderStartsOnlyWhatItMay(t *testing.T) {
	for _, tt := range []struct {
		name, file string
		set        func(*Manager, *ReaderOptions)
		want       error
	}{
		{"go", "a.go", func(*Manager, *ReaderOptions) {}, nil},
		{"untrusted", "a.go", func(m *Manager, _ *ReaderOptions) { m.Trusted = func(string) bool { return false } }, ErrRestricted},
		{"python runs code", "a.py", func(*Manager, *ReaderOptions) {}, ErrNotRunning},
		{"rust runs code", "a.rs", func(*Manager, *ReaderOptions) {}, ErrNotRunning},
		{"the user's command", "a.go", func(m *Manager, _ *ReaderOptions) {
			m.Config = func(string) ServerConfig { return ServerConfig{Command: "/bin/own"} }
		}, ErrNotRunning},
		{"none may start", "a.go", func(_ *Manager, o *ReaderOptions) { o.NoStart = "an agent wrote here" }, ErrNotRunning},
	} {
		t.Run(tt.name, func(t *testing.T) {
			log := documentLog(t)
			m, root, _ := closedManager(t, "full")
			find := m.lookPath
			m.lookPath = func(string) (string, error) { return find("gopls") }
			path := filepath.Join(root, tt.file)
			writeFile(t, path, "x\n")
			o := ReaderOptions{Root: root, Allowed: anyFile}
			tt.set(m, &o)
			r := m.NewReader(o)
			defer r.Close()
			can := r.CanAnswer(path)
			if log() != "" {
				t.Fatal("asking whether it can started a server")
			}
			_, err := r.Symbols(testCtx(t), path)
			if !errors.Is(can, tt.want) || !errors.Is(err, tt.want) {
				t.Errorf("can = %v, symbols = %v", can, err)
			}
			if started := log() != ""; started != (tt.want == nil) {
				t.Errorf("started: %v", started)
			}
		})
	}
}

// A server started for a Reader is no news for the editor, and stops when
// nobody reads; the editor takes it over when it opens a file.
func TestReaderServerIsQuiet(t *testing.T) {
	log := documentLog(t)
	m, root, path := closedManager(t, "full")
	m.quietFor = 50 * time.Millisecond
	writeFile(t, path, "package p\n")
	var mu sync.Mutex
	var heard []string
	m.OnStatus = func(s Status) { mu.Lock(); heard = append(heard, s.State); mu.Unlock() }
	m.OnDiagnostics = func(p string, d []Diagnostic) { mu.Lock(); heard = append(heard, "problems"); mu.Unlock() }
	news := func() string { mu.Lock(); defer mu.Unlock(); return strings.Join(heard, " ") }
	read := func() {
		t.Helper()
		r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
		defer r.Close()
		if _, err := r.Symbols(testCtx(t), path); err != nil {
			t.Fatal(err)
		}
	}
	read()
	if len(m.Statuses()) != 0 {
		t.Errorf("statuses = %+v", m.Statuses())
	}
	waitFor(t, func() bool { return strings.Contains(log(), "shutdown ") })
	if news() != "" {
		t.Errorf("the editor heard %q", news())
	}

	m.quietFor = time.Hour
	read()
	m.Open(root, path, "package p\n")
	if n := strings.Count(log(), "initialize "); n != 2 {
		t.Errorf("%d servers started", n)
	}
	waitFor(t, func() bool { return strings.Contains(news(), "problems") })
	if len(m.Statuses()) != 1 {
		t.Errorf("statuses = %+v", m.Statuses())
	}
}

// Problems of files only a Reader looks at stay out of the editor until it
// opens one.
func TestReaderKeepsProblemsQuiet(t *testing.T) {
	m, root, _ := closedManager(t, "full")
	find := m.lookPath
	m.lookPath = func(string) (string, error) { return find("gopls") }
	open, read := filepath.Join(root, "open.py"), filepath.Join(root, "read.py")
	writeFile(t, read, "x\n")
	heard := make(chan string, 10)
	m.OnDiagnostics = func(p string, d []Diagnostic) { heard <- fmt.Sprint(filepath.Base(p), len(d)) }
	m.Open(root, open, "x\n")
	if got := <-heard; got != "open.py2" {
		t.Fatal(got)
	}
	r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
	defer r.Close()
	if _, err := r.Symbols(testCtx(t), read); err != nil {
		t.Fatal(err)
	}
	waitFor(t, func() bool {
		m.mu.Lock()
		defer m.mu.Unlock()
		return len(m.servers[key{root, "python"}].srv.published()) == 2
	})
	select {
	case got := <-heard:
		t.Errorf("the editor heard %s", got)
	default:
	}
	m.Open(root, read, "x\n")
	if got := <-heard; got != "read.py2" {
		t.Error(got)
	}
}

func TestFewServersForReaders(t *testing.T) {
	log := documentLog(t)
	m, _, _ := closedManager(t, "full")
	var readers []*Reader
	read := func() error {
		root := t.TempDir()
		path := filepath.Join(root, "a.go")
		writeFile(t, path, "package p\n")
		r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
		readers = append(readers, r)
		_, err := r.Symbols(testCtx(t), path)
		return err
	}
	for range maxReaderServers {
		if err := read(); err != nil {
			t.Fatal(err)
		}
	}
	if err := read(); err == nil || !strings.Contains(err.Error(), "other folders") {
		t.Errorf("one more: %v", err)
	}
	readers[0].Close() // its server is unused now and makes room
	if err := read(); err != nil {
		t.Error(err)
	}
	waitFor(t, func() bool { return strings.Count(log(), "shutdown ") == 1 })
	for _, r := range readers {
		r.Close()
	}
}

// The Reader's call hierarchy leaves the one open in the editor alone.
func TestReaderCalls(t *testing.T) {
	m, root, path := fakeManager(t, "full")
	ctx := testCtx(t)
	open, err := m.CallHierarchy(ctx, path, Position{})
	if err != nil || len(open) != 1 {
		t.Fatalf("hierarchy = %+v, %v", open, err)
	}
	r := m.NewReader(ReaderOptions{Root: root, Allowed: anyFile})
	defer r.Close()
	fns, err := r.FunctionsAt(ctx, path, Position{})
	if err != nil || len(fns) != 1 || fns[0].Name != "run" {
		t.Fatalf("functions = %+v, %v", fns, err)
	}
	calls, total, err := r.Calls(ctx, fns[0], true)
	if err != nil || total != 1 || calls[0].Name != "helper" || calls[0].Sites[0].Path != path {
		t.Errorf("calls = %+v, %v", calls, err)
	}
	if list, err := m.Calls(ctx, path, open[0].ID, false); err != nil || list.Total != 1 {
		t.Errorf("the editor's hierarchy: %+v, %v", list, err)
	}
	if locs, err := r.Implementation(ctx, path, Position{}); err != nil || len(locs) != 1 {
		t.Errorf("implementations = %+v, %v", locs, err)
	}
}
