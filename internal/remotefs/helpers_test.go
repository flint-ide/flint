//go:build unix

package remotefs

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"flint/internal/remoteproto"
)

// folder makes a temporary folder, resolved (macOS's /var is a link).
func folder(t *testing.T) string {
	t.Helper()
	d, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func put(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func newFS(trusted bool) *FS {
	return New(Config{Trusted: func(string) bool { return trusted }})
}

// code is the refusal code of err, 0 for none, -1 for another error.
func code(err error) int {
	if err == nil {
		return 0
	}
	var e *Error
	if errors.As(err, &e) {
		return e.Code
	}
	return -1
}

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	cmd := exec.Command("git", args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
	return strings.TrimSpace(string(out))
}

func repoIn(t *testing.T, dir string) {
	t.Helper()
	gitIn(t, dir, "init", "-q", "-b", "main")
	gitIn(t, dir, "config", "user.name", "T")
	gitIn(t, dir, "config", "user.email", "t@example.com")
	gitIn(t, dir, "config", "commit.gpgsign", "false")
	put(t, filepath.Join(dir, "a.txt"), "one\n")
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-q", "-m", "first")
}

func readText(t *testing.T, f *FS, dir, path string) (string, string) {
	t.Helper()
	r, err := f.Read(context.Background(), dir, path)
	if err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
	b, err := r.Decode()
	if err != nil {
		t.Fatal(err)
	}
	return string(b), r.Version
}

func wp(dir, path, content, expect string) remoteproto.WriteParams {
	return remoteproto.WriteParams{Target: remoteproto.Target{Folder: dir, Path: path}, Data: b64(content), Expect: expect}
}
