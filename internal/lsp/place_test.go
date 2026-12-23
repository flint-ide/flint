package lsp

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func testPlace() *Place {
	swap := func(from, to string) func(string) (string, bool) {
		return func(p string) (string, bool) {
			if p == from {
				return to, true
			}
			rest, ok := strings.CutPrefix(p, from+"/")
			return to + "/" + rest, ok
		}
	}
	return &Place{
		Name:     "the dev container",
		LookPath: exec.LookPath,
		There:    swap("/home/me/my app", "/workspaces/app"),
		Here:     swap("/workspaces/app", "/home/me/my app"),
	}
}

func TestPlaceTranslatesURIs(t *testing.T) {
	p := testPlace()
	tests := []struct {
		name     string
		in, want string
		from     bool
	}{
		{"a document", `{"textDocument":{"uri":"file:///home/me/my%20app/a.go"}}`, `{"textDocument":{"uri":"file:///workspaces/app/a.go"}}`, false},
		{"text stays", `{"uri":"file:///home/me/my%20app/a.go","text":"\"uri\": \"file:///home/me/my%20app/a.go\""}`,
			`{"uri":"file:///workspaces/app/a.go","text":"\"uri\": \"file:///home/me/my%20app/a.go\""}`, false},
		{"a file elsewhere on this computer", `{"uri":"file:///etc/hosts"}`, `{"uri":"file:///etc/hosts"}`, false},
		{"back", `[{"targetUri": "file:///workspaces/app/a.go"}]`, `[{"targetUri": "file:///home/me/my%20app/a.go"}]`, true},
		{"the changes of an edit", `{"changes":{"file:///workspaces/app/a.go" : [{"newText":"file:///workspaces/app/a.go"}]}}`,
			`{"changes":{"file:///home/me/my%20app/a.go" : [{"newText":"file:///workspaces/app/a.go"}]}}`, true},
		{"a file only the container has", `{"uri":"file:///usr/local/go/src/fmt/print.go"}`, `{"uri":"outside-file:///usr/local/go/src/fmt/print.go"}`, true},
		{"and back again", `{"uri":"outside-file:///usr/local/go/src/fmt/print.go"}`, `{"uri":"file:///usr/local/go/src/fmt/print.go"}`, false},
		{"escaped slashes", `{"uri":"file:\/\/\/workspaces\/app\/a.go"}`, `{"uri":"file:///home/me/my%20app/a.go"}`, true},
		{"not JSON", `{"uri":"file:///workspaces/app`, `{"uri":"file:///workspaces/app`, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			translate := p.toPlace
			if tt.from {
				translate = p.fromPlace
			}
			if got := string(translate([]byte(tt.in))); got != tt.want {
				t.Errorf("got  %s\nwant %s", got, tt.want)
			}
		})
	}
}

func FuzzMapURIsKeepsJSON(f *testing.F) {
	f.Add(`{"uri":"file:///workspaces/app/a","text":"a\\\"file:"}`)
	f.Fuzz(func(t *testing.T, doc string) {
		if !json.Valid([]byte(doc)) {
			return
		}
		if out := testPlace().fromPlace([]byte(doc)); !json.Valid(out) {
			t.Errorf("%q became %q", doc, out)
		}
	})
}

// A server in another place sees its own paths, and Flint gets this
// computer's back.
func TestServerInPlace(t *testing.T) {
	m, root, path := closedManager(t, "full")
	here := m.lookPath
	stopped := make(chan struct{})
	var once sync.Once
	var place atomic.Pointer[Place]
	place.Store(&Place{
		Name:     "the dev container",
		LookPath: here,
		There:    func(p string) (string, bool) { r, ok := strings.CutPrefix(p, root); return "/workspaces/app" + r, ok },
		Here:     func(p string) (string, bool) { r, ok := strings.CutPrefix(p, "/workspaces/app"); return root + r, ok },
		Command: func(argv []string) (*exec.Cmd, func()) {
			return exec.Command(argv[0], argv[1:]...), func() { once.Do(func() { close(stopped) }) }
		},
	})
	m.Place = func(string) *Place { return place.Load() }
	m.Open(root, path, "old text")
	edit, err := m.Rename(testCtx(t), path, Position{}, "fresh")
	if err != nil || len(edit.Files) != 2 || edit.Files[0].Path != path || edit.Files[1].Path != filepath.Join(root, "other.go") {
		t.Fatalf("rename = %+v, %v", edit, err)
	}
	// The fake server names files under /w, which only its side has.
	locs, err := m.Implementation(testCtx(t), path, Position{})
	if err != nil || len(locs) != 0 {
		t.Errorf("locations outside the project = %+v, %v", locs, err)
	}

	// A place without the server: this computer's is used, and it says so.
	place.Store(&Place{Name: "the dev container", LookPath: func(string) (string, error) { return "", os.ErrNotExist }})
	m.Relocate(root)
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Error("the server in the container was not stopped")
	}
	waitFor(t, func() bool { return m.Open(root, path, "x").State == StateReady })
	if st := m.Open(root, path, "x"); !strings.Contains(st.Message, "isn't installed in the dev container") {
		t.Errorf("status = %+v", st)
	}
}
