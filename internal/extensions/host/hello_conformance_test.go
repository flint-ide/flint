//go:build unix

package host

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The conformance test of the smallest example (examples/extensions/hello),
// the one the "Write an extension" guide starts from: built from source,
// installed like a user would, and driven through its one panel and command.
func TestHelloExampleExtension(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go is not installed")
	}
	src, err := filepath.Abs("../../../examples/extensions/hello")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	cmd := exec.Command("go", "build", "-o", filepath.Join(dir, "hello"), ".")
	cmd.Dir = src
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build the example: %v\n%s", err, out)
	}
	data, err := os.ReadFile(filepath.Join(src, "flint-extension.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "flint-extension.json"), data, 0o644); err != nil {
		t.Fatal(err)
	}

	root := realDir(t)
	app := &fakeApp{roots: []string{root}, trusted: map[string]bool{root: true}, confirm: true, disabled: map[string]bool{}, settings: map[string]json.RawMessage{}}
	h := New(Options{Dir: filepath.Join(t.TempDir(), "extensions"), App: app, Environ: MinimalEnv, StopTimeout: time.Second})
	defer h.Close()
	info, err := h.Install(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info.ID != "example.hello" || info.State != StateStopped || len(info.Commands) != 1 || len(info.Panels) != 1 {
		t.Fatalf("installed: %+v", info)
	}
	ctx := context.Background()
	v, err := h.Resolve(ctx, "example.hello", "example.hello.list", "")
	if err != nil {
		t.Fatal(err)
	}
	if len(v.Items) != 1 || v.Items[0].Label != "Hello from Go" {
		t.Fatalf("list = %+v", v.Items)
	}
	if err := h.Execute(ctx, "example.hello", "example.hello.greet", nil); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the message", func() bool { return len(app.eventsLike(EventMessage)) > 0 })
	if m := app.eventsLike(EventMessage)[0]; !strings.Contains(m, "Hello!") {
		t.Errorf("message = %s", m)
	}
}
