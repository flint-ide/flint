// Package gittest gives tests a git repository without running git for each:
// git makes a Template once per test binary, and every test gets a copy.
package gittest

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Template is a repository on branch main to copy. Set the fields before the
// first Copy.
type Template struct {
	// Config is lines for .git/config, after what git init writes.
	Config string
	// Files are committed with Message as the first commit; none means a
	// repository without commits.
	Files   map[string]string
	Message string

	once  sync.Once
	files []file
	err   error
}

type file struct {
	path string // relative to the repository
	mode fs.FileMode
	data []byte
}

// Copy puts the repository in dir, which it creates when missing. A dir that
// holds files keeps them, as with git init.
func (tm *Template) Copy(t testing.TB, dir string) {
	t.Helper()
	tm.once.Do(tm.build)
	if tm.err != nil {
		t.Fatalf("make the template repository: %v", tm.err)
	}
	for _, f := range tm.files {
		path := filepath.Join(dir, f.path)
		var err error
		if f.mode.IsDir() {
			err = os.MkdirAll(path, 0o755)
		} else {
			err = os.WriteFile(path, f.data, f.mode)
		}
		if err != nil {
			t.Fatal(err)
		}
	}
}

// build makes the repository with git and reads it into memory, so nothing
// stays on disk.
func (tm *Template) build() {
	dir, err := os.MkdirTemp("", "gittest")
	if err != nil {
		tm.err = err
		return
	}
	defer os.RemoveAll(dir)
	tm.err = tm.make(dir)
	if tm.err != nil {
		return
	}
	tm.err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		if strings.HasSuffix(rel, ".sample") { // the example hooks of git init
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		f := file{path: rel, mode: info.Mode()}
		if !d.IsDir() {
			if f.data, err = os.ReadFile(path); err != nil {
				return err
			}
		}
		tm.files = append(tm.files, f)
		return nil
	})
}

func (tm *Template) make(dir string) error {
	git := func(args ...string) error {
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1", "LC_ALL=C")
		if out, err := cmd.CombinedOutput(); err != nil {
			return fmt.Errorf("git %s: %w\n%s", args[0], err, out)
		}
		return nil
	}
	if err := git("init", "-q", "-b", "main"); err != nil {
		return err
	}
	config, err := os.OpenFile(filepath.Join(dir, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		return err
	}
	_, err = config.WriteString(tm.Config)
	if err := config.Close(); err != nil {
		return err
	}
	if err != nil || len(tm.Files) == 0 {
		return err
	}
	for name, text := range tm.Files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			return err
		}
	}
	if err := git("add", "-A"); err != nil {
		return err
	}
	return git("commit", "-q", "-m", tm.Message)
}
