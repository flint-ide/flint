// Package filehistory keeps earlier versions of files in a folder of its own
// (docs/design/local-history.md): texts stored once by their hash, and one
// append-only list of versions per file. What is recorded, and when, is the
// caller's decision (internal/features/localhistory); this package keeps it,
// bounds it and gives it back.
//
// Several processes may use one store: every write happens under a lock file
// the system releases when its holder dies. Reading takes no lock.
package filehistory

import (
	"bufio"
	"bytes"
	"cmp"
	"compress/gzip"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync/atomic"
	"time"

	"flint/internal/osfile"
	"flint/internal/pathcmp"
)

// The values of Cause.Kind.
const (
	// You: Flint wrote the file for the person at the window; What says how.
	You = "you"
	// Agent: a chat's own edit call wrote this text (Chat, Agent, Task).
	Agent = "agent"
	// Outside: something else changed the file. Chat and Agent, when set,
	// name a chat that was working in the folder meanwhile, not the author.
	Outside = "outside"
	// Before: the text from before the first recorded change (WhatCommit,
	// WhatOpened).
	Before = "before"
)

// The values of Cause.What.
const (
	WhatSave     = "save"
	WhatCreate   = "create"
	WhatRename   = "rename"
	WhatReplace  = "replace"
	WhatRefactor = "refactor"
	WhatRollback = "rollback"
	WhatRestore  = "restore"
	WhatDelete   = "delete"
	// WhatCommit: the text is the one in the last commit (Before), or
	// became it again (Outside).
	WhatCommit = "commit"
	// WhatOpened: found when Flint opened the folder.
	WhatOpened = "opened"
	// WhatAway: changed while Flint was not watching.
	WhatAway = "away"
)

// Cause is what made a version, as far as Flint observed it.
type Cause struct {
	Kind string `json:"kind"`
	What string `json:"what,omitempty"`
	// Chat is the chat's session id, Agent its agent's name, Task the agent
	// task it works for and Title that task's title.
	Chat  string `json:"chat,omitempty"`
	Agent string `json:"agent,omitempty"`
	Task  string `json:"task,omitempty"`
	Title string `json:"title,omitempty"`
}

// Version is one recorded text of a file.
type Version struct {
	// ID names the version within its file.
	ID string `json:"id"`
	// Time is when the text was written, unix milliseconds (for a text from
	// the last commit, the commit's time).
	Time int64 `json:"time"`
	// Seen is when Flint recorded it.
	Seen int64 `json:"seen"`
	// Path is where the file was.
	Path string `json:"path"`
	// Hash is the text's SHA-256, Size its length in bytes; both are empty
	// for a deletion.
	Hash string `json:"hash,omitempty"`
	Size int64  `json:"size,omitempty"`
	// ModTime is the file's modification time then (unix nanoseconds), to
	// tell an unchanged file without reading it.
	ModTime int64 `json:"mtime,omitempty"`
	Deleted bool  `json:"deleted,omitempty"`
	// From is the path the file was renamed from in Flint, Moved the one it
	// was renamed to (with Deleted).
	From  string `json:"from,omitempty"`
	Moved string `json:"moved,omitempty"`
	Cause Cause  `json:"cause"`
}

// Errors of a read.
var (
	ErrNoVersion = errors.New("no such version in Flint's local history")
	ErrDamaged   = errors.New("this version is damaged on disk")
)

const (
	// maxLine bounds one line of a version list.
	maxLine = 64 << 10
	// maxText bounds what a read unpacks, above any allowed file size.
	maxText = 16 << 20
	// block is what a small file costs on disk, for the size limit.
	block = 4096
	// maxRenames bounds how many renames a history follows back.
	maxRenames = 10
)

// Store is a history folder. The zero value is not usable; see New.
type Store struct {
	dir string
	// added counts the bytes stored since the last Prune.
	added atomic.Int64
}

// New returns the store in dir, which is created when something is recorded.
func New(dir string) *Store { return &Store{dir: dir} }

func (s *Store) blobPath(hash string) string { return filepath.Join(s.dir, "blobs", hash[:2], hash) }

// listPath is the version list of path. Windows paths compare without case.
func (s *Store) listPath(path string) string {
	key := filepath.Clean(path)
	if runtime.GOOS == "windows" {
		key = strings.ToLower(filepath.ToSlash(key))
	}
	sum := sha256.Sum256([]byte(key))
	return filepath.Join(s.dir, "files", hex.EncodeToString(sum[:16])+".jsonl")
}

