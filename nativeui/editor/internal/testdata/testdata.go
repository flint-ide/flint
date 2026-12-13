// Package testdata builds the 50,000-line Go file the phase-0 spikes measured
// with (spikes/gio/editor `gen`): Go standard library sources from GOROOT,
// concatenated, with every package clause after the first commented out.
package testdata

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
)

var (
	once sync.Once
	big  string
)

// BigGo returns the file of n = 50,000 lines (empty if GOROOT has no
// sources). It is built once per process.
func BigGo() string {
	once.Do(func() { big = generate(50000) })
	return big
}

func generate(n int) string {
	root := filepath.Join(runtime.GOROOT(), "src")
	var lines []string
	_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || len(lines) >= n {
			return filepath.SkipDir
		}
		if d.IsDir() && (d.Name() == "testdata" || d.Name() == "vendor") {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(p, ".go") || strings.HasSuffix(p, "_test.go") {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return nil
		}
		for _, l := range strings.Split(string(b), "\n") {
			if strings.HasPrefix(l, "package ") && len(lines) > 0 {
				l = "// " + l
			}
			lines = append(lines, l)
		}
		return nil
	})
	if len(lines) > n {
		lines = lines[:n]
	}
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}
