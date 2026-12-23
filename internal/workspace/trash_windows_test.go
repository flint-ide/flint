//go:build windows

package workspace

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestShFileOpLayout(t *testing.T) {
	// The shell reads the struct by offset; these are the 64-bit ones.
	var op shFileOp
	for name, got := range map[string][2]uintptr{
		"wFunc":                 {unsafe.Offsetof(op.fn), 8},
		"pFrom":                 {unsafe.Offsetof(op.from), 16},
		"pTo":                   {unsafe.Offsetof(op.to), 24},
		"fFlags":                {unsafe.Offsetof(op.flags), 32},
		"fAnyOperationsAborted": {unsafe.Offsetof(op.aborted), 36},
		"hNameMappings":         {unsafe.Offsetof(op.nameMappings), 40},
		"size":                  {unsafe.Sizeof(op), 56},
	} {
		if got[0] != got[1] {
			t.Errorf("%s at %d, want %d", name, got[0], got[1])
		}
	}
}

func TestMoveToTrash(t *testing.T) {
	dir := t.TempDir()
	file, folder, kept := filepath.Join(dir, "flint trash test.txt"), filepath.Join(dir, "flint-trash-test"), filepath.Join(dir, "kept.txt")
	for _, p := range []string{file, kept} {
		if err := os.WriteFile(p, []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Join(folder, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{file, folder} {
		if err := MoveToTrash(p); err != nil {
			t.Fatalf("MoveToTrash(%s): %v", p, err)
		}
		if _, err := os.Lstat(p); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s is still there: %v", p, err)
		}
	}
	if _, err := os.Lstat(kept); err != nil {
		t.Errorf("a file next to them is gone: %v", err)
	}
	if err := MoveToTrash(file); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("trashing a missing file = %v, want not exist", err)
	}
}

func TestRecycleError(t *testing.T) {
	if err := recycleError(uint32(windows.ERROR_SHARING_VIOLATION)); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Errorf("a file in use = %v", err)
	}
	// 0x7C is DE_INVALIDFILES to the shell and something unrelated to the system.
	if err := recycleError(0x7C); !strings.Contains(err.Error(), "0x7C") {
		t.Errorf("the shell's own code = %v", err)
	}
}