// lock takes the store's lock, creating its folders.
func (s *Store) lock() (func(), error) {
	for _, d := range []string{s.dir, filepath.Join(s.dir, "blobs"), filepath.Join(s.dir, "files")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			return nil, err
		}
	}
	return osfile.Lock(filepath.Join(s.dir, "lock"))
}

// Hash is the hash a text is stored under.
func Hash(text []byte) string {
	sum := sha256.Sum256(text)
	return hex.EncodeToString(sum[:])
}

// Add records text as path's newest version and reports whether it did: a
// text equal to the newest version is not recorded again. v gives the cause,
// times and rename; Add fills in the rest. A zero Time and Seen mean now.
func (s *Store) Add(path string, text []byte, v Version) (bool, error) {
	v.Hash, v.Size, v.Deleted, v.Moved = Hash(text), int64(len(text)), false, ""
	return s.add(path, v, text)
}

// AddDeleted records that path is gone (moved to the path moved, "" when it
// was deleted). A path without a history, or already gone, gets nothing.
func (s *Store) AddDeleted(path, moved string, v Version) (bool, error) {
	v.Hash, v.Size, v.ModTime, v.Deleted, v.Moved = "", 0, 0, true, moved
	return s.add(path, v, nil)
}

func (s *Store) add(path string, v Version, text []byte) (bool, error) {
	unlock, err := s.lock()
	if err != nil {
		return false, err
	}
	defer unlock()
	list := s.listPath(path)
	last, some := lastVersion(list)
	switch {
	case v.Deleted && (!some || last.Deleted):
		return false, nil
	case !v.Deleted && some && !last.Deleted && last.Hash == v.Hash && v.From == "":
		return false, nil
	}
	if !v.Deleted {
		if err := s.writeBlob(v.Hash, text); err != nil {
			return false, err
		}
	}
	now := time.Now().UnixMilli()
	if v.Time == 0 {
		v.Time = now
	}
	if v.Seen == 0 {
		v.Seen = now
	}
	v.Path, v.ID = path, newID()
	line, err := json.Marshal(v)
	if err != nil {
		return false, err
	}
	if len(line) >= maxLine {
		return false, fmt.Errorf("the version of %s is too long to record", path)
	}
	if err := appendLine(list, line); err != nil {
		return false, err
	}
	s.added.Add(int64(len(line)))
	return true, nil
}

func newID() string {
	var b [4]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	return hex.EncodeToString(b[:])
}

// appendLine adds a line in one write, after ending a line a crash cut off.
func appendLine(path string, line []byte) error {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_APPEND, 0o600)
	if err != nil {
		return err
	}
	info, err := f.Stat()
	if err == nil && info.Size() > 0 {
		last := make([]byte, 1)
		if _, err = f.ReadAt(last, info.Size()-1); err == nil && last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if err == nil {
		_, err = f.Write(append(line, '\n'))
	}
	return errors.Join(err, f.Close())
}

// writeBlob stores text under hash unless it is there. The rename makes it
// appear whole; there is no fsync, because a text cut off by a power loss is
// found by its hash when it is read, and written again here only if empty.
func (s *Store) writeBlob(hash string, text []byte) error {
	path := s.blobPath(hash)
	if info, err := os.Lstat(path); err == nil && info.Size() > 0 {
		return nil
	}
	var buf bytes.Buffer
	z, _ := gzip.NewWriterLevel(&buf, gzip.BestSpeed) // the level is valid
	if _, err := z.Write(text); err != nil {
		return err
	}
	if err := z.Close(); err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(path), "tmp-*") // created 0600
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(buf.Bytes())
	if err = errors.Join(err, tmp.Close()); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return err
	}
	s.added.Add(max(int64(buf.Len()), block))
	return nil
}

// Added is how many bytes were stored since the last Prune.
func (s *Store) Added() int64 { return s.added.Load() }

// readList reads a version list, oldest first; lines that are torn or not a
// version are skipped, a missing list is empty.
func readList(path string) ([]Version, error) {
	f, err := os.Open(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []Version
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, maxLine+2)
	for sc.Scan() {
		if v, ok := parse(sc.Bytes()); ok {
			out = append(out, v)
		}
	}
	return out, sc.Err()
}

func parse(line []byte) (Version, bool) {
	var v Version
	if json.Unmarshal(line, &v) != nil || v.ID == "" || !filepath.IsAbs(v.Path) || !v.Deleted && !validHash(v.Hash) {
		return Version{}, false
	}
	return v, true
}

func validHash(h string) bool {
	if len(h) != 2*sha256.Size {
		return false
	}
	return strings.Trim(h, "0123456789abcdef") == ""
}

