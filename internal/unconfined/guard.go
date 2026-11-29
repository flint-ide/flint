package unconfined

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"

	"flint/internal/pathcmp"
)

// ErrProtected refuses a file operation of the web view on the confirmation
// file: only the native dialog behind Settings ▸ Windows writes it.
var ErrProtected = errors.New("Flint's record of what may run without a sandbox can only be changed in Settings ▸ Windows")

// Guard refuses (ErrProtected) a file operation that the web view asked for
// (save, create, rename, delete) on path when it could write, replace, move
// or delete configDir's confirmation file: path names the file, a folder
// that holds it, the same file through a symbolic or hard link, or a path
// whose existing folders resolve to one of those. On Windows a name is also
// folded as the system does (case, trailing dots and spaces, an alternate
// data stream such as "unconfined.json::$DATA"), and device-namespace paths
// (\\.\…, \\?\ not followed by a drive or UNC share) are refused outright.
//
// Settings.json stays writable on purpose (the user edits it in the editor):
// a switch on in it alone runs nothing.
func Guard(configDir, path string) error { return guard(runtime.GOOS, configDir, path) }

func guard(goos, configDir, path string) error {
	if configDir == "" || path == "" {
		return nil
	}
	refuse := fmt.Errorf("%w: %s", ErrProtected, path)
	if goos == "windows" && deviceNamespace(path) {
		return refuse
	}
	file := filepath.Join(configDir, FileName)
	files := []string{file}
	if r, err := filepath.EvalSymlinks(configDir); err == nil {
		files = append(files, filepath.Join(r, FileName))
	}
	paths := []string{path}
	if r, ok := resolveExisting(path); ok {
		paths = append(paths, r)
	}
	for _, p := range paths {
		for _, f := range files {
			if touches(goos, f, p) {
				return refuse
			}
		}
	}
	// A hard link (or any other spelling) of an existing confirmation file.
	if pi, err := os.Stat(path); err == nil {
		if fi, err := os.Stat(file); err == nil && os.SameFile(pi, fi) {
			return refuse
		}
	}
	return nil
}

// touches reports whether p, folded for goos, is the file f or a folder
// that holds it. A pure function over the two spellings.
func touches(goos, f, p string) bool {
	return pathcmp.WithinFor(goos, foldPath(goos, p), foldPath(goos, f))
}

// foldPath folds what Windows ignores in each name of a path: an alternate
// data stream (":…") and trailing dots and spaces. Elsewhere p as it is.
func foldPath(goos, p string) string {
	if goos != "windows" {
		return p
	}
	p = strings.ReplaceAll(p, "/", `\`)
	if rest, ok := strings.CutPrefix(p, `\\?\UNC\`); ok {
		p = `\\` + rest
	} else if rest, ok := strings.CutPrefix(p, `\\?\`); ok {
		p = rest
	}
	vol, rest := "", p
	switch {
	case len(p) >= 2 && p[1] == ':':
		vol, rest = p[:2], p[2:]
	case strings.HasPrefix(p, `\\`):
		vol, rest = `\\`, p[2:]
	}
	parts := strings.Split(rest, `\`)
	for i, s := range parts {
		if s == "." || s == ".." {
			continue
		}
		if j := strings.IndexByte(s, ':'); j >= 0 {
			s = s[:j]
		}
		parts[i] = strings.TrimRight(s, ". ")
	}
	return vol + strings.Join(parts, `\`)
}

// deviceNamespace: \\.\…, \??\…, or \\?\ followed by neither a drive nor UNC.
func deviceNamespace(p string) bool {
	p = strings.ReplaceAll(p, "/", `\`)
	if strings.HasPrefix(p, `\\.\`) || strings.HasPrefix(p, `\??\`) {
		return true
	}
	if rest, ok := strings.CutPrefix(p, `\\?\`); ok {
		upper := strings.ToUpper(rest)
		return !(len(rest) >= 2 && rest[1] == ':' || strings.HasPrefix(upper, `UNC\`))
	}
	return false
}

// resolveExisting resolves the symbolic links of the longest part of path
// that exists and appends the rest.
func resolveExisting(path string) (string, bool) {
	dir, rest := filepath.Clean(path), ""
	for {
		if r, err := filepath.EvalSymlinks(dir); err == nil {
			return filepath.Join(r, rest), true
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", false
		}
		rest = filepath.Join(filepath.Base(dir), rest)
		dir = parent
	}
}
