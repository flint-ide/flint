package rewind

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"slices"

	"flint/internal/feature"
	"flint/internal/filehistory"
	"flint/internal/osfile"
)

// Pick is a file the user chose to bring back, in the state the preview
// showed.
type Pick struct {
	Path string `json:"path"`
	Now  string `json:"now"`
}

// LeftFile is a chosen file that was not brought back.
type LeftFile struct {
	Path   string `json:"path"`
	Reason string `json:"reason"`
}

// Result is what Restore or Undo did.
type Result struct {
	// Step is what Undo takes, "" when nothing was changed.
	Step     string     `json:"step"`
	Restored []string   `json:"restored"`
	Left     []LeftFile `json:"left"`
}

// job is a file to write, with what the user saw there.
type job struct {
	planned
	now string // the token of the state seen
}

func (j job) abs() string { return filepath.Join(j.folder, filepath.FromSlash(j.path)) }

// apply makes the jobs' files what they were and notes it as a step of rec,
// so it can be undone and later previews know of it. The chat's lock is
// held.
func (t *tracker) apply(ctx context.Context, rec *Record, kind string, jobs []job) (Result, error) {
	res := Result{Restored: []string{}, Left: []LeftFile{}}
	// Deletions first: a folder may take the place of a file and back.
	slices.SortStableFunc(jobs, func(a, b job) int {
		return boolOrder(b.target.Gone, a.target.Gone)
	})
	writes := make([]feature.FileWrite, len(jobs))
	for i, j := range jobs {
		writes[i] = feature.FileWrite{Path: j.abs(), What: filehistory.WhatRestore}
		if j.target.Gone {
			writes[i].What = filehistory.WhatDelete
		}
	}
	defer t.host.FileWrites(writes...)()

	step := Step{ID: newID(), Kind: kind, Time: t.now().UnixMilli()}
	readers := map[string]*reader{}
	defer func() {
		for _, r := range readers {
			r.close()
		}
	}()
	for _, j := range jobs {
		left := func(err error) {
			res.Left = append(res.Left, LeftFile{Path: j.abs(), Reason: err.Error()})
		}
		if ctx.Err() != nil {
			left(ctx.Err())
			continue
		}
		r := readers[j.folder]
		if r == nil {
			var err error
			if r, err = openReader(j.folder, t.store.blobs, t.maxSize()); err != nil {
				left(err)
				continue
			}
			r.whole = true
			readers[j.folder] = r
			step.Folders = append(step.Folders, Folder{Root: j.folder})
		}
		// Read and stored just before it is replaced: the copy Undo takes.
		before := r.state(j.path, State{}, 0)
		if before.Skip != "" {
			left(errors.New("Flint can't keep a copy of what is there now"))
			continue
		}
		if before.token() != j.now {
			left(errors.New("it changed after the preview"))
			continue
		}
		if err := r.write(j.path, before, j.target); err != nil {
			left(err)
			continue
		}
		after := j.target
		after.ModTime = 0
		step.Changes = append(step.Changes, Change{
			Folder: slices.IndexFunc(step.Folders, func(f Folder) bool { return f.Root == j.folder }),
			Path:   j.path, Before: before, After: after,
		})
		res.Restored = append(res.Restored, j.abs())
	}
	if len(step.Changes) == 0 {
		return res, nil
	}
	rec.add(step)
	res.Step = step.ID
	if err := t.store.save(rec); err != nil {
		return res, fmt.Errorf("the files were changed, but Flint could not note it, so it can't be undone here: %w", err)
	}
	return res, nil
}

func boolOrder(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return 1
	}
	return -1
}

func newID() string {
	var b [8]byte
	_, _ = rand.Read(b[:]) // never fails (crypto/rand)
	return hex.EncodeToString(b[:])
}

// write makes the file at rel what target says. now is what is there; it was
// read a moment ago. The path stays in the folder: os.Root refuses to leave
// it, and direct refuses links inside it.
func (r *reader) write(rel string, now, target State) error {
	name := filepath.FromSlash(rel)
	if target.Gone {
		if err := r.direct(rel); err != nil {
			return err
		}
		if err := r.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	if target.Hash == "" {
		return errors.New("Flint has no copy of it")
	}
	text, err := r.blobs.Get(target.Hash)
	if err != nil {
		return errors.New("Flint's copy of it is gone or damaged")
	}
	if err := r.mkdir(path.Dir(rel)); err != nil {
		return err
	}
	mode := fs.FileMode(0o644)
	if now.Gone {
		// Not renamed into place: a file that appeared meanwhile stays.
		return r.put(name, os.O_CREATE|os.O_EXCL, text, withExec(mode, target.Exec))
	}
	info, err := r.root.Lstat(name)
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errLinked
	}
	mode = withExec(info.Mode().Perm(), target.Exec)
	if links, err := osfile.LinkCount(filepath.Join(r.root.Name(), name)); err == nil && links > 1 {
		return r.put(name, os.O_TRUNC, text, mode) // keeps the other names of the file
	}
	// Written beside it and renamed, so the file is never half written.
	tmp := filepath.Join(filepath.Dir(name), ".flint-"+newID()+".tmp")
	if err = r.put(tmp, os.O_CREATE|os.O_EXCL, text, mode); err == nil {
		err = r.root.Rename(tmp, name)
	}
	if err != nil {
		_ = r.root.Remove(tmp)
	}
	return err
}

// mkdir makes the folder dir and those above it, through no link.
func (r *reader) mkdir(dir string) error {
	if dir == "." || r.plain[dir] {
		return nil
	}
	if err := r.mkdir(path.Dir(dir)); err != nil {
		return err
	}
	if err := r.root.Mkdir(filepath.FromSlash(dir), 0o755); err != nil && !errors.Is(err, fs.ErrExist) {
		return err
	}
	return r.direct(dir + "/x")
}

// put writes text to the file name, opened with flags.
func (r *reader) put(name string, flags int, text []byte, mode fs.FileMode) error {
	f, err := r.root.OpenFile(name, os.O_WRONLY|flags, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(text)
	return errors.Join(err, f.Chmod(mode), f.Close())
}

// withExec is mode with the right to run the file for all who can read it,
// or for nobody.
func withExec(mode fs.FileMode, exec bool) fs.FileMode {
	if !hasExec {
		return mode
	}
	if mode &^= 0o111; exec {
		mode |= (mode & 0o444) >> 2
	}
	return mode
}
