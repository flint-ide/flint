package sandbox

import (
	"os"
	"path/filepath"
	"testing"
)

// sandboxTempDir is t.TempDir for a test that confines a program to fake
// places in it. A policy grants reading of the places around a home folder
// by listing their parent folders, so every parent must be listable; inside
// another sandbox (a script step with TMPDIR under the home folder, say)
// one may not be, and the test would fail for that alone. Then it is a new
// folder under /tmp, or the test skips.
func sandboxTempDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if parentsListable(dir) {
		return dir
	}
	alt, err := os.MkdirTemp("/tmp", "sbx")
	if err != nil || !parentsListable(alt) {
		t.Skipf("the parent folders of %s cannot be listed here (inside another sandbox?)", dir)
	}
	t.Cleanup(func() { _ = os.RemoveAll(alt) })
	return alt
}

// parentsListable reports whether every folder above dir can be listed.
func parentsListable(dir string) bool {
	for d := filepath.Dir(dir); ; d = filepath.Dir(d) {
		if _, err := os.ReadDir(d); err != nil {
			return false
		}
		if d == filepath.Dir(d) {
			return true
		}
	}
}
