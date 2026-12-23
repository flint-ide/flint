package settings

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// The folders a sandboxed process may write besides its own
// (agentTasks.sandboxWritable, workflows.sandboxWritable): one check for
// both. Whether a folder may be granted (not a protected place) is decided
// when the sandbox is built, which says so; here only its form, its count
// and, on save, that it exists.

// MaxSandboxWritable bounds a sandboxWritable list.
const MaxSandboxWritable = 10

// maxWritablePath bounds one folder's path.
const maxWritablePath = 4096

// CheckSandboxWritable checks a sandboxWritable list as it is saved: at
// most MaxSandboxWritable folders, each absolute (or ~/…) and clean, and
// existing (with home). key names the setting in the error.
func CheckSandboxWritable(key string, list []string, home string) error {
	if len(list) > MaxSandboxWritable {
		return fmt.Errorf("%s lists at most %d folders", key, MaxSandboxWritable)
	}
	for _, dir := range list {
		if err := WritableFolder(dir, home); err != nil {
			return fmt.Errorf("%s: %w", key, err)
		}
	}
	return nil
}

// NormalizeSandboxWritable keeps the well-formed, distinct folders of list,
// up to the bound. Whether one exists is not checked: a folder on a disk
// that is not mounted now stays in the settings.
func NormalizeSandboxWritable(list []string) []string {
	out := []string{}
	for _, dir := range list {
		if len(out) < MaxSandboxWritable && WritableFolder(dir, "") == nil && !slices.Contains(out, dir) {
			out = append(out, dir)
		}
	}
	return out
}

// WritableFolder checks one sandboxWritable folder: absolute, or ~/ and a
// path, clean and without control characters; with home set, it must also
// be a folder that exists.
func WritableFolder(dir, home string) error {
	rest, tilde := strings.CutPrefix(dir, "~/")
	clean := filepath.IsAbs(dir) && filepath.Clean(dir) == dir
	if tilde { // "/" between the names on every system
		clean = rest != "" && path.Clean("/"+rest) == "/"+rest && filepath.ToSlash(rest) == rest
	}
	switch {
	case dir == "" || len(dir) > maxWritablePath:
		return errors.New("a folder must be an absolute path")
	case strings.IndexFunc(dir, func(r rune) bool { return r < 0x20 || r == 0x7f }) >= 0:
		return fmt.Errorf("%q contains control characters", dir)
	case !clean:
		return fmt.Errorf("%q is not an absolute, clean path (like /Users/me/cache or ~/cache)", dir)
	case home == "":
		return nil
	}
	if info, err := os.Stat(ExpandHome(dir, home)); err != nil || !info.IsDir() {
		return fmt.Errorf("%s is not a folder", dir)
	}
	return nil
}

// ExpandHome replaces a leading ~/ with home.
func ExpandHome(dir, home string) string {
	if rest, ok := strings.CutPrefix(dir, "~/"); ok && home != "" {
		return filepath.Join(home, rest)
	}
	return dir
}

// userHome is the user's home folder ("" when unknown).
func userHome() string {
	home, _ := os.UserHomeDir()
	return home
}
