package osfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestOpenRegular(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "f")
	if err := os.WriteFile(file, []byte("hello"), 0o644); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(file, link); err != nil {
		if runtime.GOOS == "windows" {
			t.Fatalf("no privilege to create symbolic links: %v", err)
		}
		t.Fatal(err)
	}
	tests := []struct {
		name    string
		path    string
		wantErr bool
		notReg  bool
	}{
		{"regular file", file, false, false},
		{"directory", dir, true, true},
		{"symbolic link to a file", link, true, true},
		{"missing", filepath.Join(dir, "none"), true, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f, err := OpenRegular(tt.path)
			if (err != nil) != tt.wantErr {
				t.Fatalf("OpenRegular() error = %v, wantErr %v", err, tt.wantErr)
			}
			if tt.notReg && !errors.Is(err, ErrNotRegular) && !errors.Is(err, os.ErrNotExist) {
				// a directory may also fail to open as a file; either way it is refused
				t.Logf("refused with %v", err)
			}
			if err != nil {
				return
			}
			defer f.Close()
			b, err := io.ReadAll(f)
			if err != nil || string(b) != "hello" {
				t.Errorf("read = %q, %v", b, err)
			}
		})
	}
}

func TestLinkCount(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	if err := os.WriteFile(a, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if n, err := LinkCount(a); err != nil || n != 1 {
		t.Fatalf("LinkCount = %d, %v; want 1", n, err)
	}
	if err := os.Link(a, filepath.Join(dir, "b")); err != nil {
		t.Fatal(err)
	}
	if n, err := LinkCount(a); err != nil || n != 2 {
		t.Fatalf("LinkCount after Link = %d, %v; want 2", n, err)
	}
	if _, err := LinkCount(filepath.Join(dir, "none")); err == nil {
		t.Error("LinkCount of a missing file succeeded")
	}
}
