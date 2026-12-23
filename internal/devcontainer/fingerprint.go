package devcontainer

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"flint/internal/pathcmp"
)

const (
	// maxFingerprintFiles and maxFingerprintBytes bound what is read. A
	// configuration beyond them is asked about at every start.
	maxFingerprintFiles = 500
	maxFingerprintBytes = 16 << 20
)

var errTooMuch = errors.New("the dev container's folder holds too much to check for changes")

// Fingerprint identifies what the user allowed: the configuration without its
// comments and layout, everything else in its folder, the Dockerfile and
// Compose files it names with the project's files those take in, and the
// project's files initializeCommand names.
// An error means there is none, so a start asks every time.
func (d *Definition) Fingerprint() (string, error) {
	var members any
	clean, err := json.Marshal(d.fields)
	if err != nil {
		return "", err
	}
	if err := json.Unmarshal(clean, &members); err != nil {
		return "", err
	}
	canonical, err := json.Marshal(members) // sorted keys, no layout
	if err != nil {
		return "", err
	}
	f := fingerprint{h: sha256.New(), seen: map[string]bool{filepath.Join(d.Root, filepath.FromSlash(d.Path)): true}}
	f.add("config "+d.Path, canonical)
	if d.Path != folderName+".json" {
		if err := f.folder(d.Root, d.dir()); err != nil {
			return "", err
		}
	}
	named := d.composeFiles()
	if file := d.dockerfile(); file != "" {
		named = append(named, file)
	}
	for _, line := range commands(d.fields["initializeCommand"]) {
		named = append(named, d.filesIn(d.Root, line)...)
	}
	for _, file := range named {
		if err := f.file(d.Root, file); err != nil {
			return "", err
		}
	}
	// A Compose file takes in others (include, extends, env_file), and those more.
	for files, read := d.composeFiles(), map[string]bool{}; len(files) > 0; files = files[1:] {
		file := files[0]
		if read[file] {
			continue
		}
		read[file] = true
		if err := f.file(d.Root, file); err != nil {
			return "", err
		}
		if ext := filepath.Ext(file); ext == ".yml" || ext == ".yaml" {
			if data, err := readInside(d.Root, file, maxReviewFile); err == nil {
				files = append(files, d.filesIn(filepath.Dir(file), string(withoutComments(data)))...)
			}
		}
	}
	return hex.EncodeToString(f.h.Sum(nil)), nil
}

// filesIn are the project's files a text names (a command line, a Compose file),
// relative to dir.
func (d *Definition) filesIn(dir, text string) []string {
	var out []string
	for _, w := range strings.FieldsFunc(text, func(r rune) bool { return strings.ContainsRune(" \t\r\n\"'`;&|<>()[]{},=", r) }) {
		w = strings.ReplaceAll(w, "${localWorkspaceFolder}", d.Root)
		if !filepath.IsAbs(w) {
			w = filepath.Join(dir, filepath.FromSlash(w))
		}
		w = filepath.Clean(w)
		if info, err := os.Stat(w); err == nil && info.Mode().IsRegular() && pathcmp.Within(d.Root, w) {
			out = append(out, w)
		}
	}
	return out
}

type fingerprint struct {
	h     hash.Hash
	seen  map[string]bool
	files int
	bytes int64
}

// add hashes one named part; the lengths keep parts from running together.
func (f *fingerprint) add(name string, data []byte) {
	fmt.Fprintf(f.h, "%d %s %d ", len(name), name, len(data))
	f.h.Write(data)
}

// folder adds the files under dir. A subfolder with a devcontainer.json of
// its own is another configuration, and the lock file is written by the CLI.
func (f *fingerprint) folder(root, dir string) error {
	return filepath.WalkDir(dir, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if e.IsDir() {
			if path != dir {
				if _, err := os.Stat(filepath.Join(path, fileName)); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if strings.HasSuffix(e.Name(), "devcontainer-lock.json") {
			return nil
		}
		return f.file(root, path)
	})
}

// file adds one file: its content, and where it leads when it is a link.
func (f *fingerprint) file(root, path string) error {
	if f.seen[path] {
		return nil
	}
	f.seen[path] = true
	f.files++
	name := path
	if rel, ok := pathcmp.Rel(root, path); ok {
		name = filepath.ToSlash(rel)
	}
	if target, err := os.Readlink(path); err == nil {
		f.add("link "+name, []byte(target))
	}
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		f.add("missing "+name, nil)
		return nil
	}
	f.bytes += info.Size()
	if f.files > maxFingerprintFiles || f.bytes > maxFingerprintBytes {
		return errTooMuch
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	f.add("file "+name, data)
	return nil
}