// lastVersion reads the newest version from the end of a list.
func lastVersion(path string) (Version, bool) {
	f, err := os.Open(path)
	if err != nil {
		return Version{}, false
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return Version{}, false
	}
	n := min(info.Size(), 2*maxLine)
	tail := make([]byte, n)
	if _, err := f.ReadAt(tail, info.Size()-n); err != nil && !errors.Is(err, io.EOF) {
		return Version{}, false
	}
	lines := bytes.Split(tail, []byte{'\n'})
	for _, line := range slices.Backward(lines) {
		if v, ok := parse(line); ok {
			return v, true
		}
	}
	return Version{}, false
}

// Last is path's newest version, ok false when it has none.
func (s *Store) Last(path string) (v Version, ok bool) { return lastVersion(s.listPath(path)) }

// Versions are path's versions, newest first, following renames made in
// Flint back to the file's earlier paths.
func (s *Store) Versions(path string) ([]Version, error) {
	list, err := readList(s.listPath(path))
	if err != nil {
		return nil, err
	}
	out := slices.Clone(list)
	seen := map[string]bool{path: true}
	to := path
	for range maxRenames {
		if len(list) == 0 {
			break
		}
		// The oldest version that names an earlier path; what this path held
		// before that was another file, or this one before it moved away.
		i := slices.IndexFunc(list, func(v Version) bool { return v.From != "" })
		if i < 0 || seen[list[i].From] {
			break
		}
		from, until := list[i].From, list[i].Seen
		seen[from] = true
		if list, err = readList(s.listPath(from)); err != nil {
			return nil, err
		}
		// What follows the move to this path was written to a new file with the
		// old name, also in the same millisecond.
		if i := slices.IndexFunc(list, func(v Version) bool { return v.Moved == to && v.Seen >= until }); i >= 0 {
			list = list[:i]
		}
		to = from
		list = slices.DeleteFunc(list, func(v Version) bool { return v.Seen > until || v.Moved != "" })
		out = append(slices.Clone(list), out...)
	}
	slices.SortStableFunc(out, func(a, b Version) int { return cmp.Compare(a.Seen, b.Seen) })
	slices.Reverse(out)
	return out, nil
}

// Version finds a version of path by its id.
func (s *Store) Version(path, id string) (Version, error) {
	list, err := s.Versions(path)
	if err != nil {
		return Version{}, err
	}
	i := slices.IndexFunc(list, func(v Version) bool { return v.ID == id })
	if i < 0 {
		return Version{}, ErrNoVersion
	}
	return list[i], nil
}

// Text is the version's text, checked against its hash.
func (s *Store) Text(v Version) ([]byte, error) {
	if !validHash(v.Hash) {
		return nil, ErrNoVersion
	}
	f, err := os.Open(s.blobPath(v.Hash))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ErrDamaged
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		return nil, ErrDamaged
	}
	text, err := io.ReadAll(io.LimitReader(z, maxText))
	if err != nil || Hash(text) != v.Hash {
		return nil, ErrDamaged
	}
	return text, nil
}

// lists calls fn with the path of every version list.
func (s *Store) lists(fn func(path string)) error {
	entries, err := os.ReadDir(filepath.Join(s.dir, "files"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	for _, e := range entries {
		if e.Type().IsRegular() && strings.HasSuffix(e.Name(), ".jsonl") {
			fn(filepath.Join(s.dir, "files", e.Name()))
		}
	}
	return err
}

// Within are the newest versions of the files recorded in the folder dir
// (dir itself too, when it was a file), in path order.
func (s *Store) Within(dir string) ([]Version, error) {
	var out []Version
	err := s.lists(func(list string) {
		if v, ok := lastVersion(list); ok && pathcmp.Within(dir, v.Path) {
			out = append(out, v)
		}
	})
	slices.SortFunc(out, func(a, b Version) int { return cmp.Compare(a.Path, b.Path) })
	return out, err
}

// Usage is what the store takes on disk.
type Usage struct {
	Files int   `json:"files"`
	Bytes int64 `json:"bytes"`
}

// Usage measures the store.
func (s *Store) Usage() (Usage, error) {
	var u Usage
	err := filepath.WalkDir(s.dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		if info, err := d.Info(); err == nil && d.Type().IsRegular() {
			u.Bytes += info.Size()
			if filepath.Dir(p) == filepath.Join(s.dir, "files") {
				u.Files++
			}
		}
		return nil
	})
	return u, err
}

// Clear deletes every version. The lock file stays.
func (s *Store) Clear() error {
	unlock, err := s.lock()
	if err != nil {
		return err
	}
	defer unlock()
	s.added.Store(0)
	return errors.Join(os.RemoveAll(filepath.Join(s.dir, "files")), os.RemoveAll(filepath.Join(s.dir, "blobs")))
}
