package host

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"flint/internal/extensions/manifest"
	"flint/internal/extensions/sandbox"
)

// The host's tests drive testdata/testext, a Go program built once per run.

var (
	buildOnce sync.Once
	buildDir  string
	buildErr  error
)

// testextSource returns a folder with the test extension, built; the test is
// skipped when there is no go command to build it.
func testextSource(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	buildOnce.Do(func() {
		buildDir, buildErr = os.MkdirTemp("", "flint-testext-")
		if buildErr != nil {
			return
		}
		out, err := exec.Command("go", "build", "-o", filepath.Join(buildDir, "testext"+exeSuffix), "./testdata/testext").CombinedOutput()
		if err != nil {
			buildErr = errors.New(string(out))
			return
		}
		data, err := os.ReadFile("testdata/testext/flint-extension.json")
		if err == nil {
			err = os.WriteFile(filepath.Join(buildDir, "flint-extension.json"), data, 0o644)
		}
		buildErr = err
	})
	if buildErr != nil {
		t.Fatal(buildErr)
	}
	return buildDir
}

func TestMain(m *testing.M) {
	sandbox.Main() // the tests' sandboxed extensions start this binary as their launcher
	backoffBase = 20 * time.Millisecond
	code := m.Run()
	if buildDir != "" {
		_ = os.RemoveAll(buildDir)
	}
	os.Exit(code)
}

// fakeApp is App in memory.
type fakeApp struct {
	mu       sync.Mutex
	roots    []string
	trusted  map[string]bool
	events   []string
	opened   []string
	asked    []string
	confirm  bool
	disabled map[string]bool
	settings map[string]json.RawMessage
	sets     map[string]bool // decoration sets the user switched
}

func (a *fakeApp) Roots() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string{}, a.roots...)
}

func (a *fakeApp) Trusted(p string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.trusted[p]
}

func (a *fakeApp) Emit(event string, data ...any) {
	b, _ := json.Marshal(data)
	a.mu.Lock()
	defer a.mu.Unlock()
	a.events = append(a.events, event+" "+string(b))
}

func (a *fakeApp) OpenURL(link string) error {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.opened = append(a.opened, link)
	return nil
}

func (a *fakeApp) Confirm(title, message, _ string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.asked = append(a.asked, title+"\n"+message)
	return a.confirm
}

func (a *fakeApp) Choose(string, string, []string) string { return "" }

func (a *fakeApp) Enabled(id string) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	return !a.disabled[id]
}

func (a *fakeApp) SetEnabled(set string, def bool) bool {
	a.mu.Lock()
	defer a.mu.Unlock()
	if on, ok := a.sets[set]; ok {
		return on
	}
	return def
}

func (a *fakeApp) Settings(id string) json.RawMessage {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.settings[id]
}

func (a *fakeApp) Version() string { return "v9.9.9" }

// eventsLike returns the events starting with prefix.
func (a *fakeApp) eventsLike(prefix string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	var out []string
	for _, e := range a.events {
		if strings.HasPrefix(e, prefix) {
			out = append(out, e)
		}
	}
	return out
}

type memSecrets struct {
	mu sync.Mutex
	m  map[string]string
}

func (s *memSecrets) Get(service, account string) (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v, ok := s.m[service+"/"+account]
	if !ok {
		return "", fs.ErrNotExist
	}
	return v, nil
}

func (s *memSecrets) Set(service, account, value string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.m[service+"/"+account] = value
	return nil
}

func (s *memSecrets) Delete(service, account string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.m, service+"/"+account)
	return nil
}

type fixture struct {
	h       *Host
	app     *fakeApp
	secrets *memSecrets
	root    string // trusted
	other   string // open, untrusted
}

func setup(t *testing.T, change func(o *Options)) fixture {
	t.Helper()
	src := testextSource(t)
	root, other := realDir(t), realDir(t)
	app := &fakeApp{
		roots: []string{root, other}, trusted: map[string]bool{root: true}, confirm: true,
		disabled: map[string]bool{}, settings: map[string]json.RawMessage{"test.ext": json.RawMessage(`{"count": 42}`)},
	}
	secrets := &memSecrets{m: map[string]string{}}
	o := Options{
		Dir: filepath.Join(t.TempDir(), "extensions"), App: app, Secrets: secrets, Environ: MinimalEnv,
		CallTimeout: 3 * time.Second, StopTimeout: time.Second,
	}
	if change != nil {
		change(&o)
	}
	h := New(o)
	t.Cleanup(h.Close)
	if _, err := h.Install(src); err != nil {
		t.Fatal(err)
	}
	return fixture{h: h, app: app, secrets: secrets, root: root, other: other}
}

func realDir(t *testing.T) string {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func (f fixture) exec(t *testing.T, command string, args any) error {
	t.Helper()
	raw, _ := json.Marshal(args)
	return f.h.Execute(context.Background(), "test.ext", "test.ext."+command, raw)
}

func (f fixture) log(t *testing.T) string {
	t.Helper()
	s, err := f.h.Log("test.ext")
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// waitFor polls cond for up to 5 s (tests only).
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	// Generous: `go test ./...` runs many packages at once, and stopping an
	// extension alone may take its 2 s shutdown and 2 s kill grace.
	deadline := time.Now().Add(15 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (f fixture) state() string { return f.h.List()[0].State }

func needSandbox(t *testing.T) sandbox.Support {
	t.Helper()
	s := sandbox.Probe()
	if !s.Available {
		t.Skipf("no sandbox on this system: %s", s.Reason)
	}
	return s
}

// sandboxedSource is the test extension's folder with "sandbox": section in
// its manifest's run.
func sandboxedSource(t *testing.T, section string) string {
	t.Helper()
	src := testextSource(t)
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join(src, manifest.FileName))
	if err != nil {
		t.Fatal(err)
	}
	const run = `"run": { "command": "testext" }`
	if !strings.Contains(string(data), run) {
		t.Fatal("the test extension's manifest changed")
	}
	data = []byte(strings.Replace(string(data), run, `"run": { "command": "testext", "sandbox": `+section+` }`, 1))
	if err := os.WriteFile(filepath.Join(dir, manifest.FileName), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(filepath.Join(src, "testext"+exeSuffix), filepath.Join(dir, "testext"+exeSuffix)); err != nil {
		bin, err := os.ReadFile(filepath.Join(src, "testext"+exeSuffix))
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "testext"+exeSuffix), bin, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// setupSandboxed is setup with the sandboxed manifest.
func setupSandboxed(t *testing.T, section string, change func(o *Options)) fixture {
	t.Helper()
	src := sandboxedSource(t, section)
	root, other := realDir(t), realDir(t)
	app := &fakeApp{
		roots: []string{root, other}, trusted: map[string]bool{root: true}, confirm: true,
		disabled: map[string]bool{}, settings: map[string]json.RawMessage{},
	}
	o := Options{
		Dir: filepath.Join(realDir(t), "extensions"), App: app, Secrets: &memSecrets{m: map[string]string{}}, Environ: MinimalEnv,
		CallTimeout: 3 * time.Second, StopTimeout: time.Second,
	}
	if change != nil {
		change(&o)
	}
	h := New(o)
	t.Cleanup(h.Close)
	if _, err := h.Install(src); err != nil {
		t.Fatal(err)
	}
	return fixture{h: h, app: app, root: root, other: other}
}
