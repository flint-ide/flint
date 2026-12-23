//go:build windows

package watcher

import (
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func waitFor(t *testing.T, c *collector, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if slices.Contains(c.all(), path) {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("change to %s not reported; got %v", path, c.all())
}

func TestWatchFollowsTheTree(t *testing.T) {
	root, other := t.TempDir(), t.TempDir()
	c := &collector{}
	w, err := Watch([]string{root, other}, c.flush, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}

	// The subscription is in place when Watch returns, for new folders too.
	deep := filepath.Join(root, "a", "b")
	must(os.MkdirAll(deep, 0o755))
	file := filepath.Join(deep, "ż ółw.go")
	must(os.WriteFile(file, []byte("x"), 0o644))
	waitFor(t, c, filepath.Join(root, "a"))
	waitFor(t, c, file)

	// Flint and Git save by renaming a temporary file over the old one.
	renamed := filepath.Join(deep, "new.go")
	must(os.Rename(file, renamed))
	waitFor(t, c, renamed)
	must(os.Remove(renamed))
	must(os.Rename(filepath.Join(root, "a"), filepath.Join(root, "moved")))
	waitFor(t, c, filepath.Join(root, "moved"))

	must(os.WriteFile(filepath.Join(other, "second-root.txt"), nil, 0o644))
	waitFor(t, c, filepath.Join(other, "second-root.txt"))
}

func TestCloseLetsGoOfTheRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "project")
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Fatal(err)
	}
	c := &collector{}
	w, err := Watch([]string{root}, c.flush, Options{})
	if err != nil {
		t.Fatal(err)
	}
	w.Close()
	w.Close() // twice is harmless
	if err := os.WriteFile(filepath.Join(root, "late"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	time.Sleep(quietPeriod + 100*time.Millisecond)
	if got := c.all(); len(got) != 0 {
		t.Errorf("reported after Close: %v", got)
	}
	// An open handle would keep the folder's name taken.
	if err := os.RemoveAll(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(root, 0o755); err != nil {
		t.Errorf("the folder is still held: %v", err)
	}
}

func TestWatchMissingRootFails(t *testing.T) {
	if _, err := Watch([]string{t.TempDir(), filepath.Join(t.TempDir(), "gone")}, func([]string) {}, Options{}); err == nil {
		t.Fatal("expected an error for a missing root")
	}
}

func TestChangedPaths(t *testing.T) {
	record := func(name string, last bool) []byte {
		u, _ := windows.UTF16FromString(name)
		u = u[:len(u)-1] // the system sends no NUL
		size := (12 + 2*len(u) + 3) &^ 3
		b := make([]byte, size)
		if !last {
			binary.LittleEndian.PutUint32(b, uint32(size))
		}
		binary.LittleEndian.PutUint32(b[4:], windows.FILE_ACTION_MODIFIED)
		binary.LittleEndian.PutUint32(b[8:], uint32(2*len(u)))
		for i, c := range u {
			binary.LittleEndian.PutUint16(b[12+2*i:], c)
		}
		return b
	}
	buf := slices.Concat(record(`src\a.go`, false), record("ż.txt", true))
	want := []string{`C:\p\src\a.go`, `C:\p\ż.txt`}
	if got := changedPaths(`C:\p`, buf); !slices.Equal(got, want) {
		t.Errorf("changedPaths = %q, want %q", got, want)
	}
	if got := changedPaths(`C:\p`, buf[:14]); len(got) != 0 {
		t.Errorf("a cut record gave %q", got)
	}
	if got := changedPaths(`C:\p`, nil); len(got) != 0 {
		t.Errorf("an empty buffer gave %q", got)
	}
}
